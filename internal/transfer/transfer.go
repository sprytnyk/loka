// Package transfer holds what Loka sends, receives and shares: the state of
// each transfer, the items chosen, and the streams that carry them.
package transfer

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"slices"
	"sync"
	"sync/atomic"
	"time"
)

// Status is a step in a transfer's life.
type Status string

const (
	Pairing   Status = "pairing"   // between Lokas, until both know the pairing code
	Waiting   Status = "waiting"   // offered; the receiver has not answered
	Accepted  Status = "accepted"  // the receiver chose a destination
	Sending   Status = "sending"   // bytes are leaving this device
	Receiving Status = "receiving" // bytes are arriving on this device
	Complete  Status = "complete"
	Failed    Status = "failed"
	Cancelled Status = "cancelled"
	Shared    Status = "shared"  // a download link is active
	Stopped   Status = "stopped" // a download link was stopped
)

// Kind says what a transfer carries.
type Kind string

const (
	Files Kind = ""     // files and directories, as a tar stream
	Text  Kind = "text" // text to copy, which never touches the disk
)

// MaxText is the most bytes of text one transfer or link carries.
const MaxText = 1 << 20

// Direction says whether a transfer leaves or arrives on this device.
type Direction string

const (
	Incoming Direction = "incoming"
	Outgoing Direction = "outgoing"
)

// Transfer is one send, one receive or one download link.
//
// The fields from ID to shared are set before the transfer is added to a
// repository and never change after, so any goroutine may read them. Done
// is written only by the goroutine that moves the bytes. Status, error,
// destination and text change only through the methods below, under the
// transfer's own lock.
type Transfer struct {
	ID        string
	Direction Direction
	Kind      Kind
	Peer      string   // the other device's name or address, or "Link"
	Items     []string // the top-level names, for display
	Size      int64    // bytes of file content

	Secret string // proves a remote sender owns an incoming transfer
	// Who sent an incoming transfer: a browser, which shows no certificate,
	// or a Loka with this ID and certificate fingerprint.
	Browser     bool
	DeviceID    string
	Fingerprint string
	// For the pairing code of an incoming transfer from a Loka: what the
	// sender committed to, and this side's nonce.
	Commitment string
	Nonce      string
	Token      string       // the download link token, only for links
	shared     []sharedItem // what a link serves, only for links
	held       *holder

	StallTimeout time.Duration
	Done         atomic.Int64 // bytes of file content moved so far

	ctx    context.Context
	cancel context.CancelFunc

	mu          sync.Mutex
	status      Status
	err         string
	newDevice   bool   // the other Loka has not been remembered yet
	code        string // the pairing code, once both nonces are known
	destination string
	// The text of a text transfer: to send, to serve as a link, or
	// received and not yet read. It is dropped once it is no longer needed.
	text       string
	unread     bool
	speed      speedometer
	started    time.Time // when bytes started moving
	ended      time.Time // when the transfer completed
	savedItems []string
}

// New makes a transfer that starts at status.
func New(direction Direction, peer string, items []string, size int64, status Status) *Transfer {
	ctx, cancel := context.WithCancel(context.Background())
	return &Transfer{
		ID:           RandomToken(16),
		StallTimeout: time.Minute,
		Direction:    direction,
		Peer:         peer,
		Items:        items,
		Size:         size,
		ctx:          ctx,
		cancel:       cancel,
		status:       status,
	}
}

// Context ends when the transfer is stopped.
func (t *Transfer) Context() context.Context { return t.ctx }

// Status returns the current step.
func (t *Transfer) Status() Status {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.status
}

// Destination returns the directory an accepted incoming transfer goes to.
func (t *Transfer) Destination() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.destination
}

// Move changes the status to `to` only if it is one of `from`, and reports
// whether it did. Every actor goes through here, so two of them can never
// both win the same step.
func (t *Transfer) Move(to Status, from ...Status) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !slices.Contains(from, t.status) {
		return false
	}
	t.status = to
	if to == Sending || to == Receiving {
		t.started = time.Now()
		t.speed = speedometer{} // start measuring as the bytes start
		t.speed.read(t.Done.Load(), t.started)
	}
	return true
}

// Accept records the destination of a waiting incoming transfer.
func (t *Transfer) Accept(destination string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status != Waiting {
		return false
	}
	t.status = Accepted
	t.destination = destination
	return true
}

func (t *Transfer) Decline() bool {
	if t.Direction != Incoming || !t.Move(Cancelled, Waiting) {
		return false
	}
	t.cancel()
	return true
}

// Stop cancels the transfer. A transfer that is not moving bytes stops at
// once; one that is notices the cancelled context and calls Finish.
func (t *Transfer) Stop() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.cancel()
	switch t.status {
	case Pairing, Waiting, Accepted:
		t.status = Cancelled
	case Shared:
		t.status = Stopped
		if t.held != nil {
			t.held.release()
		}
	}
	t.dropSentText()
}

// Finish records how a transfer that was moving bytes ended. It does nothing
// when the transfer has already ended.
func (t *Transfer) Finish(err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status.Final() {
		return
	}
	t.ended = time.Now()
	switch {
	case err == nil:
		t.status = Complete
	case t.ctx.Err() != nil || errors.Is(err, context.Canceled):
		t.status = Cancelled
	default:
		t.status = Failed
		t.err = err.Error()
	}
	t.dropSentText()
}

// Expire fails the transfer with err if it is still at status.
func (t *Transfer) Expire(status Status, err error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status != status {
		return
	}
	t.cancel()
	t.status, t.err = Failed, err.Error()
	t.dropSentText()
}

// Final reports whether a transfer at this status has ended.
func (s Status) Final() bool {
	switch s {
	case Complete, Failed, Cancelled, Stopped:
		return true
	}
	return false
}

// MarkNewDevice notes that the other Loka has not been remembered yet. A
// sender learns it while the transfer is already shown.
func (t *Transfer) MarkNewDevice() {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.newDevice = true
}

// NewDevice reports whether the other Loka had not been remembered.
func (t *Transfer) NewDevice() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.newDevice
}

// Pair records the pairing code of a transfer between Lokas and moves it
// on to waiting for the receiver. It reports false when the transfer was
// no longer pairing.
func (t *Transfer) Pair(code string) bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.status != Pairing {
		return false
	}
	t.code, t.status = code, Waiting
	return true
}

// RandomToken returns n random bytes as URL-safe text.
func RandomToken(n int) string {
	b := make([]byte, n)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}

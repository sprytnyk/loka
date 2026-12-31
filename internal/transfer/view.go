package transfer

import (
	"slices"
	"time"
)

// View is what the page sees of a transfer.
type View struct {
	ID             string    `json:"id"`
	Direction      Direction `json:"direction"`
	Kind           Kind      `json:"kind,omitempty"`
	Name           string    `json:"name"`
	Items          []string  `json:"items"`
	AtItemLimit    bool      `json:"at_item_limit,omitempty"`
	Size           int64     `json:"size"`
	Status         Status    `json:"status"`
	Progress       int       `json:"progress"`
	Error          string    `json:"error,omitempty"`
	Token          string    `json:"token,omitempty"`
	SpeedMbps      *float64  `json:"speed_mbps,omitempty"` // while bytes move, then the average once complete
	ElapsedSeconds *float64  `json:"elapsed_seconds,omitempty"`
	Browser        bool      `json:"browser,omitempty"`
	NewDevice      bool      `json:"new_device,omitempty"`
	Code           string    `json:"code,omitempty"`    // the pairing code, between Lokas
	Unread         bool      `json:"unread,omitempty"`  // received text waits to be read
	Preview        string    `json:"preview,omitempty"` // the start of text this device sends or serves
}

// previewSize is how many bytes of outgoing text a view shows.
const previewSize = 120

// View returns what the page shows now. While bytes move, it includes the
// current speed, which reading the view measures. Once the transfer
// completes, it includes the average speed. Text has neither.
func (t *Transfer) View() View {
	t.mu.Lock()
	defer t.mu.Unlock()
	done := t.Done.Load()
	view := View{
		ID:        t.ID,
		Direction: t.Direction,
		Kind:      t.Kind,
		Name:      t.Peer,
		Items:     t.Items,
		Size:      t.Size,
		Status:    t.status,
		Progress:  progress(done, t.Size, t.status),
		Error:     t.err,
		Token:     t.Token,
		Browser:   t.Browser,
		NewDevice: t.newDevice,
		Code:      t.code,
		Unread:    t.unread,
	}
	if t.savedItems != nil {
		view.Items = t.savedItems
	}
	view.AtItemLimit = t.Direction == Incoming && t.status == Waiting && len(view.Items) >= MaxOfferItems
	if t.Direction == Outgoing {
		view.Preview = cutToBytes(t.text, previewSize)
	}
	if !t.started.IsZero() {
		end := t.ended
		if end.IsZero() {
			end = time.Now()
		}
		seconds := end.Sub(t.started).Seconds()
		view.ElapsedSeconds = &seconds
	}
	if t.Kind == Text {
		return view
	}
	switch {
	case t.status == Sending || t.status == Receiving:
		mbps := t.speed.read(done, time.Now())
		view.SpeedMbps = &mbps
	case t.status == Complete && !t.started.IsZero() && t.ended.After(t.started):
		mbps := float64(done) * 8 / t.ended.Sub(t.started).Seconds() / 1e6
		view.SpeedMbps = &mbps
	}
	return view
}

// SetSavedItems records the names actually used on disk.
func (t *Transfer) SetSavedItems(items []string) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.savedItems = slices.Clone(items)
}

// speedEvery is the shortest time a speed is measured over.
const speedEvery = 500 * time.Millisecond

// speedometer measures the speed between looks at the byte count, so the
// copy loops only add to a counter. Each measurement covers at least
// speedEvery, and one that saw no new bytes reads zero.
type speedometer struct {
	bytes int64
	at    time.Time
	mbps  float64
}

func (s *speedometer) read(bytes int64, now time.Time) float64 {
	if s.at.IsZero() {
		s.bytes, s.at = bytes, now
		return 0
	}
	if elapsed := now.Sub(s.at); elapsed >= speedEvery {
		s.mbps = float64(bytes-s.bytes) * 8 / elapsed.Seconds() / 1e6
		s.bytes, s.at = bytes, now
	}
	return s.mbps
}

func progress(done, size int64, status Status) int {
	switch {
	case status == Complete || status == Shared:
		return 100
	case size <= 0:
		return 0
	}
	return int(min(done, size) * 100 / size)
}

package peer

import (
	"errors"
	"sync"

	"github.com/sprytnyk/loka/internal/trust"
)

// pinned is the receiver as its first connection showed it. Every later
// connection of the same transfer must show the same certificate.
type pinned struct {
	store           *trust.Store
	want            string // the device picked, if any
	wantFingerprint string // the certificate it must show and still be remembered with

	mu              sync.Mutex
	id, fingerprint string
	standing        trust.Standing
}

// errNoLongerRemembered is a device forgotten, or remembered with another
// certificate, while Loka searched for it after its saved address failed.
var errNoLongerRemembered = errors.New("The device you picked is no longer remembered with this certificate, so Loka stopped. Send to it again from the numbered list")

// ErrNotPicked is another device answering at the address of the one
// picked: one posing as it, or one that took its address.
var ErrNotPicked = errors.New("Another device answered at this address, not the one you picked. It may be posing as it")

func (p *pinned) check(id, fingerprint string) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fingerprint != "" {
		if id != p.id || fingerprint != p.fingerprint {
			return errors.New("The other device's certificate changed during the transfer")
		}
		return nil
	}
	if p.want != "" && id != p.want {
		return ErrNotPicked
	}
	standing, known, err := p.store.Check(id, fingerprint)
	if err != nil {
		return err
	}
	if standing == trust.Changed {
		return &trust.ChangedError{Device: known}
	}
	if p.wantFingerprint != "" && (fingerprint != p.wantFingerprint || standing != trust.Known) {
		return errNoLongerRemembered
	}
	p.id, p.fingerprint, p.standing = id, fingerprint, standing
	return nil
}

func (p *pinned) snapshot() (trust.Device, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return trust.Device{ID: p.id, Fingerprint: p.fingerprint}, p.fingerprint != "" && p.standing == trust.New
}

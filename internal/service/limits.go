package service

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/sprytnyk/loka/internal/transfer"
)

// ErrTooManyOffers refuses an offer while many others wait for an answer.
var ErrTooManyOffers = errors.New("The receiver has too many offers waiting. Try again later")

// ErrPairingLimit refuses a Loka while the pairing budget is spent.
var ErrPairingLimit = errors.New("The receiver refuses Lokas it hasn't seen before for a minute, as several didn't finish pairing. Try again later")

// ErrPairingLimitKnown refuses a remembered Loka while its own pairing
// budget is spent.
var ErrPairingLimitKnown = errors.New("The receiver refuses this device for a minute, as it started pairing several times and didn't finish. Try again later")

// maxOffers is how many incoming offers may wait at once, in pairing or
// for the person's answer.
const maxOffers = 16

// keptForKnown is how many of those places only remembered Lokas may
// take. Anyone can offer as a new Loka, and anyone with the phone link from
// a browser, so a flood of those can't lock out a remembered device.
const keptForKnown = 4

// waitsHere reports whether an incoming transfer takes one of those
// places: an offer in pairing or waiting for the person, text waiting for
// its sender, or text waiting to be read.
func waitsHere(t *transfer.Transfer) bool {
	if t.Direction != transfer.Incoming {
		return false
	}
	switch t.Status() {
	case transfer.Pairing, transfer.Waiting:
		return true
	case transfer.Accepted, transfer.Receiving:
		return t.Kind == transfer.Text
	}
	return t.Unread()
}

// fromUnknown reports whether t comes from a browser or a new Loka, which
// may not take the places kept for remembered Lokas.
func fromUnknown(t *transfer.Transfer) bool {
	return t.Browser || t.NewDevice()
}

func (s *Session) admit(t *transfer.Transfer) (*transfer.Transfer, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil, context.Canceled
	}
	waiting, unknown := 0, 0
	for _, other := range s.Transfers.All() {
		if !waitsHere(other) {
			continue
		}
		waiting++
		if fromUnknown(other) {
			unknown++
		}
	}
	if waiting >= maxOffers || fromUnknown(t) && unknown >= maxOffers-keptForKnown {
		return nil, ErrTooManyOffers
	}
	switch t.Status() {
	case transfer.Pairing:
		if err := s.takePairingTryLocked(t); err != nil {
			return nil, err
		}
		s.expire(t, transfer.Pairing, errPairingTimeout)
	case transfer.Accepted:
		s.expire(t, transfer.Accepted, errTextLate)
	default:
		s.expire(t, transfer.Waiting, errNoAnswer)
	}
	t.Secret = transfer.RandomToken(24)
	s.Transfers.Add(t)
	return t, nil
}

// Pairing limits. A device in the middle can work out the receiver's
// code from each answer to an offer, and reveal only the offer whose code
// matches the sender's. So each offer from a Loka spends a try, and only
// the person accepting it gives the try back. Tries also come back slowly
// on their own. New devices share one budget, as anyone can make a new
// one. Each remembered device has its own, so a flood of offers from
// others can't hold it off, and it can't keep trying either.
const pairingTries = 10

const pairingRefill = 30 * time.Second

// warnFor is how long the page warns after a budget ran out.
const warnFor = 10 * time.Minute

type pairingBudget struct {
	used      int       // tries spent and not yet back
	since     time.Time // when the last try came back on its own
	exhausted time.Time // when an offer last found no try left
}

// budgetFor returns the key of the budget an offer from t spends.
func budgetFor(t *transfer.Transfer) string {
	if t.NewDevice() {
		return ""
	}
	return t.DeviceID
}

func (s *Session) takePairingTryLocked(t *transfer.Transfer) error {
	key := budgetFor(t)
	budget := s.budgets[key]
	if budget == nil {
		budget = &pairingBudget{}
		s.budgets[key] = budget
	}
	if budget.take(time.Now()) {
		return nil
	}
	if t.NewDevice() {
		return ErrPairingLimit
	}
	return ErrPairingLimitKnown
}

func (s *Session) giveBack(t *transfer.Transfer) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if b := s.budgets[budgetFor(t)]; b != nil {
		b.used = max(b.used-1, 0)
	}
}

func (b *pairingBudget) take(now time.Time) bool {
	for b.used > 0 && now.Sub(b.since) >= pairingRefill {
		b.used--
		b.since = b.since.Add(pairingRefill)
	}
	if b.used >= pairingTries {
		b.exhausted = now
		return false
	}
	if b.used == 0 {
		b.since = now
	}
	b.used++
	return true
}

// exhausted returns the key of a budget that ran out lately, the new
// devices' one first, and whether there is one.
func (s *Session) exhausted(now time.Time) (key string, ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for k, b := range s.budgets {
		if !b.exhausted.IsZero() && now.Sub(b.exhausted) < warnFor && (!ok || k < key) {
			key, ok = k, true
		}
	}
	return key, ok
}

// pairingWarning tells the person why a remembered device is refused for
// a while.
func pairingWarning(name string) string {
	return fmt.Sprintf("%s started pairing here several times and didn't finish. It may be trying to sit between two Lokas, so it waits for a minute", name)
}

// Warning is what the person should know about this device, if anything.
func (s *Session) Warning() string {
	key, ok := s.exhausted(time.Now())
	if !ok {
		return ""
	}
	if key == "" {
		return "Several Lokas started pairing here and didn't finish. Another device may be trying to sit between two Lokas, so Lokas not seen before wait for a minute"
	}
	devices, _ := s.Trust.Devices()
	for _, d := range devices {
		if d.ID == key {
			return pairingWarning(d.Name)
		}
	}
	return pairingWarning("A remembered device")
}

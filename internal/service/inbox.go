package service

import (
	"cmp"
	"crypto/subtle"
	"crypto/x509"
	"errors"
	"slices"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/peer"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

var (
	ErrNeedsReceiveToken = errors.New("To send from a browser, open the link or QR code the receiver shows")
	ErrChangedDevice     = errors.New("The receiver remembers this device with a different certificate and refused the transfer")
	ErrCodeMismatch      = errors.New("The pairing code didn't check out, so the transfer stopped")
	errPairingTimeout    = errors.New("The sender didn't finish pairing in time")
	errNoAnswer          = errors.New("Nobody answered the offer within a minute")
	errTextLate          = errors.New("The sender didn't send the text in time")
	errUploadLate        = errors.New("The sender didn't start sending in time")
)

func checkOffer(o peer.Offer) error {
	switch o.Kind {
	case transfer.Files:
		if o.Size < 0 || len(o.Items) == 0 {
			return peer.ErrInvalidOffer
		}
	case transfer.Text:
		if len(o.Items) != 0 || o.Size <= 0 {
			return peer.ErrInvalidOffer
		}
		if o.Size > transfer.MaxText {
			return ErrTextTooLong
		}
	default:
		return peer.ErrInvalidOffer
	}
	return nil
}

func (s *Session) Offer(o peer.Offer, host string, cert *x509.Certificate) (*transfer.Transfer, error) {
	if err := checkOffer(o); err != nil {
		return nil, err
	}
	items := slices.Clone(o.Items[:min(len(o.Items), transfer.MaxOfferItems)])
	for i := range items {
		items[i] = network.Truncate(items[i], 255)
	}
	if cert == nil {
		if subtle.ConstantTimeCompare([]byte(o.Token), []byte(s.ReceiveToken)) != 1 {
			return nil, ErrNeedsReceiveToken
		}
		status := transfer.Waiting
		if o.Kind == transfer.Text {
			status = transfer.Accepted
		}
		t := transfer.New(transfer.Incoming, host, items, o.Size, status)
		t.Kind, t.Browser = o.Kind, true
		return s.admit(t)
	}
	if len(o.Commitment) != trust.CommitmentSize {
		return nil, peer.ErrInvalidOffer
	}
	name := cmp.Or(network.Truncate(o.Name, 255), host)
	t := transfer.New(transfer.Incoming, name, items, o.Size, transfer.Pairing)
	t.Kind = o.Kind
	t.DeviceID, t.Fingerprint = trust.Identify(cert)
	t.Commitment, t.Nonce = o.Commitment, trust.Nonce()
	standing, known, err := s.Trust.Check(t.DeviceID, t.Fingerprint)
	if err != nil {
		return nil, err
	}
	switch standing {
	case trust.Changed:
		s.refuseChanged(t, known)
		return nil, ErrChangedDevice
	case trust.New:
		t.MarkNewDevice()
	}
	return s.admit(t)
}

func (s *Session) refuseChanged(t *transfer.Transfer, known trust.Device) {
	refusal := &trust.ChangedError{Device: known}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	for _, other := range s.Transfers.All() {
		if other.Direction != transfer.Incoming || other.DeviceID != known.ID {
			continue
		}
		if other.Status() == transfer.Failed && other.View().Error == refusal.Error() {
			return
		}
	}
	t.Peer = known.Name
	s.Transfers.Add(t)
	t.Finish(refusal)
}

func (s *Session) Reveal(t *transfer.Transfer, req peer.RevealRequest) error {
	if trust.Commit(req.Nonce) != t.Commitment {
		t.Finish(ErrCodeMismatch)
		return ErrCodeMismatch
	}
	if !t.Pair(trust.Code(t.Fingerprint, s.Trust.Fingerprint(), req.Nonce, t.Nonce)) {
		return peer.ErrDeclined
	}
	if t.Kind == transfer.Text && req.ReceiverKnown && !t.NewDevice() {
		s.Accept(t, "")
	} else {
		s.expire(t, transfer.Waiting, errNoAnswer)
	}
	return nil
}

func (s *Session) expire(t *transfer.Transfer, status transfer.Status, reason error) {
	timeout := s.AnswerTimeout
	if status == transfer.Pairing {
		timeout = s.PairingTimeout
	}
	time.AfterFunc(timeout, func() { t.Expire(status, reason) })
}

func (s *Session) LastDestination() string {
	if d := s.destination.Load(); d != nil {
		return *d
	}
	return ""
}

func (s *Session) Accept(t *transfer.Transfer, destination string) bool {
	if !t.Accept(destination) {
		return false
	}
	if t.Kind == transfer.Text {
		s.expire(t, transfer.Accepted, errTextLate)
	} else {
		s.expire(t, transfer.Accepted, errUploadLate)
		s.destination.Store(&destination)
	}
	if t.DeviceID != "" {
		s.giveBack(t)
		s.Trust.Remember(trust.Device{ID: t.DeviceID, Name: t.Peer, Fingerprint: t.Fingerprint})
	}
	return true
}

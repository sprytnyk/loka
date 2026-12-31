package server

import (
	"context"
	"crypto/x509"
	"errors"
	"net"
	"net/http"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/peer"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
)

var errNeedsHTTPS = errors.New("Loka takes offers only over HTTPS")

func (s *Server) offer(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil {
		writeError(w, http.StatusUpgradeRequired, errNeedsHTTPS)
		return
	}
	var o peer.Offer
	if !readJSON(w, r, &o, maxJSONRequest) {
		return
	}
	var cert *x509.Certificate
	if len(r.TLS.PeerCertificates) > 0 {
		cert = r.TLS.PeerCertificates[0]
	}
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	t, err := s.Session.Offer(o, host, cert)
	if err != nil {
		writeError(w, offerStatus(err), err)
		return
	}
	writeJSON(w, http.StatusOK, peer.OfferReply{ID: t.ID, Secret: t.Secret, Name: s.Session.Name, Nonce: t.Nonce})
}

func offerStatus(err error) int {
	switch {
	case errors.Is(err, peer.ErrInvalidOffer), errors.Is(err, service.ErrTextTooLong):
		return http.StatusBadRequest
	case errors.Is(err, service.ErrNeedsReceiveToken), errors.Is(err, service.ErrChangedDevice):
		return http.StatusForbidden
	case errors.Is(err, service.ErrTooManyOffers):
		return http.StatusServiceUnavailable
	case errors.Is(err, service.ErrPairingLimit), errors.Is(err, service.ErrPairingLimitKnown):
		return http.StatusTooManyRequests
	default:
		return http.StatusInternalServerError
	}
}

func (s *Server) peerReveal(w http.ResponseWriter, r *http.Request, t *transfer.Transfer) {
	var req peer.RevealRequest
	if !readJSON(w, r, &req, maxJSONRequest) {
		return
	}
	if err := s.Session.Reveal(t, req); err != nil {
		status := http.StatusBadRequest
		if errors.Is(err, peer.ErrDeclined) {
			status = http.StatusConflict
		}
		writeError(w, status, err)
		return
	}
	writeOK(w)
}

func peerStatus(w http.ResponseWriter, _ *http.Request, t *transfer.Transfer) {
	v := t.View()
	writeJSON(w, http.StatusOK, peer.StatusReply{Status: v.Status, Error: v.Error})
}

func peerCancel(w http.ResponseWriter, _ *http.Request, t *transfer.Transfer) {
	t.Stop()
	writeOK(w)
}

func (s *Server) beginUpload(t *transfer.Transfer) bool {
	s.uploadMu.Lock()
	defer s.uploadMu.Unlock()
	if s.stopping || !t.Move(transfer.Receiving, transfer.Accepted) {
		return false
	}
	s.uploads.Add(1)
	return true
}

func (s *Server) peerUpload(w http.ResponseWriter, r *http.Request, t *transfer.Transfer) {
	w.Header().Set("Connection", "close")
	if !s.beginUpload(t) {
		writeError(w, http.StatusConflict, errors.New("The transfer is not accepted"))
		return
	}
	defer s.uploads.Done()
	network.Prove(r.Context())
	rc := http.NewResponseController(w)
	if t.Kind == transfer.Text {
		rc.SetReadDeadline(time.Now().Add(time.Minute))
	}
	interrupt := func() { rc.SetReadDeadline(time.Now()) }
	stop := context.AfterFunc(t.Context(), interrupt)
	defer stop()
	err := service.Receive(t, r.Body, interrupt)
	switch {
	case errors.Is(err, service.ErrReceiverCancelled):
		writeError(w, http.StatusConflict, err)
	case err != nil:
		writeError(w, http.StatusBadRequest, err)
	case t.Kind == transfer.Text:
		writeJSON(w, http.StatusOK, map[string]any{"status": transfer.Complete})
	default:
		writeJSON(w, http.StatusOK, map[string]any{"status": transfer.Complete, "speed_mbps": t.View().SpeedMbps})
	}
}

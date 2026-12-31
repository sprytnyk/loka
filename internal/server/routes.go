package server

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"strings"

	"github.com/sprytnyk/loka/internal/transfer"
)

// CAPath is where browsers download this device's certificate authority.
const CAPath = "/loka-ca.crt"

// Handler answers the page, its API, other Lokas and browsers. Browsers
// on other devices must use HTTPS: over plain HTTP they get only the page
// that moves them to it and the certificate authority to install. With
// OnlyLinks, as for loka share, nobody can accept a transfer, so only the
// links are served.
func (s *Server) Handler() http.Handler {
	plain := http.NewServeMux()
	mux := http.NewServeMux()
	for _, routes := range []*http.ServeMux{plain, mux} {
		routes.HandleFunc("GET /{$}", s.index)
		routes.HandleFunc("GET "+CAPath, s.caCertificate)
	}
	mux.HandleFunc("GET /download/{token}", s.download)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.TLS == nil && !fromThisDevice(r) {
			plain.ServeHTTP(w, r)
			return
		}
		mux.ServeHTTP(w, r)
	})
	if s.OnlyLinks {
		return handler
	}
	plain.HandleFunc("POST /peer/offer", s.offer) // to tell an old Loka why it can't send
	mux.HandleFunc("POST /peer/offer", s.offer)
	mux.HandleFunc("POST /peer/reveal/{id}", s.peer(s.peerReveal))
	mux.HandleFunc("GET /peer/status/{id}", s.peer(peerStatus))
	mux.HandleFunc("POST /peer/cancel/{id}", s.peer(peerCancel))
	mux.HandleFunc("POST /peer/upload/{id}", s.peer(s.peerUpload))

	mux.HandleFunc("GET /api/state", s.local(s.state))
	mux.HandleFunc("POST /api/pick", s.local(s.pickPaths))
	mux.HandleFunc("POST /api/upload", s.local(s.upload))
	mux.HandleFunc("POST /api/send", s.local(s.send))
	mux.HandleFunc("POST /api/accept", s.local(s.accept))
	mux.HandleFunc("POST /api/decline", s.local(s.decline))
	mux.HandleFunc("POST /api/cancel", s.local(s.cancel))
	mux.HandleFunc("POST /api/clear-transfers", s.local(s.clearTransfers))
	mux.HandleFunc("POST /api/text", s.local(s.readText))
	mux.HandleFunc("POST /api/dismiss", s.local(s.dismiss))
	mux.HandleFunc("POST /api/share", s.local(s.share))
	mux.HandleFunc("POST /api/qr", s.local(s.qrCode))
	return handler
}

// fromThisDevice reports whether a request comes from this device, under a
// local host name. Checking the host name stops other web sites from
// reaching Loka through a DNS name that points at 127.0.0.1.
func fromThisDevice(r *http.Request) bool {
	client, _, _ := net.SplitHostPort(r.RemoteAddr)
	host, _, err := net.SplitHostPort(r.Host)
	if err != nil {
		host = r.Host
	}
	ip := net.ParseIP(client)
	return ip != nil && ip.IsLoopback() && (host == "localhost" || net.ParseIP(strings.Trim(host, "[]")).IsLoopback())
}

// local lets through only requests from this device's page.
func (s *Server) local(h http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		key := r.Header.Get("X-Loka-Key")
		if !fromThisDevice(r) || subtle.ConstantTimeCompare([]byte(key), []byte(s.key)) != 1 {
			writeError(w, http.StatusForbidden, errors.New("Local access only"))
			return
		}
		h(w, r)
	}
}

// peer finds the incoming transfer named in the path and lets through only
// the device that offered it.
func (s *Server) peer(h func(http.ResponseWriter, *http.Request, *transfer.Transfer)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		t := s.Session.Transfers.Get(r.PathValue("id"))
		secret := r.Header.Get("X-Transfer-Secret")
		if t == nil || t.Direction != transfer.Incoming || subtle.ConstantTimeCompare([]byte(secret), []byte(t.Secret)) != 1 {
			writeError(w, http.StatusNotFound, errors.New("Not found"))
			return
		}
		h(w, r, t)
	}
}

const maxJSONRequest = 1 << 20

// maxTextRequest is how big a request from the page that carries text may
// be. JSON may write a byte of text as six.
const maxTextRequest = 6*transfer.MaxText + 1<<16

func readJSON(w http.ResponseWriter, r *http.Request, v any, limit int64) bool {
	r.Body = http.MaxBytesReader(w, r.Body, limit)
	if err := json.NewDecoder(r.Body).Decode(v); err != nil {
		writeError(w, http.StatusBadRequest, fmt.Errorf("Invalid request: %w", err))
		return false
	}
	return true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, err error) {
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func writeOK(w http.ResponseWriter) {
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

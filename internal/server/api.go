package server

import (
	"errors"
	"net/http"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/transfer"
)

// state is everything the page shows.
type state struct {
	Name           string          `json:"name"`
	Peers          []network.Peer  `json:"peers"`
	Transfers      []transfer.View `json:"transfers"`
	Addresses      []string        `json:"addresses"`
	Destination    string          `json:"destination"`
	DiscoveryError string          `json:"discovery_error"`
	Searching      bool            `json:"searching"` // answers to this device's query may still come
	Warnings       []string        `json:"warnings,omitempty"`
}

func (s *Server) state(w http.ResponseWriter, _ *http.Request) {
	st := state{
		Name:      s.Session.Name,
		Transfers: []transfer.View{},
		Addresses: network.LocalAddresses(),
	}
	if warning := s.Session.Warning(); warning != "" {
		st.Warnings = append(st.Warnings, warning)
	}
	st.Warnings = append(st.Warnings, s.Session.Trust.AddressProblems(st.Addresses)...)
	if s.Devices != nil {
		st.Peers, st.DiscoveryError, st.Searching = s.Devices.Status()
	}
	if st.Peers == nil {
		st.Peers = []network.Peer{}
	}
	if st.Addresses == nil {
		st.Addresses = []string{}
	}
	for _, t := range s.Session.Transfers.All() {
		st.Transfers = append(st.Transfers, t.View())
	}
	st.Destination = s.Session.LastDestination()
	writeJSON(w, http.StatusOK, st)
}

func (s *Server) send(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Paths []string `json:"paths"`
		Text  string   `json:"text"` // sent instead of paths when not empty
		Host  string   `json:"host"`
		Port  int      `json:"port"`
		ID    string   `json:"id"` // the device picked from the list, if any
	}
	if !readJSON(w, r, &req, maxTextRequest) {
		return
	}
	if req.Host == "" {
		writeError(w, http.StatusBadRequest, errors.New("Enter the device address"))
		return
	}
	t, err := s.Session.Send(req.Paths, req.Text, network.Peer{Host: req.Host, Port: req.Port, ID: req.ID})
	if err != nil {
		writeError(w, http.StatusBadRequest, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"id": t.ID})
}

func (s *Server) accept(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID          string `json:"id"`
		Destination string `json:"destination"`
	}
	if !readJSON(w, r, &req, maxJSONRequest) {
		return
	}
	t := s.Session.Transfers.Get(req.ID)
	if t == nil || t.Direction != transfer.Incoming {
		writeError(w, http.StatusNotFound, errors.New("Not found"))
		return
	}
	var destination string
	if t.Kind != transfer.Text {
		var err error
		if destination, err = repository.ExistingDir(req.Destination); err != nil {
			writeError(w, http.StatusBadRequest, err)
			return
		}
	}
	if !s.Session.Accept(t, destination) {
		writeError(w, http.StatusConflict, errors.New("The transfer is no longer waiting"))
		return
	}
	writeOK(w)
}

func (s *Server) requestedTransfer(w http.ResponseWriter, r *http.Request) *transfer.Transfer {
	var req struct {
		ID string `json:"id"`
	}
	if !readJSON(w, r, &req, maxJSONRequest) {
		return nil
	}
	t := s.Session.Transfers.Get(req.ID)
	if t == nil {
		writeError(w, http.StatusNotFound, errors.New("Not found"))
	}
	return t
}

func (s *Server) decline(w http.ResponseWriter, r *http.Request) {
	t := s.requestedTransfer(w, r)
	if t == nil {
		return
	}
	if !t.Decline() {
		writeError(w, http.StatusConflict, errors.New("The transfer is no longer waiting"))
		return
	}
	writeOK(w)
}

func (s *Server) cancel(w http.ResponseWriter, r *http.Request) {
	if t := s.requestedTransfer(w, r); t != nil {
		t.Stop()
		writeOK(w)
	}
}

func (s *Server) clearTransfers(w http.ResponseWriter, _ *http.Request) {
	s.Session.Transfers.ClearEnded()
	writeOK(w)
}

// receivedText finds the incoming text named in a request from the page.
func (s *Server) receivedText(w http.ResponseWriter, r *http.Request) *transfer.Transfer {
	t := s.requestedTransfer(w, r)
	if t == nil {
		return nil
	}
	if t.Direction != transfer.Incoming || t.Kind != transfer.Text {
		writeError(w, http.StatusNotFound, errors.New("Not found"))
		return nil
	}
	return t
}

// readText gives the page text that arrived and wasn't read yet.
func (s *Server) readText(w http.ResponseWriter, r *http.Request) {
	t := s.receivedText(w, r)
	if t == nil {
		return
	}
	text := t.Text()
	if text == "" {
		writeError(w, http.StatusGone, errors.New("The text was already closed"))
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"text": text})
}

// dismiss drops text the person has read.
func (s *Server) dismiss(w http.ResponseWriter, r *http.Request) {
	if t := s.receivedText(w, r); t != nil {
		t.Dismiss()
		writeOK(w)
	}
}

package server

import (
	"net/http"
	"testing"

	"github.com/sprytnyk/loka/internal/transfer"
)

func TestInvalidPageRequestsLeaveTransfersAlone(t *testing.T) {
	s, base := startServer(t)
	for _, path := range []string{"send", "accept", "decline", "share", "pick", "qr"} {
		var reply struct{ Error string }
		code := api(t, s, base, "/api/"+path, "invalid", &reply)
		if code != http.StatusBadRequest || reply.Error == "" {
			t.Errorf("%s with invalid JSON type answered %d, %q", path, code, reply.Error)
		}
	}
	for _, path := range []string{"accept", "decline", "cancel", "text", "dismiss"} {
		code := api(t, s, base, "/api/"+path, map[string]string{"id": "missing"}, nil)
		if code != http.StatusNotFound {
			t.Errorf("%s with a missing transfer answered %d", path, code)
		}
	}
	if code := api(t, s, base, "/api/send", map[string]string{"text": "hello"}, nil); code != http.StatusBadRequest {
		t.Errorf("send without a host answered %d", code)
	}
	if len(s.Session.Transfers.All()) != 0 {
		t.Fatal("invalid request created a transfer")
	}
}

func TestPageActionsRespectTransferDirectionAndStatus(t *testing.T) {
	s, base := startServer(t)
	out := transfer.NewText(transfer.Outgoing, "desk", "note", transfer.Waiting)
	in := transfer.New(transfer.Incoming, "phone", []string{"photo"}, 1, transfer.Waiting)
	s.Session.Transfers.Add(out)
	s.Session.Transfers.Add(in)
	dir := t.TempDir()
	for _, tc := range []struct {
		action string
		tr     *transfer.Transfer
		want   int
	}{
		{"accept", out, http.StatusNotFound},
		{"decline", out, http.StatusConflict},
		{"text", out, http.StatusNotFound},
		{"dismiss", out, http.StatusNotFound},
		{"text", in, http.StatusNotFound},
		{"accept", in, http.StatusOK},
		{"accept", in, http.StatusConflict},
		{"decline", in, http.StatusConflict},
	} {
		body := map[string]string{"id": tc.tr.ID, "destination": dir}
		if code := api(t, s, base, "/api/"+tc.action, body, nil); code != tc.want {
			t.Errorf("%s on %s transfer answered %d, want %d", tc.action, tc.tr.Direction, code, tc.want)
		}
	}
	if out.Status() != transfer.Waiting || out.Text() != "note" {
		t.Fatal("page changed the outgoing transfer")
	}
	if in.Status() != transfer.Accepted || in.Destination() != dir {
		t.Fatal("page lost the accepted destination")
	}
}

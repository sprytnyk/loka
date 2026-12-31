package service

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

func TestRetryOnlyWhenOfferRouteIsMissing(t *testing.T) {
	sender, err := repository.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	receiver, err := repository.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		path  string
		code  int
		retry bool
	}{
		{"/peer/offer", 404, true},
		{"/peer/offer", 405, true},
		{"/peer/offer", 503, false},
		{"/peer/reveal/test", 404, false},
		{"/peer/status/test", 404, false},
		{"/peer/upload/test", 405, false},
	} {
		t.Run(tc.path+"/"+http.StatusText(tc.code), func(t *testing.T) {
			secret := transfer.RandomToken(24)
			s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path != "/peer/offer" && r.Header.Get("X-Transfer-Secret") != secret {
					t.Error("missing transfer authorization")
				}
				if r.URL.Path == tc.path {
					http.Error(w, `{"error":"failed request"}`, tc.code)
					return
				}
				switch r.Method + " " + r.URL.Path {
				case "POST /peer/offer":
					json.NewEncoder(w).Encode(map[string]string{"id": "test", "secret": secret, "nonce": trust.Nonce()})
				case "POST /peer/cancel/test", "POST /peer/reveal/test":
					io.WriteString(w, `{"ok":true}`)
				case "GET /peer/status/test":
					io.WriteString(w, `{"status":"accepted"}`)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					w.WriteHeader(http.StatusBadRequest)
				}
			}))
			s.TLS = receiver.ServerConfig()
			s.StartTLS()
			defer s.Close()

			addr := s.Listener.Addr().(*net.TCPAddr)
			out := transfer.NewText(transfer.Outgoing, "receiver", "hello", transfer.Pairing)
			err := SendTo(out, nil, sender, "sender", network.Peer{Host: addr.IP.String(), Port: addr.Port, ID: receiver.ID})
			if err == nil || err.Error() != "failed request" {
				t.Fatalf("send returned %v", err)
			}
			unavailable, retry := errors.AsType[*noOffersError](err)
			if retry != tc.retry || retry && unavailable.fingerprint != receiver.Fingerprint() {
				t.Fatalf("retry = %v, want %v with the original receiver", retry, tc.retry)
			}
		})
	}
}

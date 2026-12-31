package peer

import (
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

func openTrust(t *testing.T) *trust.Store {
	t.Helper()
	store, err := repository.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return store
}

func TestStatusDoesNotForwardTransferSecretOnRedirect(t *testing.T) {
	sender, receiver := openTrust(t), openTrust(t)
	offer := OfferReply{ID: "test", Secret: transfer.RandomToken(24)}
	var requests atomic.Int32
	s := httptest.NewUnstartedServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		if r.URL.Path != "/peer/status/test" {
			t.Error("client followed a redirect")
			w.WriteHeader(http.StatusForbidden)
			return
		}
		if r.Header.Get("X-Transfer-Secret") != offer.Secret {
			t.Error("missing authorization on the original request")
		}
		http.Redirect(w, r, "/other", http.StatusTemporaryRedirect)
	}))
	s.TLS = receiver.ServerConfig()
	s.StartTLS()
	defer s.Close()

	addr := s.Listener.Addr().(*net.TCPAddr)
	client := NewClient(sender, network.Peer{ID: receiver.ID, Host: addr.IP.String(), Port: addr.Port}, "")
	defer client.Close()
	if _, err := client.Status(t.Context(), offer); err == nil {
		t.Fatal("redirect was accepted as a status reply")
	}
	if got := requests.Load(); got != 1 {
		t.Fatalf("status made %d requests, want one", got)
	}
}

func TestReceiverStaysPinnedAcrossConnections(t *testing.T) {
	store := openTrust(t)
	p := pinned{store: store}
	if err := p.check("desk", "first"); err != nil {
		t.Fatal(err)
	}
	if err := p.check("laptop", "first"); err == nil {
		t.Fatal("accepted a different device ID")
	}
	if err := p.check("desk", "second"); err == nil {
		t.Fatal("accepted a different certificate")
	}
	if err := p.check("desk", "first"); err != nil {
		t.Fatalf("original receiver was no longer allowed: %v", err)
	}

	retry := pinned{store: store, want: "desk", wantFingerprint: "first"}
	if err := retry.check("desk", "first"); !errors.Is(err, errNoLongerRemembered) {
		t.Fatalf("retry with an unremembered certificate returned %v", err)
	}
}

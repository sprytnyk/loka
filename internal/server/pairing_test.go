package server

import (
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"regexp"
	"strconv"
	"testing"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/peer"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/treetest"
	"github.com/sprytnyk/loka/internal/trust"
)

// lokaClient makes requests as a Loka with this identity, trusting any
// receiver.
func lokaClient(store *trust.Store) *http.Client {
	config := store.ClientConfig(func(id, fingerprint string) error { return nil })
	return &http.Client{Transport: &http.Transport{TLSClientConfig: config}}
}

// tryOffer offers a file from a Loka that commits to nonce, and returns
// the reply or why it was refused.
func tryOffer(t *testing.T, client *http.Client, base, nonce string) (peer.OfferReply, error) {
	t.Helper()
	var reply peer.OfferReply
	o := peer.Offer{Name: "laptop", Items: []string{"f"}, Size: 1, Commitment: trust.Commit(nonce)}
	err := peer.Call(t.Context(), client, http.MethodPost, secure(base)+"/peer/offer", "", o, &reply)
	return reply, err
}

// offerFrom offers a file from a Loka that commits to nonce.
func offerFrom(t *testing.T, client *http.Client, base, nonce string) peer.OfferReply {
	t.Helper()
	reply, err := tryOffer(t, client, base, nonce)
	if err != nil {
		t.Fatal(err)
	}
	return reply
}

// reveal reveals nonce for the offer in reply.
func reveal(t *testing.T, client *http.Client, base string, reply peer.OfferReply, nonce string) error {
	t.Helper()
	body := map[string]string{"nonce": nonce}
	return peer.Call(t.Context(), client, http.MethodPost, secure(base)+"/peer/reveal/"+reply.ID, reply.Secret, body, nil)
}

func oneFile(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	treetest.Write(t, dir, map[string]string{"file": "abc"})
	return filepath.Join(dir, "file")
}

// TestBothSidesShowTheSameCode sends between two Lokas and checks that the
// offer waits for an answer only once both sides show one code.
func TestBothSidesShowTheSameCode(t *testing.T) {
	t.Parallel()
	receiver, host, port, _ := startRecorded(t)
	out := sendFrom(t, openTrust(t), []string{oneFile(t)}, host, port)
	in := waitForIncomingStatus(t, receiver, transfer.Waiting)
	got, want := out.View().Code, in.View().Code
	if !regexp.MustCompile(`^\d{3} \d{3}$`).MatchString(want) || got != want {
		t.Fatalf("sender shows %q, receiver %q", got, want)
	}
	receiver.Session.Accept(in, t.TempDir())
	if v := waitForEnd(t, out); v.Status != transfer.Complete {
		t.Fatalf("sender ended %+v", v)
	}
}

// TestDeviceInTheMiddleChangesTheCode puts a device between sender and
// receiver that shows its own certificate to each and passes everything
// else on, and checks the two codes differ.
func TestDeviceInTheMiddleChangesTheCode(t *testing.T) {
	receiver, host, port, _ := startRecorded(t)
	middle := openTrust(t)
	proxy := httputil.NewSingleHostReverseProxy(&url.URL{Scheme: "https", Host: net.JoinHostPort(host, strconv.Itoa(port))})
	proxy.Transport = lokaClient(middle).Transport
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	_, secure := network.Split(ln, middle.ServerConfig())
	srv := &http.Server{Handler: proxy}
	go srv.Serve(secure)
	t.Cleanup(func() { srv.Close() })

	out := sendFrom(t, openTrust(t), []string{oneFile(t)}, "127.0.0.1", ln.Addr().(*net.TCPAddr).Port)
	in := waitForIncomingStatus(t, receiver, transfer.Waiting)
	if got, other := out.View().Code, in.View().Code; got == "" || got == other {
		t.Fatalf("sender shows %q, receiver %q", got, other)
	}
	out.Stop()
}

// TestRevealMustMatchTheOffer has a Loka reveal another nonce than it
// committed to, and checks the offer can't be accepted and then stops.
func TestRevealMustMatchTheOffer(t *testing.T) {
	receiver, base := startServer(t)
	client := lokaClient(openTrust(t))
	reply := offerFrom(t, client, base, trust.Nonce())
	in := receiver.Session.Transfers.Get(reply.ID)
	if in.Status() != transfer.Pairing || receiver.Session.Accept(in, t.TempDir()) {
		t.Fatalf("an offer without a code could be accepted: %+v", in.View())
	}
	if err := reveal(t, client, base, reply, trust.Nonce()); err == nil || err.Error() != service.ErrCodeMismatch.Error() {
		t.Fatalf("reveal answered %v", err)
	}
	if v := in.View(); v.Status != transfer.Failed || v.Code != "" {
		t.Fatalf("offer %+v", v)
	}
}

// TestDeclineWhilePairing declines an offer before its sender reveals,
// and checks the sender hears it was declined.
func TestDeclineWhilePairing(t *testing.T) {
	receiver, base := startServer(t)
	client := lokaClient(openTrust(t))
	nonce := trust.Nonce()
	reply := offerFrom(t, client, base, nonce)
	receiver.Session.Transfers.Get(reply.ID).Stop()
	if err := reveal(t, client, base, reply, nonce); err == nil || err.Error() != peer.ErrDeclined.Error() {
		t.Fatalf("reveal answered %v", err)
	}
}

package server

import (
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/sprytnyk/loka/internal/peer"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

const (
	pairingTries = 10
	maxOffers    = 16
	keptForKnown = 4
)

func spendPairingTries(t *testing.T, receiver *Server, client *http.Client, base string) {
	t.Helper()
	for i := range pairingTries {
		reply, err := tryOffer(t, client, base, trust.Nonce())
		if err != nil {
			t.Fatalf("offer %d: %v", i, err)
		}
		receiver.Session.Transfers.Get(reply.ID).Stop()
	}
}

// TestDeviceInTheMiddleCantKeepTrying plays a device in the middle that
// offers again and again, to find a receiver's code that matches the
// sender's, and checks it soon runs out of tries and the person is warned.
func TestDeviceInTheMiddleCantKeepTrying(t *testing.T) {
	receiver, base := startServer(t)
	client := lokaClient(openTrust(t))
	spendPairingTries(t, receiver, client, base)
	if receiver.Session.Warning() != "" {
		t.Fatal("warned before any offer was refused")
	}
	if _, err := tryOffer(t, client, base, trust.Nonce()); err == nil || err.Error() != service.ErrPairingLimit.Error() {
		t.Fatalf("offer after %d tries answered %v", pairingTries, err)
	}
	if receiver.Session.Warning() != "Several Lokas started pairing here and didn't finish. Another device may be trying to sit between two Lokas, so Lokas not seen before wait for a minute" {
		t.Fatalf("warning %q", receiver.Session.Warning())
	}
}

func acceptFileOffer(t *testing.T, receiver *Server, client *http.Client, base string) *transfer.Transfer {
	t.Helper()
	nonce := trust.Nonce()
	reply := offerFrom(t, client, base, nonce)
	if err := reveal(t, client, base, reply, nonce); err != nil {
		t.Fatal(err)
	}
	tr := receiver.Session.Transfers.Get(reply.ID)
	if !receiver.Session.Accept(tr, t.TempDir()) {
		t.Fatal("could not accept")
	}
	return tr
}

// TestAcceptingGivesTheTryBack sends more transfers than there are tries,
// each accepted, and checks none is refused.
func TestAcceptingGivesTheTryBack(t *testing.T) {
	receiver, base := startServer(t)
	client := lokaClient(openTrust(t))
	for range pairingTries + 3 {
		acceptFileOffer(t, receiver, client, base)
	}
}

// TestUnrevealedOfferExpires checks an offer whose sender never reveals
// fails, so it stops counting as waiting.
func TestUnrevealedOfferExpires(t *testing.T) {
	receiver := newTestServer(t, "receiver")
	receiver.Session.PairingTimeout = 50 * time.Millisecond
	base := serve(t, receiver, nil)
	reply, err := tryOffer(t, lokaClient(openTrust(t)), base, trust.Nonce())
	if err != nil {
		t.Fatal(err)
	}
	if v := waitForEnd(t, receiver.Session.Transfers.Get(reply.ID)); v.Status != transfer.Failed || v.Error != "The sender didn't finish pairing in time" {
		t.Fatalf("offer ended %+v", v)
	}
}

func fillBrowserOffers(t *testing.T, receiver *Server, base string) peer.Offer {
	t.Helper()
	o := peer.Offer{Items: []string{"f"}, Size: 1, Token: receiver.Session.ReceiveToken}
	for i := range maxOffers - keptForKnown {
		if err := peer.Call(t.Context(), browser(receiver), http.MethodPost, secure(base)+"/peer/offer", "", o, nil); err != nil {
			t.Fatalf("offer %d: %v", i, err)
		}
	}
	return o
}

// TestTooManyOffersWait fills the places browsers may take, without
// spending pairing tries, and checks the next browser is refused. Then
// remembered devices fill the places kept for them, and the next one is
// refused too.
func TestTooManyOffersWait(t *testing.T) {
	receiver, base := startServer(t)
	o := fillBrowserOffers(t, receiver, base)
	err := peer.Call(t.Context(), browser(receiver), http.MethodPost, secure(base)+"/peer/offer", "", o, nil)
	if err == nil || err.Error() != service.ErrTooManyOffers.Error() {
		t.Fatalf("browser offer %d answered %v", maxOffers-keptForKnown+1, err)
	}
	for i := range keptForKnown {
		if _, err := tryOffer(t, rememberedClient(t, receiver, "desktop"), base, trust.Nonce()); err != nil {
			t.Fatalf("remembered device %d: %v", i, err)
		}
	}
	if _, err := tryOffer(t, rememberedClient(t, receiver, "desktop"), base, trust.Nonce()); err == nil || err.Error() != service.ErrTooManyOffers.Error() {
		t.Fatalf("offer %d answered %v", maxOffers+1, err)
	}
	for _, tr := range receiver.Session.Transfers.All() {
		tr.Stop()
	}
	client := lokaClient(openTrust(t))
	spendPairingTries(t, receiver, client, base)
}

// TestOfferNeedsARealCommitment offers without a commitment and with ones
// no Loka makes, and checks each is refused before the receiver keeps
// anything or spends a pairing try.
func TestOfferNeedsARealCommitment(t *testing.T) {
	receiver, base := startServer(t)
	client := lokaClient(openTrust(t))
	for _, commitment := range []string{"", "abc", strings.Repeat("a", 1<<19)} {
		o := peer.Offer{Name: "laptop", Items: []string{"f"}, Size: 1, Commitment: commitment}
		err := peer.Call(t.Context(), client, http.MethodPost, secure(base)+"/peer/offer", "", o, nil)
		if err == nil || err.Error() != "Invalid offer" {
			t.Fatalf("a commitment of %d characters answered %v", len(commitment), err)
		}
	}
	if n := len(receiver.Session.Transfers.All()); n != 0 {
		t.Fatalf("the receiver keeps %d transfers", n)
	}
	spendPairingTries(t, receiver, client, base)
}

// TestRememberedDevicesHaveTheirOwnTries uses up the tries of new devices,
// and checks a remembered device still gets through. Then that device
// keeps trying, as a device in the middle would, and checks it runs out
// of its own tries without holding off another remembered device.
func TestRememberedDevicesHaveTheirOwnTries(t *testing.T) {
	receiver, base := startServer(t)
	giveUp := func(client *http.Client) error {
		reply, err := tryOffer(t, client, base, trust.Nonce())
		if err == nil {
			receiver.Session.Transfers.Get(reply.ID).Stop()
		}
		return err
	}
	middle := lokaClient(openTrust(t))
	spendPairingTries(t, receiver, middle, base)
	if err := giveUp(middle); err == nil || err.Error() != service.ErrPairingLimit.Error() {
		t.Fatalf("a new device after the tries ran out got %v", err)
	}

	guest := rememberedClient(t, receiver, "guest laptop") // renamed "laptop" once accepted
	for range pairingTries + 3 {
		acceptFileOffer(t, receiver, guest, base).Stop()
	}
	if err := giveUp(middle); err == nil || err.Error() != service.ErrPairingLimit.Error() {
		t.Fatalf("accepting a remembered device restored a new device's try: %v", err)
	}

	spendPairingTries(t, receiver, guest, base)
	if err := giveUp(guest); err == nil || err.Error() != service.ErrPairingLimitKnown.Error() {
		t.Fatalf("a remembered device that kept trying got %v", err)
	}
	if err := giveUp(rememberedClient(t, receiver, "desktop")); err != nil {
		t.Fatalf("another remembered device got %v", err)
	}
}

func TestRememberedDeviceWarning(t *testing.T) {
	receiver, base := startServer(t)
	guest := rememberedClient(t, receiver, "laptop")
	spendPairingTries(t, receiver, guest, base)
	if _, err := tryOffer(t, guest, base, trust.Nonce()); err == nil || err.Error() != service.ErrPairingLimitKnown.Error() {
		t.Fatalf("unexpected offer result: %v", err)
	}
	if got, want := receiver.Session.Warning(), "laptop started pairing here several times and didn't finish. It may be trying to sit between two Lokas, so it waits for a minute"; got != want {
		t.Fatalf("warning %q, want %q", got, want)
	}
}

// TestUnansweredOffersExpire fills every place browsers may take, which
// anyone with the phone link can do, and checks the offers fail once
// nobody answers them, so others get through again.
func TestUnansweredOffersExpire(t *testing.T) {
	receiver := newTestServer(t, "receiver")
	receiver.Session.AnswerTimeout = 100 * time.Millisecond
	base := serve(t, receiver, nil)
	o := fillBrowserOffers(t, receiver, base)
	for _, tr := range receiver.Session.Transfers.All() {
		if v := waitForEnd(t, tr); v.Status != transfer.Failed || v.Error != "Nobody answered the offer within a minute" {
			t.Fatalf("offer ended %s, %q", v.Status, v.Error)
		}
	}
	if err := peer.Call(t.Context(), browser(receiver), http.MethodPost, secure(base)+"/peer/offer", "", o, nil); err != nil {
		t.Fatalf("an offer after the others expired got %v", err)
	}
}

// TestAcceptedFilesExpireWithoutUpload accepts files whose sender never
// starts sending, and checks they fail rather than wait forever.
func TestAcceptedFilesExpireWithoutUpload(t *testing.T) {
	receiver := newTestServer(t, "receiver")
	receiver.Session.AnswerTimeout = 100 * time.Millisecond
	tr := transfer.New(transfer.Incoming, "phone", []string{"f"}, 1, transfer.Waiting)
	if !receiver.Session.Accept(tr, t.TempDir()) {
		t.Fatal("the offer was not accepted")
	}
	if v := waitForEnd(t, tr); v.Status != transfer.Failed || v.Error != "The sender didn't start sending in time" {
		t.Fatalf("accepted files ended %s, %q", v.Status, v.Error)
	}
}

// TestSenderLearnsNobodyAnswered sends to a Loka where nobody answers, and
// checks the sender says so rather than that the offer was declined.
func TestSenderLearnsNobodyAnswered(t *testing.T) {
	t.Parallel()
	receiver := newTestServer(t, "receiver")
	receiver.Session.AnswerTimeout = 100 * time.Millisecond
	host, port := hostPort(t, serve(t, receiver, nil))
	out := sendFrom(t, openTrust(t), []string{oneFile(t)}, host, port)
	if v := waitForEnd(t, out); v.Status != transfer.Failed || v.Error != "Nobody answered the offer within a minute" {
		t.Fatalf("the sender ended %s, %q", v.Status, v.Error)
	}
	if v := waitForEnd(t, waitForIncoming(t, receiver)); v.Error != "Nobody answered the offer within a minute" {
		t.Fatalf("the receiver ended %s, %q", v.Status, v.Error)
	}
}

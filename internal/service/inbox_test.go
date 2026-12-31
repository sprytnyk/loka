package service

import (
	"errors"
	"io"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/sprytnyk/loka/internal/peer"
	"github.com/sprytnyk/loka/internal/transfer"
)

func TestOfferKeepsItsOwnBoundedListOfNames(t *testing.T) {
	s := NewSession("desk", nil)
	prefix := strings.Repeat("a", 254)
	items := make([]string, transfer.MaxOfferItems+1)
	items[0], items[1] = prefix+"ї", "photo"
	in, err := s.Offer(peer.Offer{Token: s.ReceiveToken, Items: items}, "phone", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Stop()
	if items[0] != prefix+"ї" {
		t.Fatal("truncation changed the caller's list")
	}
	items[1] = "changed"
	v := in.View()
	if !v.AtItemLimit || len(v.Items) != transfer.MaxOfferItems || v.Items[0] != prefix || v.Items[1] != "photo" {
		t.Fatalf("unexpected offer preview: %q", v.Items)
	}
}

func TestInterruptedTextNeverBecomesReadable(t *testing.T) {
	s := NewSession("desk", nil)
	in, err := s.Offer(peer.Offer{Token: s.ReceiveToken, Kind: transfer.Text, Size: 5}, "phone", nil)
	if err != nil {
		t.Fatal(err)
	}
	if !in.Move(transfer.Receiving, transfer.Accepted) {
		t.Fatalf("text offer was %s", in.Status())
	}
	body := io.MultiReader(strings.NewReader("hel"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if err := Receive(in, body, nil); !errors.Is(err, transfer.ErrInterrupted) {
		t.Fatalf("interrupted upload returned %v", err)
	}
	if in.Status() != transfer.Failed || in.Done.Load() != 3 || in.Unread() || in.Text() != "" {
		t.Fatalf("partial text after interruption: %+v", in.View())
	}
}

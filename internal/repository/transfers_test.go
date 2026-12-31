package repository

import (
	"testing"

	"github.com/sprytnyk/loka/internal/transfer"
)

func TestRegistryFindsLinksByToken(t *testing.T) {
	var r Transfers
	link := transfer.New(transfer.Outgoing, "Link", nil, 0, transfer.Shared)
	link.Token = "abc"
	send := transfer.New(transfer.Outgoing, "receiver", nil, 0, transfer.Waiting)
	r.Add(link)
	r.Add(send)
	if r.Link("abc") != link || r.Get(send.ID) != send || r.Link("") != nil {
		t.Fatal("lookup returned the wrong transfer")
	}
	if all := r.All(); len(all) != 2 || all[0] != link {
		t.Fatal("transfers are not kept in creation order")
	}
}

func TestRegistryDropsTheOldestEndedTransfers(t *testing.T) {
	var r Transfers
	running := transfer.New(transfer.Incoming, "sender", nil, 0, transfer.Waiting)
	r.Add(running)
	var ended []*transfer.Transfer
	for range MaxEnded + 5 {
		e := transfer.New(transfer.Outgoing, "Link", nil, 0, transfer.Stopped)
		e.Token = transfer.RandomToken(9)
		ended = append(ended, e)
		r.Add(e)
	}
	if got := len(r.All()); got != MaxEnded+1 {
		t.Fatalf("kept %d transfers, want %d", got, MaxEnded+1)
	}
	if r.Get(running.ID) != running {
		t.Fatal("dropped a transfer that hasn't ended")
	}
	if r.Get(ended[4].ID) != nil || r.Link(ended[4].Token) != nil || r.Get(ended[5].ID) != ended[5] {
		t.Fatal("didn't drop exactly the oldest ended transfers")
	}
}

func TestRegistryKeepsUnreadText(t *testing.T) {
	var r Transfers
	unread := transfer.New(transfer.Incoming, "phone", nil, 4, transfer.Receiving)
	unread.Kind = transfer.Text
	unread.ReceiveText("note")
	r.Add(unread)
	for range MaxEnded + 1 {
		ended := transfer.New(transfer.Outgoing, "receiver", nil, 1, transfer.Waiting)
		ended.Stop()
		r.Add(ended)
	}
	if r.Get(unread.ID) == nil {
		t.Fatal("unread text was dropped")
	}
	unread.Dismiss()
	r.Add(transfer.New(transfer.Outgoing, "receiver", nil, 1, transfer.Waiting))
	if r.Get(unread.ID) != nil {
		t.Fatal("read text was kept past the limit")
	}
}

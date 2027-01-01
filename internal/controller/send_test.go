package controller

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/server"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/treetest"
	"github.com/sprytnyk/loka/internal/trust"
)

func TestChoosePeer(t *testing.T) {
	peers := []network.Peer{{ID: "laptop"}, {ID: "mac"}}
	var out bytes.Buffer
	peer, err := choosePeer(t.Context(), peers, strings.NewReader("0\n3\n2\n"), &out)
	if err != nil || peer.ID != "mac" || strings.Count(out.String(), "Enter a number from 1 to 2.") != 2 {
		t.Fatalf("got peer %+v, error %v, output %q", peer, err, out.String())
	}
	for _, input := range []string{"q\n", ""} {
		if peer, err := choosePeer(t.Context(), peers, strings.NewReader(input), io.Discard); err == nil || peer.ID != "" {
			t.Errorf("input %q: got peer %+v, error %v", input, peer, err)
		}
	}
}

// TestSendAndReceiveCommands sends a directory from loka send to loka
// receive, answering the receiver's prompt the way a person would.
func TestSendAndReceiveCommands(t *testing.T) {
	t.Parallel()
	app := testCLI(t)
	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stopReceiving, receiveCode := app.runLoka(t, stdin, "r", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	var me bytes.Buffer
	if code := app.Run(t.Context(), []string{"me"}, nil, &me, &me); code != 0 {
		t.Fatal(me.String())
	}
	label, _, _ := strings.Cut(me.String(), "\n")
	if !strings.Contains(label, "  ID: ") || !strings.HasPrefix(received.String(), label+"\n") {
		t.Error("r and me should show the same device name and two-word ID")
	}

	source, destination := t.TempDir(), t.TempDir()
	treetest.Write(t, source, map[string]string{"dir/a.txt": "a", "dir/sub/b.txt": "b"})
	sent, _, sendCode := app.runLoka(t, nil, "send", filepath.Join(source, "dir"), "--to", "127.0.0.1", "--peer-port", port)

	code := received.wait(t, `wants to send: dir\nPairing code (\d{3} \d{3})\. Check that the sender shows the same\.\nDestination directory`)[1]
	// A line longer than any path is a wrong answer, not the last one.
	go io.WriteString(answer, strings.Repeat("x", 1<<20)+"\n")
	received.wait(t, `must be an existing directory\nDestination directory`)
	io.WriteString(answer, filepath.Join(destination, "missing")+"\n")
	received.wait(t, `must be an existing directory\nDestination directory \[\.\] \(Enter to use, n to decline\): The destination must be an existing directory\nDestination directory`)
	io.WriteString(answer, destination+"\n")
	if c := <-sendCode; c != 0 || !strings.Contains(sent.String(), "complete: 100%") {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}
	if !strings.Contains(sent.String(), "Pairing code "+code+".") {
		t.Fatalf("the sender didn't show the receiver's code %s, output %q", code, sent.String())
	}
	treetest.Same(t, treetest.Read(t, destination), treetest.Read(t, source))

	stopReceiving()
	if c := <-receiveCode; c != 0 {
		t.Fatalf("receive exited %d, output %q", c, received.String())
	}
}

func TestSendTextFromStdin(t *testing.T) {
	app := testCLI(t)
	t.Setenv("FORCE_COLOR", "")

	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stopReceiving, receiveCode := app.runLoka(t, stdin, "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	args := []string{"send", "--to", "127.0.0.1", "--peer-port", port, "--stdin"}
	const text = " first line\nПривіт\t👩‍💻 \x1b[2J"
	sent, _, sendCode := app.runLoka(t, strings.NewReader(text), args...)
	pairingCode := received.wait(t, `wants to send text\.\nPairing code (\d{3} \d{3})\. Check that the sender shows the same\.\nAccept text\?`)[1]
	sent.wait(t, `Pairing code `+regexp.QuoteMeta(pairingCode))
	if _, err := io.WriteString(answer, "yes\n"); err != nil {
		t.Fatal(err)
	}
	const shown = " first line\nПривіт\t👩‍💻 \\x1b[2J"
	received.wait(t, regexp.QuoteMeta("sent text:\n"+shown+"\n"))
	if c := <-sendCode; c != 0 || !strings.Contains(sent.String(), "complete: 100%") {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}

	// A second message from the remembered sender needs no new answer.
	sent, _, sendCode = app.runLoka(t, strings.NewReader("sent again"), args...)
	received.wait(t, regexp.QuoteMeta("sent text:\nsent again\n"))
	if c := <-sendCode; c != 0 {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}

	// By nickname, it goes straight to the remembered address without
	// searching the network, which wouldn't find a receiver on loopback.
	store, err := app.open()
	if err != nil {
		t.Fatal(err)
	}
	sent, _, sendCode = app.runLoka(t, strings.NewReader("by nickname"), "send", "--stdin", "--id", trust.Nickname(store.ID))
	received.wait(t, regexp.QuoteMeta("sent text:\nby nickname\n"))
	if c := <-sendCode; c != 0 || strings.Contains(sent.String(), "Searching") {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}

	// When nothing answers there any more, it searches instead.
	devices, err := store.Devices()
	if err != nil || len(devices) != 1 {
		t.Fatalf("remembered %+v, %v", devices, err)
	}
	moved := devices[0]
	moved.Port = closedPort(t)
	if err := store.Remember(moved); err != nil {
		t.Fatal(err)
	}
	sent, _, sendCode = app.runLoka(t, strings.NewReader("moved"), "send", "--stdin", "--id", trust.Nickname(store.ID))
	if c := <-sendCode; !strings.Contains(sent.String(), "Searching") {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}
	stopReceiving()
	if c := <-receiveCode; c != 0 {
		t.Fatalf("receive exited %d, output %q", c, received.String())
	}
	if got := received.String(); strings.Count(got, "sent text:") != 3 || strings.Contains(got, "\x1b[2J") {
		t.Fatalf("unexpected receiver output %q", got)
	}
}

// TestSendSearchesWhenSavedPortTakesNoOffers saves a receiver's address,
// then has loka share take that port while loka receive runs on another,
// both with the same certificate. The send must search for the device,
// send where loka receive is, and save that address.
func TestSendSearchesWhenSavedPortTakesNoOffers(t *testing.T) {
	app := testCLI(t)
	t.Setenv("FORCE_COLOR", "")
	store, err := app.open()
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(t.TempDir(), "shared.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	shared, stopSharing, shareCode := app.runLoka(t, nil, "share", file, "--address", "127.0.0.1", "--port", "0")
	sharePort, _ := strconv.Atoi(shared.wait(t, `http://127\.0\.0\.1:(\d+)/`)[1])
	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stopReceiving, receiveCode := app.runLoka(t, stdin, "receive", "--port", "0")
	receivePort, _ := strconv.Atoi(received.wait(t, `on port (\d+)`)[1])
	// Both sides remember each other, so text goes through without asking.
	saveAtSharePort := func() {
		if err := store.Remember(trust.Device{ID: store.ID, Name: "laptop", Fingerprint: store.Fingerprint(), Host: "127.0.0.1", Port: sharePort}); err != nil {
			t.Fatal(err)
		}
	}
	saveAtSharePort()
	searches := 0
	app.discover = func(context.Context, string) ([]network.Peer, error) {
		searches++
		return []network.Peer{{ID: store.ID, Name: "laptop", Host: "127.0.0.1", Port: receivePort}}, nil
	}

	sent, _, sendCode := app.runLoka(t, strings.NewReader("after share"), "send", "--stdin", "--id", trust.Nickname(store.ID))
	received.wait(t, regexp.QuoteMeta("sent text:\nafter share\n"))
	if c := <-sendCode; c != 0 || searches != 1 {
		t.Fatalf("send exited %d after %d searches, output %q", c, searches, sent.String())
	}
	devices, err := store.Devices()
	if err != nil || len(devices) != 1 || devices[0].Port != receivePort {
		t.Fatalf("remembered %+v, %v", devices, err)
	}

	// A device found elsewhere with another certificate is refused.
	saveAtSharePort()
	other, err := repository.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	posing := server.New("test", service.NewSession("laptop", other))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- posing.Serve(t.Context(), ln) }()
	app.discover = func(context.Context, string) ([]network.Peer, error) {
		return []network.Peer{{ID: store.ID, Name: "laptop", Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}}, nil
	}
	sent, _, sendCode = app.runLoka(t, strings.NewReader("to a poser"), "send", "--stdin", "--id", trust.Nickname(store.ID))
	if c := <-sendCode; c != 1 || !strings.Contains(sent.String(), "Another device answered") {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}
	if n := len(posing.Session.Transfers.All()); n != 0 {
		t.Fatalf("the posing device got %d offers", n)
	}
	devices, _ = store.Devices()
	if devices[0].Port != sharePort {
		t.Fatalf("a failed retry changed the saved address: %+v", devices)
	}

	// Forgetting the device while the sender searches stops the send
	// before a second offer, instead of pairing with it anew.
	app.discover = func(context.Context, string) ([]network.Peer, error) {
		if _, err := store.Forget(func(d trust.Device) bool { return d.ID == store.ID }); err != nil {
			t.Error(err)
		}
		return []network.Peer{{ID: store.ID, Name: "laptop", Host: "127.0.0.1", Port: receivePort}}, nil
	}
	sent, _, sendCode = app.runLoka(t, strings.NewReader("after forget"), "send", "--stdin", "--id", trust.Nickname(store.ID))
	if c := <-sendCode; c != 1 || !strings.Contains(sent.String(), "no longer remembered") || strings.Contains(sent.String(), "Pairing code") {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}
	if got := received.String(); strings.Count(got, "sent text:") != 1 || strings.Contains(got, "wants to send") {
		t.Fatalf("the receiver got a second offer: %q", got)
	}
	if devices, _ := store.Devices(); len(devices) != 0 {
		t.Fatalf("the forgotten device came back: %+v", devices)
	}

	stopSharing()
	stopReceiving()
	<-shareCode
	<-receiveCode
}

// closedPort is a loopback port nothing listens on.
func closedPort(t *testing.T) int {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	return ln.Addr().(*net.TCPAddr).Port
}

func TestSendRejectsInvalidStdin(t *testing.T) {
	app := testCLI(t)
	for _, c := range []struct{ name, input, want string }{
		{"empty", "", "standard input is empty"},
		{"invalid UTF-8", "\xff", "standard input must be UTF-8 text"},
		{"too big", strings.Repeat("x", transfer.MaxText+1), "the text is longer than 1 MB"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := app.Run(context.Background(), []string{"send", "--to", "127.0.0.1", "--stdin"}, strings.NewReader(c.input), &stdout, &stderr)
			if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), c.want) {
				t.Fatalf("send exited %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
			}
		})
	}
}

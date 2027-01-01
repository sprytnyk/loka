package controller

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/iotest"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/trust"
)

func TestSendToNumberedDevicePrintsItsShortcut(t *testing.T) {
	t.Parallel()
	receiver := testCLI(t)
	store, err := receiver.open()
	if err != nil {
		t.Fatal(err)
	}
	destination := t.TempDir()
	received, stop, exit := receiver.runLoka(t, strings.NewReader(destination+"\n"), "receive", "--port", "0")
	port, err := strconv.Atoi(received.wait(t, `on port (\d+)`)[1])
	if err != nil {
		t.Fatal(err)
	}

	sender := testCLI(t)
	sender.discover = func(context.Context, string) ([]network.Peer, error) {
		return []network.Peer{
			{ID: "other", Host: "127.0.0.1", Port: port},
			{ID: store.ID, Name: "desk", Host: "127.0.0.1", Port: port},
		}, nil
	}
	file := filepath.Join(t.TempDir(), "note")
	if err := os.WriteFile(file, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}

	var out bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if code := sender.Run(ctx, []string{"send", file}, strings.NewReader("2\n"), &out, &out); code != 0 {
		t.Fatalf("send exited %d: %s", code, out.String())
	}
	for _, want := range []string{
		"1. Unnamed device",
		"2. desk",
		"Use --id " + trust.Nickname(store.ID) + " to send to desk again.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("missing %q in %q", want, out.String())
		}
	}
	if data, err := os.ReadFile(filepath.Join(destination, "note")); err != nil || string(data) != "hello" {
		t.Fatalf("received %q, %v", data, err)
	}
	stop()
	if code := <-exit; code != 0 {
		t.Fatalf("receive exited %d: %s", code, received.String())
	}
}

func TestDiscoveryWithoutResults(t *testing.T) {
	app := testCLI(t)
	dir := t.TempDir()
	for _, tc := range []struct {
		args []string
		err  error
		code int
		want string
	}{
		{[]string{"devices"}, nil, 0, "No devices found."},
		{[]string{"send", dir}, nil, 1, "no devices found"},
		{[]string{"devices"}, errors.New("offline"), 1, "offline"},
		{[]string{"send", dir}, errors.New("offline"), 1, "offline"},
	} {
		app.discover = func(context.Context, string) ([]network.Peer, error) {
			return nil, tc.err
		}
		var out bytes.Buffer
		code := app.Run(t.Context(), tc.args, nil, &out, &out)
		if code != tc.code || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%v returned %d, %q", tc.args, code, out.String())
		}
	}
}

func TestSendLooksUpDeviceBeforeSearching(t *testing.T) {
	app := testCLI(t)
	store, err := app.open()
	if err != nil {
		t.Fatal(err)
	}
	first, second := sameNickname(t)
	for _, id := range []string{first, second} {
		if err := store.Remember(trust.Device{ID: id, Name: "desk", Fingerprint: id}); err != nil {
			t.Fatal(err)
		}
	}
	searches := 0
	app.discover = func(context.Context, string) ([]network.Peer, error) {
		searches++
		return nil, errors.New("offline")
	}
	for _, tc := range []struct {
		id   string
		want string
	}{
		{"missing", "no remembered device"},
		{trust.Nickname(first), "more than one remembered device"},
		{first, "offline"},
	} {
		var out bytes.Buffer
		code := app.Run(t.Context(), []string{"send", "--id", tc.id, "--stdin"}, strings.NewReader("note"), &out, &out)
		if code != 1 || !strings.Contains(out.String(), tc.want) {
			t.Fatalf("send to %q returned %d, %q", tc.id, code, out.String())
		}
	}
	if searches != 1 {
		t.Fatalf("searched %d times, want only the exact match", searches)
	}
}

func TestSendReportsInputErrors(t *testing.T) {
	inputErr := errors.New("input closed")
	if _, err := readTextInput(iotest.ErrReader(inputErr)); !errors.Is(err, inputErr) {
		t.Fatalf("reading text returned %v", err)
	}
	peers := []network.Peer{{ID: "desk"}}
	if _, err := choosePeer(t.Context(), peers, iotest.ErrReader(inputErr), io.Discard); !errors.Is(err, inputErr) {
		t.Fatalf("reading selection returned %v", err)
	}
	if _, err := choosePeer(t.Context(), peers, nil, io.Discard); err == nil {
		t.Fatal("selected a device without input")
	}
}

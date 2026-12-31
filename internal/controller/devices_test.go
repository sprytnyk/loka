package controller

import (
	"bytes"
	"context"
	"errors"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/server"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/trust"
)

func TestMe(t *testing.T) {
	app := testCLI(t)
	var out bytes.Buffer
	if code := app.Run(t.Context(), []string{"me"}, nil, &out, &out); code != 0 {
		t.Fatal(out.String())
	}
	store, err := app.open()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), displayPeerName(hostname())+"  ID: "+trust.Nickname(store.ID)+"\n") {
		t.Error("me did not show the saved device ID")
	}
}

func TestMeWithoutSettings(t *testing.T) {
	app := New("dev", func() (*trust.Store, error) { return nil, errors.New("settings unavailable") }, network.Discover)
	var stdout, stderr bytes.Buffer
	code := app.Run(t.Context(), []string{"me"}, nil, &stdout, &stderr)
	if code != 1 || !strings.Contains(stderr.String(), "settings unavailable") {
		t.Fatal("me did not report the settings error")
	}
	name, addresses, _ := strings.Cut(stdout.String(), "\n")
	if name != displayPeerName(hostname()) || addresses == "" {
		t.Error("me should still show the device name and address information")
	}
}

func TestPrintAddresses(t *testing.T) {
	for _, tc := range []struct {
		name      string
		addresses []string
		want      string
	}{
		{"two addresses", []string{"192.0.2.10", "192.0.2.11"}, "192.0.2.10\n192.0.2.11\n"},
		{"no addresses", nil, "No local addresses found.\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var out bytes.Buffer
			printAddresses(&out, tc.addresses)
			if out.String() != tc.want {
				t.Fatalf("got %q, want %q", out.String(), tc.want)
			}
		})
	}
}

func TestForgetCommand(t *testing.T) {
	app := testCLI(t)
	store, err := app.open()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"a", "b"} {
		if err := store.Remember(trust.Device{ID: id, Name: "old laptop", Fingerprint: id}); err != nil {
			t.Fatal(err)
		}
	}
	// Names can repeat, so an ID forgets just that one device.
	var out bytes.Buffer
	if code := app.Run(context.Background(), []string{"forget", "a"}, nil, &out, &out); code != 0 || out.String() != "Forgot old laptop.\n" {
		t.Fatalf("got %d %q", code, out.String())
	}
	// So does its nickname, as loka devices shows it.
	store.Remember(trust.Device{ID: "c", Name: "phone", Fingerprint: "c"})
	out.Reset()
	if code := app.Run(context.Background(), []string{"forget", trust.Nickname("c")}, nil, &out, &out); code != 0 || out.String() != "Forgot phone.\n" {
		t.Fatalf("forget by nickname: got %d %q", code, out.String())
	}
	devices, _ := store.Devices()
	ids := map[string]bool{}
	for _, d := range devices {
		ids[d.ID] = true
	}
	if ids["a"] || !ids["b"] || ids["c"] {
		t.Fatalf("left %+v", devices)
	}
	store.Remember(trust.Device{ID: "a", Name: "old laptop", Fingerprint: "a"})
	out.Reset()
	if code := app.Run(context.Background(), []string{"forget", "old laptop"}, nil, &out, &out); code != 0 || out.String() != "Forgot 2 devices named old laptop.\n" {
		t.Fatalf("got %d %q", code, out.String())
	}
	out.Reset()
	if code := app.Run(context.Background(), []string{"forget", "old laptop"}, nil, &out, &out); code != 1 || !strings.Contains(out.String(), `no remembered device has the name or ID "old laptop"`) {
		t.Fatalf("got %d %q", code, out.String())
	}
}

// TestForgetRefusesAmbiguousIDs checks that a two-word ID forgets nothing
// when two devices share it, or another device uses it as its name. Loka
// lists the devices by full ID instead. A full ID still forgets one.
func TestForgetRefusesAmbiguousIDs(t *testing.T) {
	app := testCLI(t)
	store, err := app.open()
	if err != nil {
		t.Fatal(err)
	}
	first, second := sameNickname(t)
	nickname := trust.Nickname(first)
	for _, d := range []trust.Device{
		{ID: first, Name: "laptop", Fingerprint: "1"},
		{ID: second, Name: "phone", Fingerprint: "2"},
	} {
		if err := store.Remember(d); err != nil {
			t.Fatal(err)
		}
	}
	remembered := func() []string {
		devices, _ := store.Devices()
		var ids []string
		for _, d := range devices {
			ids = append(ids, d.ID)
		}
		return ids
	}

	var out bytes.Buffer
	code := app.Run(context.Background(), []string{"forget", strings.ToUpper(nickname)}, nil, &out, &out)
	if code != 1 || !strings.Contains(out.String(), "forgot none") ||
		!strings.Contains(out.String(), "laptop  "+first) || !strings.Contains(out.String(), "phone  "+second) {
		t.Fatalf("shared nickname: got %d %q", code, out.String())
	}
	if got := remembered(); len(got) != 2 {
		t.Fatalf("shared nickname forgot some: left %v", got)
	}

	// A full ID picks one, even when another device took it as its name.
	store.Remember(trust.Device{ID: "c", Name: first, Fingerprint: "3"})
	out.Reset()
	if code := app.Run(context.Background(), []string{"forget", first}, nil, &out, &out); code != 0 || out.String() != "Forgot laptop.\n" {
		t.Fatalf("full ID: got %d %q", code, out.String())
	}
	if got := remembered(); !slices.Equal(got, []string{second, "c"}) {
		t.Fatalf("full ID: left %v", got)
	}

	// Now one device has the nickname, but another has it as its name.
	store.Remember(trust.Device{ID: "d", Name: nickname, Fingerprint: "4"})
	out.Reset()
	code = app.Run(context.Background(), []string{"forget", nickname}, nil, &out, &out)
	if code != 1 || !strings.Contains(out.String(), "phone  "+second) || !strings.Contains(out.String(), nickname+"  d") {
		t.Fatalf("nickname as a name: got %d %q", code, out.String())
	}
	if got := remembered(); len(got) != 3 {
		t.Fatalf("nickname as a name forgot some: left %v", got)
	}
}

// sameNickname finds two IDs with the same two-word nickname.
func sameNickname(t *testing.T) (string, string) {
	seen := map[string]string{}
	for i := range 100000 {
		id := "device-" + strconv.Itoa(i)
		if other, ok := seen[trust.Nickname(id)]; ok {
			return other, id
		}
		seen[trust.Nickname(id)] = id
	}
	t.Fatal("no two IDs share a nickname")
	return "", ""
}

// TestDevicesChecksRememberedCertificates runs a device and checks that
// loka devices labels it remembered only when its certificate matches.
func TestDevicesChecksRememberedCertificates(t *testing.T) {
	app := testCLI(t)
	store, err := app.open()
	if err != nil {
		t.Fatal(err)
	}
	other, err := repository.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := server.New("test", service.NewSession("desk", other))
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, ln) }()
	stop := sync.OnceFunc(func() { cancel(); <-served })
	t.Cleanup(stop)
	p := network.Peer{ID: other.ID, Name: "desk", Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}
	t.Cleanup(func() { store.Forget(func(d trust.Device) bool { return d.ID == other.ID }) })

	store.Remember(trust.Device{ID: other.ID, Name: "desk", Fingerprint: other.Fingerprint()})
	label := func(device network.Peer) string {
		return rememberedLabel(device.ID, service.VerifyPeers(t.Context(), store, []network.Peer{device})[0])
	}
	if got := label(p); got != "  (remembered, ID "+trust.Nickname(other.ID)+")" {
		t.Fatalf("matching certificate: %q", got)
	}
	posing := p
	posing.ID = "the ID of another remembered device"
	store.Remember(trust.Device{ID: posing.ID, Name: "laptop", Fingerprint: "its certificate"})
	if got := label(posing); !strings.Contains(got, "posing") {
		t.Fatalf("another device's ID: %q", got)
	}
	store.Forget(func(d trust.Device) bool { return d.ID == posing.ID })
	stop()
	if got := label(p); !strings.Contains(got, "could not check") {
		t.Fatalf("unreachable: %q", got)
	}
}

func TestControllersKeepTheirOwnDiscovery(t *testing.T) {
	for _, name := range []string{"desk", "laptop"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			app := New("test", func() (*trust.Store, error) {
				return nil, errors.New("settings unavailable")
			}, func(_ context.Context, id string) ([]network.Peer, error) {
				if id == "" {
					t.Error("missing discovery ID")
				}
				return []network.Peer{{Name: name, Host: "192.0.2.10", Port: 45873}}, nil
			})
			var output bytes.Buffer
			if code := app.Run(t.Context(), []string{"devices"}, nil, &output, &output); code != 0 || output.String() != name+"  192.0.2.10:45873\n" {
				t.Fatalf("exit %d, output %q", code, output.String())
			}
		})
	}
}

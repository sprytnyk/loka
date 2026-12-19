package main

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/server"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/treetest"
	"github.com/sprytnyk/loka/internal/trust"
)

// TestMain keeps the tests' identities out of the real settings directory.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "loka-test-")
	if err != nil {
		panic(err)
	}
	configDir = func() (string, error) { return dir, nil }
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// output is a buffer the command writes to while the test reads it.
type output struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (o *output) Write(p []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.Write(p)
}

func (o *output) String() string {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.buf.String()
}

// wait returns the first match of pattern in the output, waiting for it.
func (o *output) wait(t *testing.T, pattern string) []string {
	t.Helper()
	re := regexp.MustCompile(pattern)
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if match := re.FindStringSubmatch(o.String()); match != nil {
			return match
		}
	}
	t.Fatalf("timed out waiting for output matching %s, got %q", pattern, o.String())
	return nil
}

// get fetches url and returns the response, closed when the test ends.
func get(t *testing.T, url string) *http.Response {
	t.Helper()
	resp, err := http.Get(url)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	return resp
}

// runLoka runs the command line in the background and returns its output,
// a way to stop it, and its exit code once stopped.
func runLoka(t *testing.T, stdin io.Reader, args ...string) (*output, context.CancelFunc, <-chan int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out := &output{}
	code := make(chan int, 1)
	go func() { code <- run(ctx, args, stdin, out, out) }()
	t.Cleanup(cancel)
	return out, cancel, code
}

func TestParse(t *testing.T) {
	for _, c := range []struct {
		args    []string
		command string
		paths   []string
		to      string
		code    int
	}{
		{nil, "serve", nil, "", -1},
		{[]string{"me"}, "me", nil, "", -1},
		{[]string{"me", "extra"}, "", nil, "", 2},
		{[]string{"s", "a", "--to", "h"}, "send", []string{"a"}, "h", -1},
		{[]string{"s", "--stdin", "--to", "h"}, "send", nil, "h", -1},
		{[]string{"s"}, "", nil, "", 2},
		{[]string{"r"}, "receive", nil, "", -1},
		{[]string{"r", "extra"}, "", nil, "", 2},
		{[]string{"r", "--stdin"}, "", nil, "", 2},
		{[]string{"send", "a", "--to", "h", "b"}, "send", []string{"a", "b"}, "h", -1},
		{[]string{"--to=h", "send", "a"}, "send", []string{"a"}, "h", -1},
		{[]string{"send", "--stdin", "--to", "h"}, "send", nil, "h", -1},
		{[]string{"send", "--stdin"}, "", nil, "", 2},
		{[]string{"send", "--stdin", "--to", "h", "a"}, "", nil, "", 2},
		{[]string{"receive", "--stdin"}, "", nil, "", 2},
		{[]string{"send", "--to", "h", "--", "-dash", "--to"}, "send", []string{"-dash", "--to"}, "h", -1},
		{[]string{"share", "x", "--port", "0"}, "share", []string{"x"}, "", -1},
		{[]string{"--version"}, "", nil, "", -1},
		{[]string{"-h"}, "", nil, "", 0},
		{[]string{"file.txt"}, "", nil, "", 2},
		{[]string{"s", "a"}, "send", []string{"a"}, "", -1},
		{[]string{"s", "a", "--to="}, "", nil, "", 2},
		{[]string{"s", "a", "--id="}, "", nil, "", 2},
		{[]string{"s", "a", "--id", "ABC", "--device", "laptop"}, "", nil, "", 2},
		{[]string{"s", "a", "--device", "laptop", "--to", "h"}, "", nil, "", 2},
		{[]string{"s", "a", "--peer-port", "45000"}, "", nil, "", 2},
		{[]string{"devices", "--id", "ABC"}, "", nil, "", 2},
		{[]string{"me", "--to", "h"}, "", nil, "", 2},
		{[]string{"me", "--no-browser"}, "", nil, "", 2},
		{[]string{"forget", "x", "--port", "1"}, "", nil, "", 2},
		{[]string{"receive", "--address", "h"}, "", nil, "", 2},
		{[]string{"--to", "h"}, "", nil, "", 2},
		{[]string{"serve", "--no-browser", "--port", "0"}, "serve", nil, "", -1},
		{[]string{"share"}, "", nil, "", 2},
		{[]string{"devices", "x"}, "", nil, "", 2},
		{[]string{"forget", "my laptop"}, "forget", []string{"my laptop"}, "", -1},
		{[]string{"forget"}, "", nil, "", 2},
		{[]string{"forget", "a", "b"}, "", nil, "", 2},
		{[]string{"--bogus"}, "", nil, "", 2},
		{[]string{"--port", "65536"}, "", nil, "", 2},
		{[]string{"send", "a", "--to", "h", "--peer-port", "0"}, "", nil, "", 2},
	} {
		o, code := parse(c.args, io.Discard, io.Discard)
		if code != c.code || code == -1 && (o.command != c.command || !slices.Equal(o.paths, c.paths) || o.to != c.to) {
			t.Errorf("%q: got %q %q to=%q code %d", c.args, o.command, o.paths, o.to, code)
		}
	}
}

func TestSendTargetFlags(t *testing.T) {
	o, code := parse([]string{"s", "file", "--device", "my laptop"}, io.Discard, io.Discard)
	if code != -1 || o.device != "my laptop" {
		t.Fatalf("--device: got %+v, exit code %d", o, code)
	}
	o, code = parse([]string{"s", "--stdin", "--id", "red-fox"}, io.Discard, io.Discard)
	if code != -1 || o.deviceID != "red-fox" || !o.fromStdin {
		t.Fatalf("--id: got %+v, exit code %d", o, code)
	}
}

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

func TestRememberedTargetFollowsIdentity(t *testing.T) {
	laptop := trust.Device{ID: "K7M4Q2VNLAPTOP", Name: "my laptop"}
	mac := trust.Device{ID: "PRB52SM6MAC", Name: "mac"}
	devices := []trust.Device{laptop, mac}
	byName, err := rememberedTarget(devices, laptop.Name, "")
	if err != nil || byName != laptop {
		t.Fatalf("lookup by name got %+v, %v", byName, err)
	}
	byID, err := rememberedTarget(devices, "", strings.ToUpper(trust.Nickname(laptop.ID)))
	if err != nil || byID != laptop {
		t.Fatalf("lookup by nickname got %+v, %v", byID, err)
	}
	if byFullID, err := rememberedTarget(devices, "", laptop.ID); err != nil || byFullID != laptop {
		t.Fatalf("lookup by full ID got %+v, %v", byFullID, err)
	}
	// The Mac takes the first row and advertises the laptop's name and old address.
	other := network.Peer{ID: mac.ID, Name: laptop.Name, Host: "192.0.2.10", Port: 45873}
	if peer, err := onlineTarget([]network.Peer{other}, byID); err == nil || peer.ID != "" {
		t.Fatalf("offline laptop resolved to %+v, %v", peer, err)
	}
	// The laptop comes back with a new name, address and port.
	returned := network.Peer{ID: laptop.ID, Name: "renamed", Host: "192.0.2.11", Port: 45000}
	if peer, err := onlineTarget([]network.Peer{other, returned}, byID); err != nil || peer != returned {
		t.Fatalf("online laptop resolved to %+v, %v", peer, err)
	}
	devices = append(devices, trust.Device{ID: laptop.ID, Name: laptop.Name})
	if _, err := rememberedTarget(devices, "", trust.Nickname(laptop.ID)); err == nil {
		t.Error("nickname matched multiple remembered devices")
	}
	if _, err := rememberedTarget(devices, laptop.Name, ""); err == nil {
		t.Error("name matched multiple remembered devices")
	}
}

func TestTakenPortSuggestsAFreeOne(t *testing.T) {
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	t.Setenv("FORCE_COLOR", "")
	var out bytes.Buffer
	code := run(context.Background(), []string{"--no-browser", "--port", port}, nil, &out, &out)
	want := "loka: error: port " + port + " is already in use. Stop the other program, or run with --port 0 to pick a free port\n"
	if code != 1 || out.String() != want {
		t.Fatalf("got %d %q", code, out.String())
	}
}

// TestHelpAndErrorColours checks the rules Python's argparse uses: colour
// only on a terminal or with FORCE_COLOR, and never with NO_COLOR.
func TestHelpAndErrorColours(t *testing.T) {
	for _, c := range []struct {
		noColor, forceColor string
		want                bool
	}{
		{"", "", false}, // a buffer is not a terminal
		{"", "1", true},
		{"1", "1", false},
	} {
		t.Setenv("NO_COLOR", c.noColor)
		t.Setenv("FORCE_COLOR", c.forceColor)
		var help, usageErr bytes.Buffer
		run(context.Background(), []string{"serve", "-h"}, nil, &help, &help)
		run(context.Background(), []string{"bogus"}, nil, &usageErr, &usageErr)
		colored := strings.Contains(help.String(), "\x1b[1;34musage:\x1b[0m") &&
			strings.Contains(help.String(), "\x1b[1;36m--port\x1b[0m \x1b[1;33mPORT\x1b[0m") &&
			strings.Contains(usageErr.String(), "loka: \x1b[1;35merror:\x1b[0m \x1b[35munknown command \"bogus\"\x1b[0m")
		plain := !strings.Contains(help.String()+usageErr.String(), "\x1b[")
		if c.want && !colored || !c.want && !plain {
			t.Errorf("NO_COLOR=%q FORCE_COLOR=%q: help %q, error %q", c.noColor, c.forceColor, help.String(), usageErr.String())
		}
	}
}

func TestProgressLineColours(t *testing.T) {
	for _, tc := range []struct {
		name, noColor, forceColor string
		wantColour                bool
	}{
		{name: "redirected"},
		{name: "forced", forceColor: "1", wantColour: true},
		{name: "disabled", noColor: "1", forceColor: "1"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("NO_COLOR", tc.noColor)
			t.Setenv("FORCE_COLOR", tc.forceColor)
			var out bytes.Buffer
			line := progressLine{stdout: &out, color: colorFor(&out)}
			speed := 312.4
			line.show(transfer.View{Status: transfer.Sending, Progress: 89, SpeedMbps: &speed})
			line.show(transfer.View{Status: transfer.Complete, Progress: 100})
			line.end()

			sending, complete := "sending: 89% at 312.4 Mbps", "complete: 100%"
			padding := strings.Repeat(" ", len(sending)-len(complete))
			if tc.wantColour {
				sending = "\x1b[36m" + sending + "\x1b[0m"
				complete = "\x1b[32m" + complete + "\x1b[0m"
			}
			want := "\r" + sending + "\r" + sending + "\r" + complete + padding + "\r" + complete + "\n"
			if got := out.String(); got != want {
				t.Errorf("progress output = %q, want %q", got, want)
			}
		})
	}
}

// TestHelpGoesToStdout keeps help on standard output, where scripts and
// pagers expect it, and usage errors on standard error.
func TestHelpGoesToStdout(t *testing.T) {
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"--help"}, nil, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), "usage:") || stderr.Len() != 0 {
		t.Fatalf("got %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
	if !strings.Contains(stdout.String(), "me") || !strings.Contains(stdout.String(), "Show this device's name, two-word ID and local addresses.") {
		t.Fatalf("help is missing me command: %q", stdout.String())
	}
	stdout.Reset()
	if code := run(context.Background(), []string{"--bogus"}, nil, &stdout, &stderr); code != 2 || stdout.Len() != 0 || stderr.Len() == 0 {
		t.Fatalf("got %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestHelpListsCommandOptions(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	const sendUsage = "send [options] (PATH... | --stdin)"
	sendFlags := []string{"--device NAME", "--id ID", "--peer-port PORT", "--stdin", "--to ADDRESS"}
	for _, tc := range []struct {
		args  []string
		usage string
		flags []string
	}{
		{[]string{"-h"}, "[command] [options]", []string{"-v, --version"}},
		{[]string{"s", "-h"}, sendUsage, sendFlags},
		{[]string{"--to=example", "send", "file", "--help"}, sendUsage, sendFlags},
		{[]string{"r", "--help"}, "receive [options]", []string{"--port PORT"}},
		{[]string{"serve", "-h"}, "serve [options]", []string{"--no-browser", "--port PORT"}},
		{[]string{"share", "-h"}, "share [options] PATH...", []string{"--address ADDRESS", "--port PORT"}},
		{[]string{"devices", "-h"}, "devices [options]", nil},
		{[]string{"me", "-h"}, "me [options]", nil},
		{[]string{"forget", "-h"}, "forget [options] NAME|ID", nil},
	} {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(t.Context(), tc.args, nil, &stdout, &stderr)
			if code != 0 || stderr.Len() != 0 {
				t.Fatalf("exit code %d, stderr %q", code, stderr.String())
			}
			help := stdout.String()
			if !strings.HasPrefix(help, "usage: loka "+tc.usage+"\n") {
				t.Fatalf("wrong usage in %q", help)
			}
			_, options, found := strings.Cut(help, "\noptions:\n")
			if !found {
				t.Fatalf("options missing from %q", help)
			}
			var flags []string
			for line := range strings.Lines(options) {
				flag, _, _ := strings.Cut(strings.TrimSpace(line), "  ")
				flags = append(flags, flag)
			}
			if want := append([]string{"-h, --help"}, tc.flags...); !slices.Equal(flags, want) {
				t.Errorf("flags %q, want %q", flags, want)
			}
		})
	}
}

func TestHelpUsageErrorNamesCommand(t *testing.T) {
	t.Setenv("NO_COLOR", "1")
	for _, args := range [][]string{{"s"}, {"s", "--bogus"}} {
		var stdout, stderr bytes.Buffer
		code := run(t.Context(), args, nil, &stdout, &stderr)
		if code != 2 || stdout.Len() != 0 || !strings.HasPrefix(stderr.String(), "usage: loka send [options] (PATH... | --stdin)\n") {
			t.Errorf("%q: exit code %d, stdout %q, stderr %q", args, code, stdout.String(), stderr.String())
		}
	}
}

func TestMe(t *testing.T) {
	dir := t.TempDir()
	old := configDir
	configDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { configDir = old })
	var out bytes.Buffer
	if code := run(t.Context(), []string{"me"}, nil, &out, &out); code != 0 {
		t.Fatal(out.String())
	}
	store, err := openTrust()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out.String(), displayPeerName(hostname())+"  ID: "+trust.Nickname(store.ID)+"\n") {
		t.Error("me did not show the saved device ID")
	}
}

func TestMeWithoutSettings(t *testing.T) {
	old := configDir
	configDir = func() (string, error) { return "", errors.New("settings unavailable") }
	t.Cleanup(func() { configDir = old })
	var stdout, stderr bytes.Buffer
	code := run(t.Context(), []string{"me"}, nil, &stdout, &stderr)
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

func TestVersionFlag(t *testing.T) {
	for _, flag := range []string{"-v", "--version"} {
		var out bytes.Buffer
		if code := run(t.Context(), []string{flag}, nil, &out, &out); code != 0 || out.String() != "loka dev\n" {
			t.Errorf("%s: got %d %q", flag, code, out.String())
		}
	}
}

func TestShareCommandServesUntilStopped(t *testing.T) {
	file := filepath.Join(t.TempDir(), "shared.txt")
	os.WriteFile(file, []byte("hello"), 0o644)
	out, stop, code := runLoka(t, nil, "share", "--address", "127.0.0.1", "--port", "0", file)
	// The browser link keeps its token after #, which browsers never send.
	m := out.wait(t, `(http://127\.0\.0\.1:\d+)/#d=(\S+)`)
	base, token := m[1], m[2]
	out.wait(t, `\nhttps://127\.0\.0\.1:\d+/#d=`+regexp.QuoteMeta(token)+`\n`)
	curl := out.wait(t, `curl -kOJ --pinnedpubkey (\S+) (https://127\.0\.0\.1:\d+/download/(\S+))`)
	pin, download := curl[1], curl[2]
	if curl[3] != token {
		t.Fatalf("the curl line has another token: %q", curl[0])
	}
	// Another device gets nothing from the link over plain HTTP.
	req, _ := http.NewRequest(http.MethodGet, base+"/download/"+token, nil)
	req.Host = "192.0.2.10"
	if resp, err := http.DefaultClient.Do(req); err != nil || resp.StatusCode != http.StatusNotFound {
		t.Fatalf("plain HTTP download answered %v %v", resp, err)
	}
	resp, err := browser(t).Get(download)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if body, _ := io.ReadAll(resp.Body); string(body) != "hello" {
		t.Fatalf("got %q", body)
	}
	// The pin is the key of the certificate curl gets.
	der, _ := x509.MarshalPKIXPublicKey(resp.TLS.PeerCertificates[0].PublicKey)
	if sum := sha256.Sum256(der); pin != "sha256//"+base64.StdEncoding.EncodeToString(sum[:]) {
		t.Fatalf("curl pins %s, not the key Loka shows", pin)
	}
	stop()
	if c := <-code; c != 0 {
		t.Fatalf("exit code %d, output %q", c, out.String())
	}
}

func TestServeCommandServesThePage(t *testing.T) {
	out, stop, code := runLoka(t, nil, "--port", "0", "--no-browser")
	url := out.wait(t, `running at (http://127\.0\.0\.1:\d+/)`)[1]
	resp := get(t, url)
	if body, _ := io.ReadAll(resp.Body); resp.StatusCode != http.StatusOK || !strings.Contains(string(body), "<title>") {
		t.Fatalf("page answered %d", resp.StatusCode)
	}
	stop()
	if c := <-code; c != 0 {
		t.Fatalf("exit code %d, output %q", c, out.String())
	}
}

// TestSendAndReceiveCommands sends a directory from loka send to loka
// receive, answering the receiver's prompt the way a person would.
func TestSendAndReceiveCommands(t *testing.T) {
	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stopReceiving, receiveCode := runLoka(t, stdin, "r", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	var me bytes.Buffer
	if code := run(t.Context(), []string{"me"}, nil, &me, &me); code != 0 {
		t.Fatal(me.String())
	}
	label, _, _ := strings.Cut(me.String(), "\n")
	if !strings.Contains(label, "  ID: ") || !strings.HasPrefix(received.String(), label+"\n") {
		t.Error("r and me should show the same device name and two-word ID")
	}

	source, destination := t.TempDir(), t.TempDir()
	treetest.Write(t, source, map[string]string{"dir/a.txt": "a", "dir/sub/b.txt": "b"})
	sent, _, sendCode := runLoka(t, nil, "send", filepath.Join(source, "dir"), "--to", "127.0.0.1", "--peer-port", port)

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

func TestPipedAnswerIsKept(t *testing.T) {
	stdin, writer, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer stdin.Close()
	defer writer.Close()
	destination := t.TempDir()
	answers := make(chan string, 1)
	answers <- destination
	close(answers)
	skipStaleAnswer(stdin, answers)
	if got := <-answers; got != destination {
		t.Fatalf("piped destination %q, want %q", got, destination)
	}
}

func TestReceiveWarnsAtNameLimit(t *testing.T) {
	s, _, out, quit := startReceiveLoop(t)
	names := make([]string, transfer.MaxOfferItems)
	for i := range names {
		names[i] = strconv.Itoa(i) + ".jpg"
	}
	s.Transfers.Add(transfer.New(transfer.Incoming, "phone", names, 100, transfer.Waiting))
	out.wait(t, "Destination directory")
	if err := quit(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "Only the first 100 names are shown. There may be more items.\nDestination directory") {
		t.Error("missing warning before accepting an offer at the name limit")
	}
}

func TestReceiveOffersLastDestination(t *testing.T) {
	s := server.New("receiver", "test")
	dir := t.TempDir()
	first := transfer.New(transfer.Incoming, "sender", []string{"first"}, 1, transfer.Waiting)
	if !s.Accept(first, dir) {
		t.Fatal("first offer was not accepted")
	}
	second := transfer.New(transfer.Incoming, "sender", []string{"second"}, 1, transfer.Waiting)
	answers := make(chan string, 1)
	answers <- ""
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var out bytes.Buffer
	if accepted, ok := answerOffer(ctx, s, second, answers, &out, nil); !accepted || !ok || second.Destination() != dir {
		t.Fatalf("destination = %q, want %q; output %q", second.Destination(), dir, out.String())
	}
	if !strings.Contains(out.String(), dir) {
		t.Fatalf("prompt does not show previous directory: %q", out.String())
	}
}

// startReceiveLoop runs the receive loop on a server of its own. It returns
// the server, where answers go, the output, and a way to quit the loop and
// get what it returned.
func startReceiveLoop(t *testing.T) (*server.Server, io.Writer, *output, func() error) {
	t.Helper()
	s := server.New("receiver", "test")
	stdin, answer := io.Pipe()
	t.Cleanup(func() { answer.Close() })
	out := &output{}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	served := make(chan error, 1)
	returned := make(chan error, 1)
	go func() { returned <- receiveLoop(ctx, s, stdin, out, served) }()
	quit := func() error {
		cancel()
		served <- nil
		return <-returned
	}
	return s, answer, out, quit
}

// TestReceiveAsksWhileReceiving accepts a second offer while the first
// transfer still runs. Progress pauses while the prompt is open, and two
// running transfers print a line as each starts and ends.
func TestReceiveAsksWhileReceiving(t *testing.T) {
	s, answer, out, quit := startReceiveLoop(t)
	dir := t.TempDir()

	first := transfer.New(transfer.Incoming, "laptop", []string{"first"}, 100, transfer.Waiting)
	s.Transfers.Add(first)
	out.wait(t, `laptop wants to send: first\nDestination directory`)
	io.WriteString(answer, dir+"\n")
	out.wait(t, `accepted: 0%`)
	first.Move(transfer.Receiving, transfer.Accepted)
	out.wait(t, `receiving: 0%`)

	second := transfer.New(transfer.Incoming, "phone", []string{"second"}, 100, transfer.Waiting)
	s.Transfers.Add(second)
	prompt := out.wait(t, `(?s)receiving: 0%.*phone wants to send: second\nDestination directory [^\n]*: $`)[0]
	first.Done.Store(50)
	time.Sleep(time.Second) // five ticks that would show 50% if progress didn't pause
	if got := out.String(); !strings.HasSuffix(got, prompt) || first.Status() != transfer.Receiving {
		t.Fatalf("progress cut into the prompt, or first stopped (%s): %q", first.Status(), got)
	}
	io.WriteString(answer, "\n")
	out.wait(t, `decline\): Receiving: second\n$`)
	if !second.Move(transfer.Receiving, transfer.Accepted) {
		t.Fatalf("second is %s, want accepted", second.Status())
	}
	time.Sleep(500 * time.Millisecond)
	if got := out.String(); strings.Contains(got, "50%") {
		t.Fatalf("two running transfers showed live progress: %q", got)
	}

	first.Finish(nil)
	out.wait(t, `Receiving: second\nSaved: first at [\d.]+ Mbps in \d+s\n`)
	second.Done.Store(30)
	out.wait(t, `Saved: first[^\n]*\n\rreceiving: 30%`) // second runs alone again, so it shows live progress
	second.Finish(errors.New("The sender cancelled"))
	out.wait(t, `\rfailed: 30% in 0s\nNot received: second\. The sender cancelled\.\n$`)

	if err := quit(); err != nil {
		t.Fatal(err)
	}
}

// TestReceiveShowsNewsAbovePrompt finishes a transfer and receives phone
// text while an offer waits for an answer. Both show at once, above the
// offer, which shows again.
func TestReceiveShowsNewsAbovePrompt(t *testing.T) {
	s, answer, out, quit := startReceiveLoop(t)

	first := transfer.New(transfer.Incoming, "laptop", []string{"first"}, 100, transfer.Waiting)
	s.Transfers.Add(first)
	out.wait(t, `Destination directory`)
	io.WriteString(answer, t.TempDir()+"\n")
	out.wait(t, `accepted: 0%`)
	first.Move(transfer.Receiving, transfer.Accepted)
	first.Done.Store(100)
	second := transfer.New(transfer.Incoming, "phone", []string{"second"}, 100, transfer.Waiting)
	s.Transfers.Add(second)
	prompt := `Destination directory [^\n]*: `
	out.wait(t, `phone wants to send: second\n`+prompt+`$`)

	first.Finish(nil)
	text := transfer.New(transfer.Incoming, "phone", nil, 5, transfer.Receiving)
	text.Kind = transfer.Text
	s.Transfers.Add(text)
	text.ReceiveText("hello")
	out.wait(t, prompt+`\nSaved: first at [\d.]+ Mbps in 0s\n(\nphone sent text:\nhello\n)?\nphone wants to send: second\n`+prompt+`$`)
	out.wait(t, `phone sent text:\nhello\n\nphone wants to send: second\n`+prompt+`$`)

	io.WriteString(answer, "n\n")
	out.wait(t, prompt+`Declined\.\n$`)
	if err := quit(); err != nil {
		t.Fatal(err)
	}
}

// TestReceiveStopsTransfersOnQuit stops an accepted transfer when Loka
// quits, as Ctrl+C does.
func TestReceiveStopsTransfersOnQuit(t *testing.T) {
	s, answer, out, quit := startReceiveLoop(t)

	tr := transfer.New(transfer.Incoming, "laptop", []string{"file"}, 100, transfer.Waiting)
	s.Transfers.Add(tr)
	out.wait(t, `Destination directory`)
	io.WriteString(answer, t.TempDir()+"\n")
	out.wait(t, `accepted: 0%`)
	if err := quit(); err != nil {
		t.Fatal(err)
	}
	for deadline := time.Now().Add(5 * time.Second); tr.Status() != transfer.Cancelled; time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("status %s after quitting, want cancelled", tr.Status())
		}
	}
}

func TestReceiveDefaultsToCurrentDirectory(t *testing.T) {
	s := server.New("receiver", "test")
	current, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	tr := transfer.New(transfer.Incoming, "sender", []string{"file"}, 1, transfer.Waiting)
	answers := make(chan string, 1)
	answers <- ""
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	var out bytes.Buffer
	if accepted, ok := answerOffer(ctx, s, tr, answers, &out, nil); !accepted || !ok || tr.Destination() != current {
		t.Fatalf("destination = %q, want %q; output %q", tr.Destination(), current, out.String())
	}
}

func TestReceiveDeclinesRememberedDestination(t *testing.T) {
	for _, tc := range []struct{ remembered, closed bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		s := server.New("receiver", "test")
		if tc.remembered {
			first := transfer.New(transfer.Incoming, "sender", nil, 1, transfer.Waiting)
			s.Accept(first, t.TempDir())
		}
		next := transfer.New(transfer.Incoming, "sender", nil, 1, transfer.Waiting)
		answers := make(chan string, 1)
		if tc.closed {
			close(answers)
		} else {
			answers <- "n"
		}
		answerOffer(context.Background(), s, next, answers, io.Discard, nil)
		if next.Status() != transfer.Cancelled {
			t.Fatalf("remembered=%v closed=%v: status %s", tc.remembered, tc.closed, next.Status())
		}
	}
}

func TestSendTextFromStdin(t *testing.T) {
	t.Setenv("FORCE_COLOR", "")
	previousConfigDir := configDir
	dir := t.TempDir()
	configDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { configDir = previousConfigDir })

	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stopReceiving, receiveCode := runLoka(t, stdin, "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	args := []string{"send", "--to", "127.0.0.1", "--peer-port", port, "--stdin"}
	const text = " first line\nПривіт\t👩‍💻 \x1b[2J"
	sent, _, sendCode := runLoka(t, strings.NewReader(text), args...)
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
	sent, _, sendCode = runLoka(t, strings.NewReader("sent again"), args...)
	received.wait(t, regexp.QuoteMeta("sent text:\nsent again\n"))
	if c := <-sendCode; c != 0 {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}

	// By nickname, it goes straight to the remembered address without
	// searching the network, which wouldn't find a receiver on loopback.
	store, err := openTrust()
	if err != nil {
		t.Fatal(err)
	}
	sent, _, sendCode = runLoka(t, strings.NewReader("by nickname"), "send", "--stdin", "--id", trust.Nickname(store.ID))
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
	sent, _, sendCode = runLoka(t, strings.NewReader("moved"), "send", "--stdin", "--id", trust.Nickname(store.ID))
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
	t.Setenv("FORCE_COLOR", "")
	previousConfigDir, previousDiscover := configDir, discoverPeers
	dir := t.TempDir()
	configDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { configDir, discoverPeers = previousConfigDir, previousDiscover })
	store, err := openTrust()
	if err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(t.TempDir(), "shared.txt")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	shared, stopSharing, shareCode := runLoka(t, nil, "share", file, "--address", "127.0.0.1", "--port", "0")
	sharePort, _ := strconv.Atoi(shared.wait(t, `http://127\.0\.0\.1:(\d+)/`)[1])
	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stopReceiving, receiveCode := runLoka(t, stdin, "receive", "--port", "0")
	receivePort, _ := strconv.Atoi(received.wait(t, `on port (\d+)`)[1])
	// Both sides remember each other, so text goes through without asking.
	saveAtSharePort := func() {
		if err := store.Remember(trust.Device{ID: store.ID, Name: "laptop", Fingerprint: store.Fingerprint(), Host: "127.0.0.1", Port: sharePort}); err != nil {
			t.Fatal(err)
		}
	}
	saveAtSharePort()
	searches := 0
	discoverPeers = func(context.Context, string) ([]network.Peer, error) {
		searches++
		return []network.Peer{{ID: store.ID, Name: "laptop", Host: "127.0.0.1", Port: receivePort}}, nil
	}

	sent, _, sendCode := runLoka(t, strings.NewReader("after share"), "send", "--stdin", "--id", trust.Nickname(store.ID))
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
	other, err := trust.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	posing := server.New("laptop", "test")
	posing.Trust = other
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- posing.Serve(t.Context(), ln) }()
	discoverPeers = func(context.Context, string) ([]network.Peer, error) {
		return []network.Peer{{ID: store.ID, Name: "laptop", Host: "127.0.0.1", Port: ln.Addr().(*net.TCPAddr).Port}}, nil
	}
	sent, _, sendCode = runLoka(t, strings.NewReader("to a poser"), "send", "--stdin", "--id", trust.Nickname(store.ID))
	if c := <-sendCode; c != 1 || !strings.Contains(sent.String(), "Another device answered") {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}
	if n := len(posing.Transfers.All()); n != 0 {
		t.Fatalf("the posing device got %d offers", n)
	}
	devices, _ = store.Devices()
	if devices[0].Port != sharePort {
		t.Fatalf("a failed retry changed the saved address: %+v", devices)
	}

	// Forgetting the device while the sender searches stops the send
	// before a second offer, instead of pairing with it anew.
	discoverPeers = func(context.Context, string) ([]network.Peer, error) {
		if _, err := store.Forget(func(d trust.Device) bool { return d.ID == store.ID }); err != nil {
			t.Error(err)
		}
		return []network.Peer{{ID: store.ID, Name: "laptop", Host: "127.0.0.1", Port: receivePort}}, nil
	}
	sent, _, sendCode = runLoka(t, strings.NewReader("after forget"), "send", "--stdin", "--id", trust.Nickname(store.ID))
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
	for _, c := range []struct{ name, input, want string }{
		{"empty", "", "standard input is empty"},
		{"invalid UTF-8", "\xff", "standard input must be UTF-8 text"},
		{"too big", strings.Repeat("x", transfer.MaxText+1), "the text is longer than 1 MB"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), []string{"send", "--to", "127.0.0.1", "--stdin"}, strings.NewReader(c.input), &stdout, &stderr)
			if code != 1 || stdout.Len() != 0 || !strings.Contains(stderr.String(), c.want) {
				t.Fatalf("send exited %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
			}
		})
	}
}

// browser is an HTTP client that trusts Loka's certificate authority, as a
// phone that installed it does.
func browser(t *testing.T) *http.Client {
	t.Helper()
	store, err := openTrust()
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(store.CA())
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
}

func TestPhoneTextAppearsInTerminal(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("FORCE_COLOR", "1")
	received, stop, code := runLoka(t, strings.NewReader(""), "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	base := "https://127.0.0.1:" + port
	client := browser(t)
	const text = "text from a phone"
	body := `{"kind":"text","size":` + strconv.Itoa(len(text)) + `,"token":"` + receiveToken(t, port) + `"}`
	resp, err := client.Post(base+"/peer/offer", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	var offer struct{ ID, Secret string }
	err = json.NewDecoder(resp.Body).Decode(&offer)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || offer.ID == "" || offer.Secret == "" {
		t.Fatalf("could not offer phone text: HTTP %d, %v", resp.StatusCode, err)
	}
	req, err := http.NewRequest(http.MethodPost, base+"/peer/upload/"+offer.ID, strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Transfer-Secret", offer.Secret)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("could not upload phone text: HTTP %d", resp.StatusCode)
	}
	received.wait(t, regexp.QuoteMeta("\n\x1b[1mA browser at 127.0.0.1 sent text:\x1b[0m\n"+text+"\n"))
	stop()
	if c := <-code; c != 0 {
		t.Fatalf("receive exited %d, output %q", c, received.String())
	}
}

// TestReceiveStopsAfterAccepting stops loka receive after it accepted an
// offer whose sender never starts uploading.
func TestReceiveStopsAfterAccepting(t *testing.T) {
	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stopReceiving, receiveCode := runLoka(t, stdin, "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	token := receiveToken(t, port)
	offer := strings.NewReader(`{"name":"stalled","items":["x"],"size":1,"token":"` + token + `"}`)
	resp, err := browser(t).Post("https://127.0.0.1:"+port+"/peer/offer", "application/json", offer)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	received.wait(t, `wants to send: x\nDestination directory`)
	io.WriteString(answer, t.TempDir()+"\n")
	received.wait(t, `accepted: 0%`)

	stopReceiving()
	select {
	case c := <-receiveCode:
		if c != 0 {
			t.Fatalf("receive exited %d, output %q", c, received.String())
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("receive kept running after it was stopped, output %q", received.String())
	}
}

func TestReceiveStreamsPhoneUpload(t *testing.T) {
	destination := t.TempDir()
	received, stop, code := runLoka(t, strings.NewReader(destination+"\n"), "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	base := "https://127.0.0.1:" + port
	client := browser(t)
	t.Cleanup(client.CloseIdleConnections)
	// An older browser tab can still send its old offer and use streaming.
	offer := `{"items":["file.bin"],"size":2048,"resume":true,"token":"` + receiveToken(t, port) + `"}`
	resp, err := client.Post(base+"/peer/offer", "application/json", strings.NewReader(offer))
	if err != nil {
		t.Fatal(err)
	}
	var offered struct {
		ID, Secret string
		ChunkBytes *int `json:"chunk_bytes"`
	}
	err = json.NewDecoder(resp.Body).Decode(&offered)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || err != nil || offered.ID == "" || offered.Secret == "" || offered.ChunkBytes != nil {
		t.Fatalf("expected a streaming offer reply: HTTP %d, %v", resp.StatusCode, err)
	}
	received.wait(t, `accepted: 0%`)

	payload := bytes.Repeat([]byte("x"), 2048)
	var archive bytes.Buffer
	w := tar.NewWriter(&archive)
	if err := w.WriteHeader(&tar.Header{Name: "file.bin", Size: int64(len(payload)), Mode: 0o600}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/peer/upload/"+offered.ID, &archive)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Transfer-Secret", offered.Secret)
	resp, err = client.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("upload: HTTP %d", resp.StatusCode)
	}
	received.wait(t, `complete: 100%`)
	got, err := os.ReadFile(filepath.Join(destination, "file.bin"))
	if err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("saved file: %d bytes, %v", len(got), err)
	}
	stop()
	if c := <-code; c != 0 {
		t.Fatalf("receive exited %d", c)
	}
}

// TestReceiveTakesOfferDuringUpload keeps a phone upload half done while
// loka send offers a directory. The receiver asks about it and saves it
// before the upload ends, then saves the upload too.
func TestReceiveTakesOfferDuringUpload(t *testing.T) {
	stdin, answer := io.Pipe()
	defer answer.Close()
	received, stop, code := runLoka(t, stdin, "receive", "--port", "0")
	port := received.wait(t, `on port (\d+)`)[1]
	base := "https://127.0.0.1:" + port
	client := browser(t)
	t.Cleanup(client.CloseIdleConnections)
	phoneDestination, sendDestination := t.TempDir(), t.TempDir()

	payload := bytes.Repeat([]byte("x"), 1<<20)
	offer := `{"items":["file.bin"],"size":` + strconv.Itoa(len(payload)) + `,"resume":true,"token":"` + receiveToken(t, port) + `"}`
	resp, err := client.Post(base+"/peer/offer", "application/json", strings.NewReader(offer))
	if err != nil {
		t.Fatal(err)
	}
	var offered struct{ ID, Secret string }
	err = json.NewDecoder(resp.Body).Decode(&offered)
	resp.Body.Close()
	if err != nil {
		t.Fatal(err)
	}
	received.wait(t, `wants to send: file.bin\nDestination directory`)
	io.WriteString(answer, phoneDestination+"\n")
	received.wait(t, `accepted: 0%`)

	body, upload := io.Pipe()
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, base+"/peer/upload/"+offered.ID, body)
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("X-Transfer-Secret", offered.Secret)
	uploaded := make(chan int, 1)
	go func() {
		resp, err := client.Do(req)
		if err != nil {
			uploaded <- 0
			return
		}
		resp.Body.Close()
		uploaded <- resp.StatusCode
	}()
	archive := tar.NewWriter(upload)
	if err := archive.WriteHeader(&tar.Header{Name: "file.bin", Size: int64(len(payload)), Mode: 0o600}); err != nil {
		t.Fatal(err)
	}
	half := len(payload) / 2
	if _, err := archive.Write(payload[:half]); err != nil {
		t.Fatal(err)
	}
	received.wait(t, `receiving: [1-9]\d?%`)

	source := t.TempDir()
	treetest.Write(t, source, map[string]string{"dir/a.txt": "a"})
	sent, _, sendCode := runLoka(t, nil, "send", filepath.Join(source, "dir"), "--to", "127.0.0.1", "--peer-port", port)
	received.wait(t, `wants to send: dir\nPairing code \d{3} \d{3}\. Check that the sender shows the same\.\nDestination directory`)
	io.WriteString(answer, sendDestination+"\n")
	if c := <-sendCode; c != 0 {
		t.Fatalf("send exited %d, output %q", c, sent.String())
	}
	received.wait(t, `Receiving: dir\n(?:.*\n)*Saved: dir at [\d.]+ Mbps in \d+s\n`)
	treetest.Same(t, treetest.Read(t, sendDestination), treetest.Read(t, source))

	if _, err := archive.Write(payload[half:]); err != nil {
		t.Fatal(err)
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	upload.Close()
	if status := <-uploaded; status != http.StatusOK {
		t.Fatalf("upload: HTTP %d, output %q", status, received.String())
	}
	received.wait(t, `\rcomplete: 100% at [\d.]+ Mbps in \d+s\nSaved: file\.bin\n`) // file.bin ran alone, so its progress line showed the speed
	if got, err := os.ReadFile(filepath.Join(phoneDestination, "file.bin")); err != nil || !bytes.Equal(got, payload) {
		t.Fatalf("saved file: %d bytes, %v", len(got), err)
	}
	stop()
	if c := <-code; c != 0 {
		t.Fatalf("receive exited %d", c)
	}
}

// receiveToken reads the phone link token from the local page even on a
// machine with no network address to print a phone link for.
func receiveToken(t *testing.T, port string) string {
	t.Helper()
	page := get(t, "http://127.0.0.1:"+port+"/")
	body, err := io.ReadAll(page.Body)
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`const receiveToken = '([^']+)'`).FindSubmatch(body)
	if m == nil {
		t.Fatal("this device's page has no receive token")
	}
	return string(m[1])
}

func TestForgetCommand(t *testing.T) {
	store, err := openTrust()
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
	if code := run(context.Background(), []string{"forget", "a"}, nil, &out, &out); code != 0 || out.String() != "Forgot old laptop.\n" {
		t.Fatalf("got %d %q", code, out.String())
	}
	// So does its nickname, as loka devices shows it.
	store.Remember(trust.Device{ID: "c", Name: "phone", Fingerprint: "c"})
	out.Reset()
	if code := run(context.Background(), []string{"forget", trust.Nickname("c")}, nil, &out, &out); code != 0 || out.String() != "Forgot phone.\n" {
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
	if code := run(context.Background(), []string{"forget", "old laptop"}, nil, &out, &out); code != 0 || out.String() != "Forgot 2 devices named old laptop.\n" {
		t.Fatalf("got %d %q", code, out.String())
	}
	out.Reset()
	if code := run(context.Background(), []string{"forget", "old laptop"}, nil, &out, &out); code != 1 || !strings.Contains(out.String(), `no remembered device has the name or ID "old laptop"`) {
		t.Fatalf("got %d %q", code, out.String())
	}
}

// TestForgetRefusesAmbiguousIDs checks that a two-word ID forgets nothing
// when two devices share it, or another device uses it as its name. Loka
// lists the devices by full ID instead. A full ID still forgets one.
func TestForgetRefusesAmbiguousIDs(t *testing.T) {
	previousConfigDir := configDir
	dir := t.TempDir()
	configDir = func() (string, error) { return dir, nil }
	t.Cleanup(func() { configDir = previousConfigDir })
	store, err := openTrust()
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
	code := run(context.Background(), []string{"forget", strings.ToUpper(nickname)}, nil, &out, &out)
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
	if code := run(context.Background(), []string{"forget", first}, nil, &out, &out); code != 0 || out.String() != "Forgot laptop.\n" {
		t.Fatalf("full ID: got %d %q", code, out.String())
	}
	if got := remembered(); !slices.Equal(got, []string{second, "c"}) {
		t.Fatalf("full ID: left %v", got)
	}

	// Now one device has the nickname, but another has it as its name.
	store.Remember(trust.Device{ID: "d", Name: nickname, Fingerprint: "4"})
	out.Reset()
	code = run(context.Background(), []string{"forget", nickname}, nil, &out, &out)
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
	store, err := openTrust()
	if err != nil {
		t.Fatal(err)
	}
	other, err := trust.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := server.New("desk", "test")
	s.Trust = other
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
	if got := rememberedLabel(ctx, store, p); got != "  (remembered, ID "+trust.Nickname(other.ID)+")" {
		t.Fatalf("matching certificate: %q", got)
	}
	posing := p
	posing.ID = "the ID of another remembered device"
	store.Remember(trust.Device{ID: posing.ID, Name: "laptop", Fingerprint: "its certificate"})
	if got := rememberedLabel(ctx, store, posing); !strings.Contains(got, "posing") {
		t.Fatalf("another device's ID: %q", got)
	}
	store.Forget(func(d trust.Device) bool { return d.ID == posing.ID })
	stop()
	if got := rememberedLabel(t.Context(), store, p); !strings.Contains(got, "could not check") {
		t.Fatalf("unreachable: %q", got)
	}
}

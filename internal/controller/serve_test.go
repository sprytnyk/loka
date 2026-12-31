package controller

import (
	"bytes"
	"context"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

func TestTakenPortSuggestsAFreeOne(t *testing.T) {
	app := testCLI(t)
	ln, err := net.Listen("tcp", ":0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()
	port := strconv.Itoa(ln.Addr().(*net.TCPAddr).Port)
	t.Setenv("FORCE_COLOR", "")
	var out bytes.Buffer
	code := app.Run(context.Background(), []string{"--no-browser", "--port", port}, nil, &out, &out)
	want := "loka: error: port " + port + " is already in use. Stop the other program, or run with --port 0 to pick a free port\n"
	if code != 1 || out.String() != want {
		t.Fatalf("got %d %q", code, out.String())
	}
}

func TestShareCommandServesUntilStopped(t *testing.T) {
	app := testCLI(t)
	file := filepath.Join(t.TempDir(), "shared.txt")
	os.WriteFile(file, []byte("hello"), 0o644)
	out, stop, code := app.runLoka(t, nil, "share", "--address", "127.0.0.1", "--port", "0", file)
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
	resp, err := app.browser(t).Get(download)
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
	app := testCLI(t)
	out, stop, code := app.runLoka(t, nil, "--port", "0", "--no-browser")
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

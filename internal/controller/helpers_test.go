package controller

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"io"
	"net/http"
	"regexp"
	"sync"
	"testing"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/trust"
)

func testCLI(t *testing.T) Controller {
	t.Helper()
	dir := t.TempDir()
	return New("dev", func() (*trust.Store, error) { return repository.Open(dir) }, network.Discover)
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
func (c Controller) runLoka(t *testing.T, stdin io.Reader, args ...string) (*output, context.CancelFunc, <-chan int) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	out := &output{}
	code := make(chan int, 1)
	go func() { code <- c.Run(ctx, args, stdin, out, out) }()
	t.Cleanup(cancel)
	return out, cancel, code
}

// browser is an HTTP client that trusts Loka's certificate authority, as a
// phone that installed it does.
func (c Controller) browser(t *testing.T) *http.Client {
	t.Helper()
	store, err := c.open()
	if err != nil {
		t.Fatal(err)
	}
	ca, _ := x509.ParseCertificate(store.CA())
	roots := x509.NewCertPool()
	roots.AddCert(ca)
	return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{RootCAs: roots}}}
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

package repository

import (
	"crypto/tls"
	"crypto/x509"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/sprytnyk/loka/internal/trust"
)

func open(t *testing.T, dir string) *trust.Store {
	t.Helper()
	s, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestIdentityLastsAndIsPrivate(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "loka")
	first := open(t, dir)
	if again := open(t, dir); again.ID != first.ID || first.ID == "" {
		t.Fatalf("ID changed from %q to %q", first.ID, again.ID)
	}
	if other := open(t, t.TempDir()); other.ID == first.ID {
		t.Fatal("two devices got the same ID")
	}
	info, err := os.Stat(filepath.Join(dir, identityFile))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("identity readable by others: %v", mode)
	}
}

func TestConcurrentCertificateLoadsUseOneIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), identityFile)
	var creations atomic.Int32
	template := func() ([]byte, error) {
		creations.Add(1)
		// Give the other callers time to see that the identity is missing.
		time.Sleep(20 * time.Millisecond)
		return trust.GenerateIdentity()
	}

	start := make(chan struct{})
	var fingerprints [16]string
	var wg sync.WaitGroup
	for i := range fingerprints {
		wg.Go(func() {
			<-start
			cert, err := load(path, "this device's identity", template)
			if err != nil {
				t.Errorf("could not load identity: %v", err)
				return
			}
			_, fingerprints[i] = trust.Identify(cert.Leaf)
		})
	}
	close(start)
	wg.Wait()
	if got := creations.Load(); got != 1 {
		t.Errorf("prepared %d certificate templates, want 1", got)
	}
	for _, fingerprint := range fingerprints {
		if fingerprint == "" || fingerprint != fingerprints[0] {
			t.Fatal("concurrent callers did not load the same identity")
		}
	}
}

func TestCertificateCreationKeepsLegacyIdentity(t *testing.T) {
	legacyData, err := createIfMissing(filepath.Join(t.TempDir(), identityFile), trust.GenerateIdentity)
	if err != nil {
		t.Fatal(err)
	}
	legacy, err := tls.X509KeyPair(legacyData, legacyData)
	if err != nil {
		t.Fatal(err)
	}
	_, want := trust.Identify(legacy.Leaf)
	dir := t.TempDir()
	path := filepath.Join(dir, identityFile)
	cert, err := load(path, "this device's identity", func() ([]byte, error) {
		// An older process writes directly to the final path without the lock.
		if err := os.WriteFile(path, legacyData, 0o600); err != nil {
			t.Fatal(err)
		}
		return trust.GenerateIdentity()
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, got := trust.Identify(cert.Leaf); got != want {
		t.Error("startup did not use the identity already saved by the older process")
	}
	saved, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	if saved.Fingerprint() != want {
		t.Error("startup replaced the identity saved by the older process")
	}
}

func TestAuthorityLastsAndIsPrivate(t *testing.T) {
	dir := t.TempDir()
	first := open(t, dir)
	if again := open(t, dir); again.CAFingerprint() != first.CAFingerprint() {
		t.Fatal("the authority changed between runs")
	}
	if other := open(t, t.TempDir()); other.CAFingerprint() == first.CAFingerprint() {
		t.Fatal("two devices got the same authority")
	}
	info, err := os.Stat(filepath.Join(dir, caFile))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode&0o077 != 0 && os.PathSeparator == '/' {
		t.Fatalf("authority key readable by others: %v", mode)
	}
	ca, err := x509.ParseCertificate(first.CA())
	if err != nil {
		t.Fatal(err)
	}
	if !ca.IsCA || !ca.MaxPathLenZero || !strings.HasPrefix(ca.Subject.CommonName, "Loka") {
		t.Fatalf("authority %+v", ca.Subject)
	}
	if years := time.Until(ca.NotAfter).Hours() / 24 / 365; years < 9.9 {
		t.Fatalf("authority lasts %.1f years", years)
	}
}

package repository

import (
	"crypto/tls"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/sprytnyk/loka/internal/filemove"
	"github.com/sprytnyk/loka/internal/trust"
)

const (
	identityFile     = "identity.pem"
	caFile           = "ca.pem"
	certificatesLock = "certificates.lock"
	devicesFile      = "devices.json"
	devicesLock      = "devices.lock"
)

func OpenDefault() (*trust.Store, error) {
	dir, err := os.UserConfigDir()
	if err != nil {
		return nil, fmt.Errorf("could not find the settings directory: %w", err)
	}
	return Open(filepath.Join(dir, "sprytnyk.dev", "Loka"))
}

// Open reads the identity and the certificate authority in dir, making
// them the first time.
func Open(dir string) (*trust.Store, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("could not make the settings directory: %w", err)
	}
	cert, err := load(filepath.Join(dir, identityFile), "this device's identity", trust.GenerateIdentity)
	if err != nil {
		return nil, err
	}
	caPath := filepath.Join(dir, caFile)
	ca, err := load(caPath, "this device's certificate authority", trust.GenerateAuthority)
	if err != nil {
		return nil, err
	}
	return trust.NewStore(cert, ca, caPath, &deviceFile{
		path: filepath.Join(dir, devicesFile),
		lock: filepath.Join(dir, devicesLock),
	})
}

func load(path, what string, generate func() ([]byte, error)) (tls.Certificate, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		data, err = createIfMissing(path, generate)
	}
	var cert tls.Certificate
	if err == nil {
		cert, err = tls.X509KeyPair(data, data)
	}
	if err != nil {
		return tls.Certificate{}, fmt.Errorf("could not read %s in %s: %w", what, path, err)
	}
	return cert, nil
}

// createIfMissing serializes first-run certificate creation across Loka
// processes. Readers can open an existing certificate without the lock
// because it is written and closed before it appears at path.
func createIfMissing(path string, generate func() ([]byte, error)) ([]byte, error) {
	dir := filepath.Dir(path)
	lock, err := openLockedFile(filepath.Join(dir, certificatesLock))
	if err != nil {
		return nil, fmt.Errorf("could not lock certificate creation: %w", err)
	}
	defer lock.Close()
	if data, err := os.ReadFile(path); !errors.Is(err, fs.ErrNotExist) {
		return data, err
	}

	data, err := generate()
	if err != nil {
		return nil, err
	}
	if err := writePrivateFile(path, ".certificate-*", data, publishCertificate); err != nil {
		if errors.Is(err, fs.ErrExist) {
			return os.ReadFile(path) // an older Loka created it without taking the lock
		}
		return nil, err
	}
	return data, nil
}

func publishCertificate(from, to string) error {
	err := filemove.NoReplace(from, to)
	if !errors.Is(err, filemove.ErrUnsupported) {
		return err
	}
	// A hard link also publishes the finished file without replacing a winner.
	if err := os.Link(from, to); err != nil {
		return err
	}
	os.Remove(from)
	return nil
}

package repository

import (
	"os"
	"path/filepath"
)

func openLockedFile(path string) (*os.File, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, err
	}
	if err := lockFile(f); err != nil {
		f.Close()
		return nil, err
	}
	return f, nil
}

// writePrivateFile closes a temporary file before moving it into place,
// so readers never see a partially written file. Callers hold their locks.
func writePrivateFile(path, pattern string, data []byte, publish func(from, to string) error) error {
	f, err := os.CreateTemp(filepath.Dir(path), pattern)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = publish(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

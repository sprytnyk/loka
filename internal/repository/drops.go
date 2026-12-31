package repository

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/sprytnyk/loka/internal/transfer"
)

type Drops struct {
	root string
}

func NewDrops() Drops {
	return Drops{root: filepath.Join(os.TempDir(), "loka-"+transfer.RandomToken(9))}
}

func (d Drops) Close() {
	os.RemoveAll(d.root)
}

func (d Drops) Save(session, name string, directory bool, body io.Reader) (string, error) {
	parts, err := transfer.SplitName(name)
	if err != nil || session == "" || strings.Trim(session, "0123456789abcdefABCDEF") != "" {
		return "", errors.New("Invalid upload path")
	}
	for _, part := range parts {
		if transfer.LocalName(part) != part {
			return "", errors.New("Invalid upload path")
		}
	}
	root := filepath.Join(d.root, "uploads", session)
	target := filepath.Join(append([]string{root}, parts...)...)
	if directory {
		err = os.MkdirAll(target, 0o700)
	} else {
		err = store(target, body)
	}
	if err != nil {
		return "", err
	}
	return filepath.Join(root, parts[0]), nil
}

// store writes a new file, refusing to replace one.
func store(target string, body io.Reader) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, body); err != nil {
		f.Close()
		os.Remove(target)
		return err
	}
	return f.Close()
}

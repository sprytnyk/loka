package repository

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ExistingDir expands a leading ~ and returns the absolute path of an
// existing directory.
func ExistingDir(path string) (string, error) {
	if strings.TrimSpace(path) == "" {
		return "", errors.New("The destination must be an existing directory")
	}
	if path == "~" || strings.HasPrefix(path, "~/") || strings.HasPrefix(path, `~\`) {
		if home, err := os.UserHomeDir(); err == nil {
			if path == "~" {
				path = home
			} else {
				path = home + string(filepath.Separator) + path[2:]
			}
		}
	}
	abs, err := filepath.Abs(path)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(abs)
	if err != nil || !info.IsDir() {
		return "", errors.New("The destination must be an existing directory")
	}
	if path != abs {
		chosen, err := os.Stat(path)
		if err != nil || !os.SameFile(chosen, info) {
			return "", errors.New("This path could open a different directory. Choose the destination directly")
		}
	}
	return abs, nil
}

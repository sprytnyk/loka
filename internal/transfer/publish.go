package transfer

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/sprytnyk/loka/internal/filemove"
)

// publish moves each staged top-level item into destination. When one
// cannot move, it moves back the ones already moved, so a failed transfer
// still leaves nothing behind.
func publish(roots []string, destination string) ([]string, error) {
	moved := make([]string, 0, len(roots))
	for _, from := range roots {
		to, err := moveNoReplace(from, destination, filepath.Base(from))
		if err != nil {
			for i, path := range slices.Backward(moved) {
				os.Rename(path, roots[i])
			}
			return nil, err
		}
		moved = append(moved, to)
	}
	for i, path := range moved {
		moved[i] = filepath.Base(path)
	}
	return moved, nil
}

// moveNoReplace moves from into dir as name, or as a numbered name when
// something already has that name, and returns where it went.
func moveNoReplace(from, dir, name string) (string, error) {
	for i := 0; ; i++ {
		to := filepath.Join(dir, numbered(name, i))
		err := filemove.NoReplace(from, to)
		if errors.Is(err, filemove.ErrUnsupported) {
			err = renameIfFree(from, to)
		}
		if !errors.Is(err, fs.ErrExist) {
			return to, err
		}
	}
}

// renameMu keeps transfers in this process from checking the same free
// name at once and then both renaming onto it.
var renameMu sync.Mutex

// renameIfFree is the fallback for file systems that cannot refuse to
// replace in one step. Another process could still slip in between the
// check and the rename.
func renameIfFree(from, to string) error {
	renameMu.Lock()
	defer renameMu.Unlock()
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrExist}
	}
	return os.Rename(from, to)
}

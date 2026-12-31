package transfer

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
)

// Receive unpacks a transfer stream of size bytes of file content into
// destination. It unpacks into a hidden staging directory first, then moves
// each top-level item into destination under a name nothing else uses. So
// nothing that exists is overwritten, and a failed transfer leaves nothing
// behind. nameFor adapts each name to this system.
func Receive(ctx context.Context, r io.Reader, destination string, size int64, minItems int, done *atomic.Int64, nameFor func(string) string) ([]string, error) {
	staging, err := os.MkdirTemp(destination, ".loka-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(staging)

	u := unpacker{root: staging, localName: nameFor, staged: map[string]string{}}
	if err := u.unpack(ctx, tar.NewReader(archiveStream{r}), size, minItems, done); err != nil {
		return nil, err
	}
	return publish(u.roots, destination)
}

type archiveStream struct{ io.Reader }

func (s archiveStream) Read(p []byte) (int, error) {
	n, err := s.Reader.Read(p)
	if errors.Is(err, io.EOF) {
		err = io.ErrUnexpectedEOF
	}
	return n, err
}

func (u *unpacker) unpack(ctx context.Context, tr *tar.Reader, size int64, minItems int, done *atomic.Int64) error {
	var received int64
	for {
		hdr, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return transferError(ctx, err)
		}
		parts, err := SplitName(hdr.Name)
		if err != nil {
			return err
		}
		target, err := u.path(parts)
		if err != nil {
			return err
		}
		switch hdr.Typeflag {
		case tar.TypeDir:
			if err := os.MkdirAll(target, 0o755); err != nil {
				return err
			}
		case tar.TypeReg:
			if received += hdr.Size; hdr.Size < 0 || received > size {
				return errors.New("The sender sent more than it offered")
			}
			if err := writeFile(ctx, target, tr, done); err != nil {
				return transferError(ctx, err)
			}
		default:
			return fmt.Errorf("%s: only files and directories can be received", hdr.Name)
		}
	}
	if received != size || len(u.roots) < minItems {
		return errors.New("The transfer ended early")
	}
	// A cancel that arrives with the last bytes still wins.
	return ctx.Err()
}

func writeFile(ctx context.Context, target string, r io.Reader, done *atomic.Int64) error {
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(target, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(f, progressReader{ctx, r, done}); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// unpacker maps each path in a stream to a path inside root. Each directory
// or file gets its local name the first time it appears, numbered when that
// name is taken, and keeps it for the rest of the stream.
type unpacker struct {
	roots     []string
	root      string
	localName func(string) string
	staged    map[string]string // stream path -> path inside root
}

func (u *unpacker) path(parts []string) (string, error) {
	parent := u.root
	for i := range parts {
		key := strings.Join(parts[:i+1], "/")
		if staged, ok := u.staged[key]; ok {
			parent = staged
			continue
		}
		staged, err := freePath(parent, u.localName(parts[i]))
		if err != nil {
			return "", err
		}
		u.staged[key] = staged
		if i == 0 {
			u.roots = append(u.roots, staged)
		}
		parent = staged
	}
	return parent, nil
}

// freePath returns dir/name, numbered when something already has that name.
// A broken symbolic link counts as something. A name the file system
// refuses, such as one that is too long, is an error.
func freePath(dir, name string) (string, error) {
	for i := 0; ; i++ {
		path := filepath.Join(dir, numbered(name, i))
		_, err := os.Lstat(path)
		if errors.Is(err, fs.ErrNotExist) {
			return path, nil
		}
		if err != nil {
			return "", err
		}
	}
}

package transfer

import (
	"archive/tar"
	"context"
	"errors"
	"fmt"
	"io"
	"sync/atomic"
)

// A transfer between devices is a tar stream: one header per directory or
// file, in the order Collect listed them, then the file's bytes. The
// receiver unpacks it as it arrives, so neither side keeps a copy.

// WriteTar writes entries to w as a transfer stream, adding the bytes of
// file content it sends to done.
func WriteTar(ctx context.Context, w io.Writer, entries []Entry, done *atomic.Int64) error {
	tw := tar.NewWriter(w)
	for _, e := range entries {
		hdr := &tar.Header{Name: e.name, ModTime: e.info.ModTime(), Typeflag: tar.TypeReg, Mode: 0o644, Size: e.size}
		if e.dir {
			hdr.Name += "/"
			hdr.Typeflag, hdr.Mode, hdr.Size = tar.TypeDir, 0o755, 0
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return err
		}
		if e.dir {
			continue
		}
		if err := copyFile(ctx, tw, e, done); err != nil {
			return err
		}
	}
	return tw.Close()
}

// errReplaced means a file changed or was replaced after it was chosen.
var errReplaced = errors.New("changed or was replaced after it was chosen")

// errInUse means another program has a file open for writing, so it can't
// be read without the risk of an edit while it is sent.
var errInUse = errors.New("is open for writing in another program. Close it there and try again")

// copyFile sends one file, which must still be the file Collect saw,
// unchanged, at the size Collect saw. It checks again after copying, so an
// edit made while the file was read can't pass as a whole file.
func copyFile(ctx context.Context, w io.Writer, e Entry, done *atomic.Int64) error {
	f, info, err := openChosen(e.src, e.info)
	if err != nil {
		return err
	}
	defer f.Close()
	if !unchanged(e.info, info) {
		return fmt.Errorf("%s %w", e.src, errReplaced)
	}
	_, err = io.CopyN(w, progressReader{ctx, f, done}, e.size)
	if err != nil && !errors.Is(err, io.EOF) {
		return err
	}
	if err != nil || moreToRead(f) {
		return fmt.Errorf("%s changed while it was being sent", e.src)
	}
	if info, err := f.Stat(); err != nil || !unchanged(e.info, info) {
		return fmt.Errorf("%s changed while it was being sent", e.src)
	}
	return nil
}

func moreToRead(r io.Reader) bool {
	n, _ := r.Read(make([]byte, 1))
	return n > 0
}

// progressReader stops when ctx is done and adds what it reads to done.
type progressReader struct {
	ctx  context.Context
	r    io.Reader
	done *atomic.Int64
}

func (p progressReader) Read(b []byte) (int, error) {
	if err := p.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := p.r.Read(b)
	p.done.Add(int64(n))
	return n, err
}

package repository

import (
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/iotest"
)

func TestDropRetryAfterInterruptedUpload(t *testing.T) {
	drops := NewDrops()
	defer drops.Close()
	root, err := drops.Save("a1", "photos/", true, nil)
	if err != nil {
		t.Fatal(err)
	}
	const name = "photos/image.jpg"
	broken := io.MultiReader(strings.NewReader("partial"), iotest.ErrReader(io.ErrUnexpectedEOF))
	if _, err := drops.Save("a1", name, false, broken); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatalf("interrupted upload returned %v", err)
	}
	if files, err := os.ReadDir(root); err != nil || len(files) != 0 {
		t.Fatalf("partial file left behind: %v, %v", files, err)
	}
	retried, err := drops.Save("a1", name, false, strings.NewReader("complete"))
	if err != nil || retried != root {
		t.Fatalf("retry returned %q, %v", retried, err)
	}
	if _, err := drops.Save("a1", name, false, strings.NewReader("duplicate")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("duplicate upload returned %v", err)
	}
	other, err := drops.Save("b2", name, false, strings.NewReader("another"))
	if err != nil || other == root {
		t.Fatalf("another session returned %q, %v", other, err)
	}
	if data, err := os.ReadFile(filepath.Join(root, "image.jpg")); err != nil || string(data) != "complete" {
		t.Fatalf("original upload now contains %q, %v", data, err)
	}
}

func TestInvalidDropPathsCreateNothing(t *testing.T) {
	drops := Drops{root: filepath.Join(t.TempDir(), "drops")}
	for _, tc := range []struct{ session, name string }{
		{"", "file"},
		{"a/b", "file"},
		{"zz", "file"},
		{"ab", "/file"},
		{"ab", "dir/../file"},
		{"ab", "dir//file"},
		{"ab", "dir\\file"},
	} {
		if _, err := drops.Save(tc.session, tc.name, true, nil); err == nil {
			t.Errorf("accepted session %q, name %q", tc.session, tc.name)
		}
	}
	if _, err := os.Stat(drops.root); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("upload root after invalid requests: %v", err)
	}
}

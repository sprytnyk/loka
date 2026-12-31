package repository

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExistingDirExpandsHomeOnlyAtTheStart(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	downloads := filepath.Join(home, "My Downloads")
	if err := os.Mkdir(downloads, 0o700); err != nil {
		t.Fatal(err)
	}
	literal := filepath.Join(home, "~")
	if err := os.Mkdir(literal, 0o700); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{
		"~":               home,
		"~/My Downloads":  downloads,
		"~\\My Downloads": downloads,
		literal:           literal,
	} {
		if got, err := ExistingDir(path); err != nil || got != want {
			t.Errorf("ExistingDir(%q) = %q, %v, want %q", path, got, err, want)
		}
	}
	if _, err := ExistingDir("~/missing"); err == nil {
		t.Fatal("accepted a missing directory under home")
	}
}

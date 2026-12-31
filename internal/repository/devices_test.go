package repository

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"sync"
	"testing"

	"github.com/sprytnyk/loka/internal/trust"
)

func TestTrustFirstThenRefuseAChange(t *testing.T) {
	s := open(t, t.TempDir())
	laptop := trust.Device{ID: "laptop-id", Name: "laptop", Fingerprint: "aa"}
	if standing, _, err := s.Check(laptop.ID, laptop.Fingerprint); err != nil || standing != trust.New {
		t.Fatalf("got %v %v, want New", standing, err)
	}
	if err := s.Remember(laptop); err != nil {
		t.Fatal(err)
	}
	if standing, _, _ := s.Check(laptop.ID, "aa"); standing != trust.Known {
		t.Fatalf("got %v, want Known", standing)
	}
	standing, remembered, _ := s.Check(laptop.ID, "bb")
	if standing != trust.Changed || remembered.Name != "laptop" {
		t.Fatalf("got %v %+v, want Changed laptop", standing, remembered)
	}
	if err := s.Remember(trust.Device{ID: laptop.ID, Name: "laptop", Fingerprint: "bb"}); err == nil {
		t.Fatal("Remember replaced a certificate")
	}
	if err := s.Remember(trust.Device{ID: laptop.ID, Name: "new name", Fingerprint: "aa"}); err != nil {
		t.Fatal(err)
	}
	if _, d, _ := s.Check(laptop.ID, "aa"); d.Name != "new name" {
		t.Fatalf("name not updated: %+v", d)
	}
}

func TestForgetByNameDropsEveryMatch(t *testing.T) {
	dir := t.TempDir()
	s := open(t, dir)
	for _, d := range []trust.Device{{ID: "1", Name: "laptop", Fingerprint: "a"}, {ID: "2", Name: "laptop", Fingerprint: "b"}, {ID: "3", Name: "phone", Fingerprint: "c"}} {
		if err := s.Remember(d); err != nil {
			t.Fatal(err)
		}
	}
	// Another process forgets; this one sees it at once.
	forgotten, err := open(t, dir).Forget(func(d trust.Device) bool { return d.Name == "laptop" })
	if err != nil || len(forgotten) != 2 {
		t.Fatalf("forgot %v, %v", forgotten, err)
	}
	if standing, _, _ := s.Check("1", "a"); standing != trust.New {
		t.Fatalf("got %v after forgetting, want New", standing)
	}
	left, _ := s.Devices()
	if len(left) != 1 || left[0].Name != "phone" {
		t.Fatalf("left %+v", left)
	}
}

func TestConcurrentRemembersKeepEveryDevice(t *testing.T) {
	s := open(t, t.TempDir())
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Go(func() {
			if err := s.Remember(trust.Device{ID: fmt.Sprint(i), Name: "d", Fingerprint: "f"}); err != nil {
				t.Error(err)
			}
		})
		wg.Go(func() { s.Check(fmt.Sprint(i), "f") })
	}
	wg.Wait()
	if devices, _ := s.Devices(); len(devices) != 40 {
		t.Fatalf("kept %d of 40 devices", len(devices))
	}
}

// TestSeparateProcessesKeepEveryDevice runs real Loka-like processes
// that each remember devices in one settings directory at once, so the
// lock must work between processes, not only between open files.
func TestSeparateProcessesKeepEveryDevice(t *testing.T) {
	const processes, each = 8, 15
	dir := t.TempDir()
	var wg sync.WaitGroup
	for p := range processes {
		cmd := exec.Command(os.Args[0], "-test.run=^TestRememberInChild$")
		cmd.Env = append(os.Environ(), "LOKA_TEST_DIR="+dir, fmt.Sprintf("LOKA_TEST_PREFIX=%d-", p), fmt.Sprintf("LOKA_TEST_COUNT=%d", each))
		wg.Go(func() {
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("process %d: %v\n%s", p, err, out)
			}
		})
	}
	wg.Wait()
	if devices, _ := open(t, dir).Devices(); len(devices) != processes*each {
		t.Fatalf("kept %d of %d devices", len(devices), processes*each)
	}
}

// TestRememberInChild is the process TestSeparateProcessesKeepEveryDevice
// starts. On its own it does nothing.
func TestRememberInChild(t *testing.T) {
	dir := os.Getenv("LOKA_TEST_DIR")
	if dir == "" {
		t.Skip("run by TestSeparateProcessesKeepEveryDevice")
	}
	count, err := strconv.Atoi(os.Getenv("LOKA_TEST_COUNT"))
	if err != nil {
		t.Fatal(err)
	}
	s := open(t, dir)
	for i := range count {
		if err := s.Remember(trust.Device{ID: os.Getenv("LOKA_TEST_PREFIX") + fmt.Sprint(i), Name: "d", Fingerprint: "f"}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestRememberKeepsTheLastAddress(t *testing.T) {
	s := open(t, t.TempDir())
	d := trust.Device{ID: "1", Name: "laptop", Fingerprint: "a", Host: "192.0.2.10", Port: 45873}
	if err := s.Remember(d); err != nil {
		t.Fatal(err)
	}
	// A device that sends here doesn't say where it listens, so its
	// address stays.
	if err := s.Remember(trust.Device{ID: "1", Name: "renamed", Fingerprint: "a"}); err != nil {
		t.Fatal(err)
	}
	want := d
	want.Name = "renamed"
	if got, _ := s.Devices(); !slices.Equal(got, []trust.Device{want}) {
		t.Fatalf("got %+v", got)
	}
	want.Host, want.Port = "192.0.2.11", 45000
	if err := s.Remember(want); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Devices(); !slices.Equal(got, []trust.Device{want}) {
		t.Fatalf("got %+v", got)
	}
}

func TestDeviceFileCompatibility(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "devices.json")
	legacy := `[{"id":"1","name":"desk","fingerprint":"aa","host":"192.0.2.10","port":45873},{"id":"2","name":"tablet","fingerprint":"bb"}]`
	if err := os.WriteFile(path, []byte(legacy), 0o600); err != nil {
		t.Fatal(err)
	}
	store := open(t, dir)
	standing, known, err := store.Check("1", "aa")
	if err != nil || standing != trust.Known || known.Name != "desk" || known.Host != "192.0.2.10" || known.Port != 45873 {
		t.Fatalf("read existing device: %v, %+v, %v", standing, known, err)
	}
	if err := store.Remember(known); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("ambiguous selection")
	if _, err := store.ForgetChosen(func(devices []trust.Device) ([]trust.Device, error) {
		return devices, refused
	}); !errors.Is(err, refused) {
		t.Fatalf("forget returned %v", err)
	}
	if got, err := os.ReadFile(path); err != nil || string(got) != legacy {
		t.Fatalf("unchanged devices were rewritten: %s, %v", got, err)
	}
	if _, err := store.Forget(func(d trust.Device) bool { return d.ID == "2" }); err != nil {
		t.Fatal(err)
	}
	const want = `[
  {
    "id": "1",
    "name": "desk",
    "fingerprint": "aa",
    "host": "192.0.2.10",
    "port": 45873
  }
]
`
	if got, err := os.ReadFile(path); err != nil || string(got) != want {
		t.Fatalf("updated device file: %s, %v", got, err)
	}
}

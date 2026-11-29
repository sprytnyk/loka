package trust

import (
	"crypto/rand"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func TestNicknameIsStableAndReadable(t *testing.T) {
	word := regexp.MustCompile(`^[a-z]+-[a-z]+$`)
	seen := map[string]bool{}
	for range 200 {
		name := Nickname(rand.Text())
		if !word.MatchString(name) {
			t.Fatalf("nickname %q", name)
		}
		seen[name] = true
	}
	// There are 4096 pairs, so 200 IDs should give well over 150 different
	// ones.
	if len(seen) < 150 {
		t.Fatalf("only %d different nicknames for 200 IDs", len(seen))
	}
	// Changing the words or how they're picked renames every device.
	if got := Nickname("K7M4Q2VN"); got != "sleepy-rabbit" {
		t.Fatalf("nickname changed to %q", got)
	}
	if !MatchesID("K7M4Q2VN", "K7M4Q2VN") || !MatchesID("K7M4Q2VN", strings.ToUpper(Nickname("K7M4Q2VN"))) || MatchesID("K7M4Q2VN", "") {
		t.Fatal("MatchesID")
	}
	for _, words := range [][]string{adjectives, animals} {
		if len(words) != 64 || len(slices.Compact(slices.Sorted(slices.Values(words)))) != 64 {
			t.Fatalf("want 64 different words, got %v", words)
		}
	}
}

func TestRememberKeepsTheLastAddress(t *testing.T) {
	s := open(t, t.TempDir())
	d := Device{ID: "1", Name: "laptop", Fingerprint: "a", Host: "192.0.2.10", Port: 45873}
	if err := s.Remember(d); err != nil {
		t.Fatal(err)
	}
	// A device that sends here doesn't say where it listens, so its
	// address stays.
	if err := s.Remember(Device{ID: "1", Name: "renamed", Fingerprint: "a"}); err != nil {
		t.Fatal(err)
	}
	want := d
	want.Name = "renamed"
	if got, _ := s.Devices(); !slices.Equal(got, []Device{want}) {
		t.Fatalf("got %+v", got)
	}
	want.Host, want.Port = "192.0.2.11", 45000
	if err := s.Remember(want); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Devices(); !slices.Equal(got, []Device{want}) {
		t.Fatalf("got %+v", got)
	}
}

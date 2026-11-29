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

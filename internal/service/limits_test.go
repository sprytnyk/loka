package service

import (
	"testing"
	"time"
)

func TestTriesComeBackSlowly(t *testing.T) {
	var b pairingBudget
	now := time.Now()
	for range pairingTries {
		b.take(now)
	}
	if b.take(now.Add(pairingRefill - time.Second)) {
		t.Fatal("a try came back too soon")
	}
	if !b.take(now.Add(pairingRefill)) || b.take(now.Add(pairingRefill)) {
		t.Fatal("not exactly one try came back")
	}
}

package service

import (
	"strings"
	"testing"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/trust"
)

func TestRememberedTargetFollowsIdentity(t *testing.T) {
	laptop := trust.Device{ID: "K7M4Q2VNLAPTOP", Name: "my laptop"}
	mac := trust.Device{ID: "PRB52SM6MAC", Name: "mac"}
	devices := []trust.Device{laptop, mac}
	byName, err := rememberedTarget(devices, laptop.Name, "")
	if err != nil || byName != laptop {
		t.Fatalf("lookup by name got %+v, %v", byName, err)
	}
	byID, err := rememberedTarget(devices, "", strings.ToUpper(trust.Nickname(laptop.ID)))
	if err != nil || byID != laptop {
		t.Fatalf("lookup by nickname got %+v, %v", byID, err)
	}
	if byFullID, err := rememberedTarget(devices, "", laptop.ID); err != nil || byFullID != laptop {
		t.Fatalf("lookup by full ID got %+v, %v", byFullID, err)
	}
	// The Mac takes the first row and advertises the laptop's name and old address.
	other := network.Peer{ID: mac.ID, Name: laptop.Name, Host: "192.0.2.10", Port: 45873}
	if peer, err := onlineTarget([]network.Peer{other}, byID); err == nil || peer.ID != "" {
		t.Fatalf("offline laptop resolved to %+v, %v", peer, err)
	}
	// The laptop comes back with a new name, address and port.
	returned := network.Peer{ID: laptop.ID, Name: "renamed", Host: "192.0.2.11", Port: 45000}
	if peer, err := onlineTarget([]network.Peer{other, returned}, byID); err != nil || peer != returned {
		t.Fatalf("online laptop resolved to %+v, %v", peer, err)
	}
	devices = append(devices, trust.Device{ID: laptop.ID, Name: laptop.Name})
	if _, err := rememberedTarget(devices, "", trust.Nickname(laptop.ID)); err == nil {
		t.Error("nickname matched multiple remembered devices")
	}
	if _, err := rememberedTarget(devices, laptop.Name, ""); err == nil {
		t.Error("name matched multiple remembered devices")
	}
}

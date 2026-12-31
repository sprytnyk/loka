package service

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/peer"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

type Discover func(context.Context, string) ([]network.Peer, error)

type Targets struct {
	Store    *trust.Store
	Discover Discover
}

type Target struct {
	Peer  network.Peer
	saved bool
}

func (s Targets) Resolve(ctx context.Context, name, id string, searching func()) (Target, error) {
	devices, err := s.Store.Devices()
	if err != nil {
		return Target{}, err
	}
	target, err := rememberedTarget(devices, name, id)
	if err != nil {
		return Target{}, err
	}
	if target.Host != "" {
		saved := network.Peer{ID: target.ID, Name: target.Name, Host: target.Host, Port: target.Port}
		if _, known := peer.Probe(ctx, s.Store, saved); known {
			return Target{Peer: saved, saved: true}, nil
		}
	}
	searching()
	peers, err := s.Discover(ctx, s.Store.ID)
	if err != nil {
		return Target{}, err
	}
	peer, err := onlineTarget(peers, target)
	return Target{Peer: peer}, err
}

func (s Targets) Shortcut(id string) string {
	if id == "" {
		return ""
	}
	devices, _ := s.Store.Devices()
	nickname := trust.Nickname(id)
	if device, err := rememberedTarget(devices, "", nickname); err == nil && device.ID == id {
		return nickname
	}
	return ""
}

func rememberedTarget(devices []trust.Device, name, id string) (trust.Device, error) {
	var target trust.Device
	selector, value := "name", name
	if id != "" {
		selector, value = "ID", id
	}
	for _, device := range devices {
		match := device.Name == name
		if id != "" {
			match = trust.MatchesID(device.ID, id)
		}
		if !match {
			continue
		}
		if target.ID != "" {
			return trust.Device{}, fmt.Errorf("more than one remembered device matches %s %q. Choose from the numbered list", selector, value)
		}
		target = device
	}
	if target.ID == "" {
		return trust.Device{}, fmt.Errorf("no remembered device matches %s %q. Send to it once using the numbered list", selector, value)
	}
	return target, nil
}

func onlineTarget(peers []network.Peer, target trust.Device) (network.Peer, error) {
	for _, peer := range peers {
		if peer.ID == target.ID {
			return peer, nil
		}
	}
	return network.Peer{}, fmt.Errorf("could not find %q with ID %q on the local network. Open Loka on that device and try again", target.Name, trust.Nickname(target.ID))
}

func (s Targets) Send(t *transfer.Transfer, entries []transfer.Entry, from string, target Target) error {
	device := target.Peer
	err := SendTo(t, entries, s.Store, from, device)
	unavailable, retry := errors.AsType[*noOffersError](err)
	if !target.saved || !retry || unavailable.fingerprint == "" {
		return err
	}
	peers, searchErr := s.Discover(t.Context(), s.Store.ID)
	if searchErr != nil {
		return err
	}
	for _, p := range peers {
		if p.ID != device.ID || (p.Host == device.Host && p.Port == device.Port) {
			continue
		}
		// Anyone can announce the ID, so the device there must show the same
		// certificate as at the saved address, and Loka must still remember it.
		return send(t, entries, s.Store, from, peer.NewClient(s.Store, p, unavailable.fingerprint))
	}
	return err
}

type Verification uint8

const (
	Unverified Verification = iota
	Unreachable
	Verified
	Mismatch
)

func VerifyPeers(ctx context.Context, store *trust.Store, peers []network.Peer) []Verification {
	verified := make([]Verification, len(peers))
	if store == nil {
		return verified
	}
	devices, _ := store.Devices()
	remembered := make(map[string]bool, len(devices))
	for _, device := range devices {
		remembered[device.ID] = true
	}
	var wg sync.WaitGroup
	for i, device := range peers {
		if !remembered[device.ID] {
			continue
		}
		wg.Go(func() {
			verified[i] = verifyPeer(ctx, store, device)
		})
	}
	wg.Wait()
	return verified
}

func verifyPeer(ctx context.Context, store *trust.Store, device network.Peer) Verification {
	reached, known := peer.Probe(ctx, store, device)
	if !reached {
		return Unreachable
	}
	if !known {
		return Mismatch
	}
	return Verified
}

type AmbiguousDeviceError struct {
	Name    string
	Matches []trust.Device
}

func (e *AmbiguousDeviceError) Error() string {
	return fmt.Sprintf("%q matches more than one remembered device, so Loka forgot none", e.Name)
}

func Forget(store *trust.Store, nameOrID string) ([]trust.Device, error) {
	return store.ForgetChosen(func(devices []trust.Device) ([]trust.Device, error) {
		return devicesToForget(devices, nameOrID)
	})
}

// devicesToForget picks the devices loka forget NAME|ID means. A full ID
// picks that device alone. A nickname picks one device only when no other
// device has it as nickname or name, since nicknames can repeat and
// anyone can pick a name. Otherwise a name picks every device with it.
// When it can't tell which device is meant, it forgets none and lists
// them by full ID instead.
func devicesToForget(devices []trust.Device, nameOrID string) ([]trust.Device, error) {
	if i := slices.IndexFunc(devices, func(d trust.Device) bool { return d.ID == nameOrID }); i >= 0 {
		return devices[i : i+1], nil
	}
	byNickname := func(d trust.Device) bool { return trust.MatchesID(d.ID, nameOrID) }
	matches := slices.DeleteFunc(devices, func(d trust.Device) bool { return !byNickname(d) && d.Name != nameOrID })
	if len(matches) == 1 || !slices.ContainsFunc(matches, byNickname) {
		return matches, nil
	}
	return nil, &AmbiguousDeviceError{Name: nameOrID, Matches: matches}
}

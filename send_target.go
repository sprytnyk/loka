package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/server"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

// sendTarget finds the device to send to. saved says it is a remembered
// device at the address where it last took a transfer, found without
// searching the network.
func sendTarget(ctx context.Context, o options, store *trust.Store, stdin io.Reader, stdout io.Writer) (peer network.Peer, saved bool, err error) {
	if o.to != "" {
		return network.Peer{Name: o.to, Host: o.to, Port: o.peerPort}, false, nil
	}

	var target trust.Device
	if o.device != "" || o.deviceID != "" {
		devices, err := store.Devices()
		if err != nil {
			return network.Peer{}, false, err
		}
		target, err = rememberedTarget(devices, o.device, o.deviceID)
		if err != nil {
			return network.Peer{}, false, err
		}
		// Send straight to where it last took a transfer, if it's still
		// there. Otherwise search, since its address may have changed.
		if target.Host != "" {
			if _, known := checkRemembered(ctx, store, target.ID, target.Host, target.Port); known {
				return network.Peer{ID: target.ID, Name: target.Name, Host: target.Host, Port: target.Port}, true, nil
			}
		}
	}

	fmt.Fprintln(stdout, "Searching for devices on the local network...")
	peers, err := discoverPeers(ctx, store.ID)
	if err != nil {
		return network.Peer{}, false, err
	}
	if target.ID != "" {
		peer, err := onlineTarget(peers, target)
		return peer, false, err
	}
	if len(peers) == 0 {
		return network.Peer{}, false, errors.New("no devices found. Open Loka on the receiving device or use --to ADDRESS")
	}
	labels := peerLabels(ctx, store, peers)
	for i, peer := range peers {
		fmt.Fprintf(stdout, "  %d. ", i+1)
		printPeer(stdout, peer, labels[i])
	}
	peer, err = choosePeer(ctx, peers, stdin, stdout)
	return peer, false, err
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

// sendToTarget sends to peer. When peer is a remembered device at its
// saved address and the device there says it takes no transfers, as loka
// share does on a port loka receive used before, it searches for the same
// device and tries once where it is now. Only that answer leads to a
// retry, because it means the first offer created nothing. If an answer
// was lost, the offer may have reached the receiver, and a retry would
// show it twice.
func sendToTarget(t *transfer.Transfer, entries []transfer.Entry, store *trust.Store, peer network.Peer, saved bool) error {
	err := server.SendTo(t, entries, store, hostname(), peer.Host, peer.Port, peer.ID)
	fingerprint, noOffers := server.NoOffers(err)
	if !saved || !noOffers || fingerprint == "" {
		return err
	}
	peers, searchErr := discoverPeers(t.Context(), store.ID)
	if searchErr != nil {
		return err
	}
	i := slices.IndexFunc(peers, func(p network.Peer) bool {
		return p.ID == peer.ID && (p.Host != peer.Host || p.Port != peer.Port)
	})
	if i < 0 {
		return err
	}
	// Anyone can announce the ID, so the device there must show the same
	// certificate as at the saved address, and Loka must still remember it.
	return server.SendAgain(t, entries, store, hostname(), peers[i].Host, peers[i].Port, peer.ID, fingerprint)
}

func onlineTarget(peers []network.Peer, target trust.Device) (network.Peer, error) {
	for _, peer := range peers {
		if peer.ID == target.ID {
			return peer, nil
		}
	}
	return network.Peer{}, fmt.Errorf("could not find %q with ID %q on the local network. Open Loka on that device and try again", target.Name, trust.Nickname(target.ID))
}

func choosePeer(ctx context.Context, peers []network.Peer, stdin io.Reader, stdout io.Writer) (network.Peer, error) {
	noSelection := errors.New("no device selected. Use --id ID, --device NAME or --to ADDRESS to send without the list")
	if stdin == nil {
		return network.Peer{}, noSelection
	}
	reader := bufio.NewReader(stdin)
	type answer struct {
		line string
		err  error
	}
	// The buffer lets an active read finish even if the prompt was cancelled.
	read := make(chan answer, 1)
	for ctx.Err() == nil {
		fmt.Fprint(stdout, "Enter a device number or q to cancel: ")
		go func() {
			line, err := readLine(reader)
			read <- answer{line, err}
		}()
		var response answer
		select {
		case <-ctx.Done():
			return network.Peer{}, ctx.Err()
		case response = <-read:
		}
		switch {
		case errors.Is(response.err, io.EOF):
			return network.Peer{}, noSelection
		case response.err != nil:
			return network.Peer{}, fmt.Errorf("could not read device selection: %w", response.err)
		}
		choice := strings.TrimSpace(response.line)
		if strings.EqualFold(choice, "q") {
			return network.Peer{}, errors.New("send cancelled")
		}
		if number, err := strconv.Atoi(choice); err == nil && number >= 1 && number <= len(peers) {
			return peers[number-1], nil
		}
		fmt.Fprintf(stdout, "Enter a number from 1 to %d.\n", len(peers))
	}
	return network.Peer{}, ctx.Err()
}

// discoverPeers searches the local network for devices. Tests replace it,
// since a search finds nothing on loopback.
var discoverPeers = func(ctx context.Context, selfID string) ([]network.Peer, error) {
	d := network.New(network.Announcement{ID: selfID})
	d.Search(ctx)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	peers, problem := d.List()
	if problem != "" {
		return nil, errors.New(problem)
	}
	return peers, nil
}

func peerLabels(ctx context.Context, store *trust.Store, peers []network.Peer) []string {
	labels := make([]string, len(peers))
	if store == nil {
		return labels
	}
	devices, _ := store.Devices()
	remembered := make(map[string]bool, len(devices))
	for _, device := range devices {
		remembered[device.ID] = true
	}
	var wg sync.WaitGroup
	for i, peer := range peers {
		if remembered[peer.ID] {
			wg.Go(func() { labels[i] = rememberedLabel(ctx, store, peer) })
		}
	}
	wg.Wait()
	return labels
}

func printPeer(stdout io.Writer, peer network.Peer, label string) {
	address := net.JoinHostPort(peer.Host, strconv.Itoa(peer.Port))
	fmt.Fprintf(stdout, "%s  %s%s\n", displayPeerName(peer.Name), address, label)
}

func displayPeerName(name string) string {
	if name == "" {
		return "Unnamed device"
	}
	if strings.ContainsFunc(name, func(r rune) bool { return !unicode.IsPrint(r) }) {
		return strconv.Quote(name)
	}
	return name
}

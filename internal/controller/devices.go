package controller

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"strconv"
	"strings"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

// hostname names this device for other devices.
func hostname() string {
	if name, err := os.Hostname(); err == nil && name != "" {
		return name
	}
	return "Loka"
}

func deviceLabel(name string, store *trust.Store) string {
	label := displayPeerName(name)
	if store != nil {
		label += "  ID: " + trust.Nickname(store.ID)
	}
	return label
}

func (c Controller) me(w io.Writer) error {
	store, err := c.open()
	fmt.Fprintln(w, deviceLabel(hostname(), store))
	printAddresses(w, network.LocalAddresses())
	return err
}

func printAddresses(w io.Writer, addresses []string) {
	if len(addresses) == 0 {
		fmt.Fprintln(w, "No local addresses found.")
	}
	for _, address := range addresses {
		fmt.Fprintln(w, address)
	}
}

func (c Controller) devices(ctx context.Context, stdout io.Writer) error {
	peers, err := c.discover(ctx, transfer.RandomToken(16))
	if err != nil {
		return err
	}
	if len(peers) == 0 {
		fmt.Fprintln(stdout, "No devices found.")
		return nil
	}
	store, _ := c.open()
	printPeers(ctx, stdout, store, peers, false)
	return nil
}

func printPeers(ctx context.Context, stdout io.Writer, store *trust.Store, peers []network.Peer, numbered bool) {
	verified := service.VerifyPeers(ctx, store, peers)
	for i, peer := range peers {
		if numbered {
			fmt.Fprintf(stdout, "  %d. ", i+1)
		}
		address := net.JoinHostPort(peer.Host, strconv.Itoa(peer.Port))
		fmt.Fprintf(stdout, "%s  %s%s\n", displayPeerName(peer.Name), address, rememberedLabel(peer.ID, verified[i]))
	}
}

func rememberedLabel(id string, status service.Verification) string {
	switch status {
	case service.Unreachable:
		return "  (remembered ID, could not check it)"
	case service.Verified:
		return "  (remembered, ID " + trust.Nickname(id) + ")"
	case service.Mismatch:
		return "  (not the remembered device: another device may be posing as it)"
	}
	return ""
}

func (c Controller) forget(nameOrID string, stdout io.Writer) error {
	store, err := c.open()
	if err != nil {
		return err
	}

	forgotten, err := service.Forget(store, nameOrID)
	if ambiguous, ok := errors.AsType[*service.AmbiguousDeviceError](err); ok {
		var list strings.Builder
		for _, d := range ambiguous.Matches {
			fmt.Fprintf(&list, "\n  %s  %s", displayPeerName(d.Name), singleLine(d.ID))
		}
		return fmt.Errorf("%w. Forget one by its full ID:%s", err, list.String())
	}
	if err != nil {
		return err
	}
	switch len(forgotten) {
	case 0:
		return fmt.Errorf("no remembered device has the name or ID %q", nameOrID)
	case 1:
		fmt.Fprintf(stdout, "Forgot %s.\n", displayPeerName(forgotten[0].Name))
	default:
		fmt.Fprintf(stdout, "Forgot %d devices named %s.\n", len(forgotten), singleLine(nameOrID))
	}
	return nil
}

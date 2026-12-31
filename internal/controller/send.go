package controller

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/transfer"
)

func (c Controller) send(ctx context.Context, o options, stdin io.Reader, stdout io.Writer) error {
	var text string
	if o.fromStdin {
		var err error
		text, err = readTextInput(stdin)
		if err != nil {
			return err
		}
	}
	payload, err := service.Prepare(o.paths, text)
	if err != nil {
		return err
	}
	store, err := c.open()
	if err != nil {
		return err
	}
	targets := service.Targets{Store: store, Discover: c.discover}
	target, err := sendTarget(ctx, o, targets, stdin, stdout)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	name := displayPeerName(target.Peer.Name)
	t := payload.Transfer(name)
	stop := context.AfterFunc(ctx, t.Stop)
	defer stop()
	go func() { t.Finish(targets.Send(t, payload.Entries, hostname(), target)) }()
	v := follow(t, stdout)
	if v.Status != transfer.Complete {
		return errors.New(singleLine(cmp.Or(v.Error, string(v.Status))))
	}
	if v.NewDevice {
		if id := targets.Shortcut(target.Peer.ID); id != "" {
			fmt.Fprintf(stdout, "Use --id %s to send to %s again.\n", id, name)
		}
	}
	return nil
}

func readTextInput(stdin io.Reader) (string, error) {
	data, err := io.ReadAll(io.LimitReader(stdin, transfer.MaxText+1))
	if err != nil {
		return "", fmt.Errorf("could not read standard input: %w", err)
	}
	switch {
	case len(data) == 0:
		return "", errors.New("standard input is empty")
	case len(data) > transfer.MaxText:
		return "", errors.New("the text is longer than 1 MB. Send it as a file instead")
	case !utf8.Valid(data):
		return "", errors.New("standard input must be UTF-8 text")
	}
	return string(data), nil
}

func sendTarget(ctx context.Context, o options, targets service.Targets, stdin io.Reader, stdout io.Writer) (service.Target, error) {
	if o.to != "" {
		return service.Target{Peer: network.Peer{Name: o.to, Host: o.to, Port: o.peerPort}}, nil
	}
	searching := func() {
		fmt.Fprintln(stdout, "Searching for devices on the local network...")
	}
	if o.device != "" || o.deviceID != "" {
		return targets.Resolve(ctx, o.device, o.deviceID, searching)
	}
	searching()
	peers, err := targets.Discover(ctx, targets.Store.ID)
	if err != nil {
		return service.Target{}, err
	}
	if len(peers) == 0 {
		return service.Target{}, errors.New("no devices found. Open Loka on the receiving device or use --to ADDRESS")
	}
	printPeers(ctx, stdout, targets.Store, peers, true)
	peer, err := choosePeer(ctx, peers, stdin, stdout)
	return service.Target{Peer: peer}, err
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

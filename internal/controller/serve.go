package controller

import (
	"context"
	"fmt"
	"io"
	"net"
	"strconv"

	"github.com/sprytnyk/loka/internal/desktop"
	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/server"
	"github.com/sprytnyk/loka/internal/service"
)

// listenOn opens the listening port, with a hint when it is taken. Port 0
// picks a free one.
func listenOn(port int) (net.Listener, int, error) {
	ln, err := net.Listen("tcp", ":"+strconv.Itoa(port))
	if network.AddressInUse(err) {
		return nil, 0, fmt.Errorf("port %d is already in use. Stop the other program, or run with --port 0 to pick a free port", port)
	}
	if err != nil {
		return nil, 0, fmt.Errorf("could not listen on port %d: %w", port, err)
	}
	return ln, ln.Addr().(*net.TCPAddr).Port, nil
}

// startDevice runs the server with discovery, as serve and receive do.
func (c Controller) startDevice(ctx context.Context, name string, port int) (*server.Server, net.Listener, int, error) {
	store, err := c.open()
	if err != nil {
		return nil, nil, 0, err
	}
	ln, port, err := listenOn(port)
	if err != nil {
		return nil, nil, 0, err
	}
	s := server.New(c.version, service.NewSession(name, store))
	s.Devices = network.New(network.Announcement{ID: store.ID, Name: name, Port: port})
	s.Devices.Start(ctx)
	return s, ln, port, nil
}

func (c Controller) serve(ctx context.Context, o options, stdout io.Writer) error {
	s, ln, port, err := c.startDevice(ctx, hostname(), o.port)
	if err != nil {
		return err
	}
	defer s.Close()
	url := fmt.Sprintf("http://127.0.0.1:%d/", port)
	fmt.Fprintf(stdout, "Loka %s is running at %s (Ctrl+C to stop)\n", c.version, url)
	if !o.noBrowser {
		if err := desktop.OpenBrowser(url); err != nil {
			fmt.Fprintf(stdout, "Open %s in your browser.\n", url)
		}
	}
	return s.Serve(ctx, ln)
}

func (c Controller) receive(ctx context.Context, o options, stdin io.Reader, stdout io.Writer) error {
	name := hostname()
	s, ln, port, err := c.startDevice(ctx, name, o.port)
	if err != nil {
		return err
	}
	defer s.Close()
	served := make(chan error, 1)
	go func() { served <- s.Serve(ctx, ln) }()
	fmt.Fprintln(stdout, deviceLabel(name, s.Session.Trust))
	fmt.Fprintf(stdout, "Loka %s is waiting for transfers on port %d (Ctrl+C to stop)\n\n", c.version, port)
	if addresses := network.LocalAddresses(); len(addresses) > 0 {
		fmt.Fprintln(stdout, "To send from a phone, open this in its browser:")
		printLinks(stdout, s.Session.Trust, addresses, port, "/#r="+s.Session.ReceiveToken)
	}
	return receiveLoop(ctx, s.Session, stdin, stdout, served)
}

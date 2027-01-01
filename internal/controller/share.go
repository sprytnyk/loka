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
	"github.com/sprytnyk/loka/internal/qr"
	"github.com/sprytnyk/loka/internal/server"
	"github.com/sprytnyk/loka/internal/service"
	"github.com/sprytnyk/loka/internal/trust"
)

func (c Controller) share(ctx context.Context, o options, stdout io.Writer) error {
	addresses := network.LocalAddresses()
	if o.address != "" {
		addresses = []string{o.address}
	}
	if len(addresses) == 0 {
		return errors.New("could not find a local address; give one with --address")
	}
	link, err := service.Share(o.paths, "")
	if err != nil {
		return err
	}
	defer link.Stop()
	store, err := c.open()
	if err != nil {
		return err
	}
	pin, err := store.BrowserKeyPin()
	if err != nil {
		return err
	}
	ln, port, err := listenOn(o.port)
	if err != nil {
		return err
	}
	s := server.New(c.version, service.NewSession(hostname(), store))
	s.OnlyLinks = true
	s.Session.Transfers.Add(link)
	fmt.Fprintln(stdout, "Open this on a phone or in a browser:")
	printLinks(stdout, store, addresses, port, "/#d="+link.Token)
	fmt.Fprintln(stdout, "With curl:")
	for _, address := range addresses {
		fmt.Fprintf(stdout, "curl -kOJ --pinnedpubkey %s %s\n", pin, hostURL("https", address, port, "/download/"+link.Token))
	}
	return s.Serve(ctx, ln)
}

// hostURL is the URL of path on this device at address.
func hostURL(scheme, address string, port int, path string) string {
	return scheme + "://" + net.JoinHostPort(address, strconv.Itoa(port)) + path
}

// printLinks prints path at each address, each under its QR code when
// stdout is a terminal, so a phone can open it by camera. These links are
// plain HTTP: the page there moves the browser to HTTPS, or offers to
// install Loka's certificate first. Someone on the network could change
// that page, so it also prints HTTPS links for phones with the
// certificate, and the certificate's fingerprint to check it by. It warns
// about the addresses where installing the certificate won't help.
func printLinks(stdout io.Writer, store *trust.Store, addresses []string, port int, path string) {
	f, ok := stdout.(*os.File)
	codes := ok && isTerminal(f)
	for i, address := range addresses {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		link := hostURL("http", address, port, path)
		if codes {
			if code, err := qr.Encode(link); err == nil {
				fmt.Fprint(stdout, code.Text())
			}
		}
		fmt.Fprintln(stdout, link)
		fmt.Fprintln(stdout, "Safer, once the phone has Loka's certificate:")
		fmt.Fprintln(stdout, hostURL("https", address, port, path))
	}
	fmt.Fprintln(stdout)
	fingerprint := strings.Fields(store.FingerprintText())
	fmt.Fprintf(stdout, "Loka's certificate fingerprint (SHA-256):\n%s\n%s\n",
		strings.Join(fingerprint[:16], " "), strings.Join(fingerprint[16:], " "))
	for _, problem := range store.AddressProblems(addresses) {
		fmt.Fprintln(stdout, problem)
	}
}

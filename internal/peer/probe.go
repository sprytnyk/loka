package peer

import (
	"context"
	"crypto/tls"
	"net"
	"strconv"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/trust"
)

func Probe(ctx context.Context, store *trust.Store, device network.Peer) (reached, known bool) {
	var standing trust.Standing
	var shown string
	config := store.ClientConfig(func(shownID, fingerprint string) error {
		shown = shownID
		var err error
		standing, _, err = store.Check(shownID, fingerprint)
		return err
	})
	dialer := &tls.Dialer{NetDialer: &net.Dialer{Timeout: 2 * time.Second}, Config: config}
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(device.Host, strconv.Itoa(device.Port)))
	if err != nil {
		return false, false
	}
	conn.Close()
	return true, shown == device.ID && standing == trust.Known
}

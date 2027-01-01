package peer

import (
	"cmp"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strconv"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/trust"
)

type Client struct {
	http     *http.Client
	base     string
	host     string
	port     int
	receiver *pinned
}

func NewClient(store *trust.Store, target network.Peer, fingerprint string) *Client {
	receiver := &pinned{store: store, want: target.ID, wantFingerprint: fingerprint}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.TLSClientConfig = store.ClientConfig(receiver.check)
	client := &http.Client{Transport: transport, CheckRedirect: func(*http.Request, []*http.Request) error {
		return http.ErrUseLastResponse
	}}
	return &Client{
		http:     client,
		base:     "https://" + net.JoinHostPort(target.Host, strconv.Itoa(target.Port)) + "/peer/",
		host:     target.Host,
		port:     target.Port,
		receiver: receiver,
	}
}

func (c *Client) Close() {
	c.http.CloseIdleConnections()
}

func (c *Client) Receiver(name string) (trust.Device, bool) {
	device, isNew := c.receiver.snapshot()
	device.Name = cmp.Or(network.Truncate(name, 255), c.host)
	device.Host, device.Port = c.host, c.port
	return device, isNew
}

func (c *Client) Offer(ctx context.Context, offer Offer) (OfferReply, error) {
	var reply OfferReply
	err := Call(ctx, c.http, http.MethodPost, c.base+"offer", "", offer, &reply)
	return reply, err
}

func OffersUnavailable(err error) bool {
	status, ok := errors.AsType[*statusError](err)
	return ok && (status.code == http.StatusNotFound || status.code == http.StatusMethodNotAllowed)
}

func InvalidOffer(err error) bool {
	status, ok := errors.AsType[*statusError](err)
	return ok && status.code == http.StatusBadRequest && status.text == ErrInvalidOffer.Error()
}

func (c *Client) Reveal(ctx context.Context, offer OfferReply, reveal RevealRequest) error {
	return Call(ctx, c.http, http.MethodPost, c.base+"reveal/"+offer.ID, offer.Secret, reveal, nil)
}

func (c *Client) Status(ctx context.Context, offer OfferReply) (StatusReply, error) {
	var reply StatusReply
	err := Call(ctx, c.http, http.MethodGet, c.base+"status/"+offer.ID, offer.Secret, nil, &reply)
	return reply, err
}

func (c *Client) Cancel(offer OfferReply) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	Call(ctx, c.http, http.MethodPost, c.base+"cancel/"+offer.ID, offer.Secret, nil, nil)
}

func (c *Client) Upload(ctx context.Context, offer OfferReply, write func(context.Context, io.Writer) error) error {
	return Upload(ctx, c.http, c.base+"upload/"+offer.ID, offer.Secret, write)
}

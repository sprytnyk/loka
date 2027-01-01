package service

import (
	"context"
	"errors"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/peer"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

// SendTo offers entries to the device at host and port, waits for it to
// accept, then streams them, all over TLS. It returns why the transfer
// ended, if not complete. The receiver is remembered once it accepts.
// While it waits, t shows the pairing code, which the receiver shows too.
func SendTo(t *transfer.Transfer, entries []transfer.Entry, store *trust.Store, from string, target network.Peer) error {
	return send(t, entries, store, from, peer.NewClient(store, target, ""))
}

func send(t *transfer.Transfer, entries []transfer.Entry, store *trust.Store, from string, client *peer.Client) error {
	defer client.Close()
	nonce := trust.Nonce()
	offer := peer.Offer{
		Name:       from,
		Kind:       t.Kind,
		Items:      t.Items[:min(len(t.Items), transfer.MaxOfferItems)],
		Size:       t.Size,
		Commitment: trust.Commit(nonce),
	}
	reply, err := client.Offer(t.Context(), offer)
	if err != nil {
		if t.Kind == transfer.Text && peer.InvalidOffer(err) {
			return ErrOldReceiver
		}
		if peer.OffersUnavailable(err) {
			device, _ := client.Receiver("")
			return &noOffersError{err, device.Fingerprint}
		}
		return err
	}
	device, newReceiver := client.Receiver(reply.Name)
	if newReceiver {
		t.MarkNewDevice()
	}
	tellReceiver := sync.OnceFunc(func() { client.Cancel(reply) })
	// Tell the receiver when this side cancels, before dropping the stream,
	// so it shows the transfer as cancelled rather than failed.
	uploadCtx, stopUpload := context.WithCancel(context.Background())
	defer stopUpload()
	stop := context.AfterFunc(t.Context(), func() {
		tellReceiver()
		stopUpload()
	})
	defer stop()

	if !t.Pair(trust.Code(store.Fingerprint(), device.Fingerprint, nonce, reply.Nonce)) {
		tellReceiver()
		return context.Canceled
	}
	reveal := peer.RevealRequest{Nonce: nonce, ReceiverKnown: t.Kind == transfer.Text && !newReceiver}
	if err := client.Reveal(t.Context(), reply, reveal); err != nil {
		tellReceiver()
		return err
	}
	if err := waitForAnswer(t.Context(), client, reply); err != nil {
		tellReceiver()
		return err
	}
	// Remembering is a convenience: a failure only means the receiver
	// counts as new next time.
	store.Remember(device)
	if !t.Move(transfer.Sending, transfer.Waiting) {
		tellReceiver()
		return context.Canceled
	}
	return streamUpload(uploadCtx, stopUpload, client, reply, t, entries)
}

func streamUpload(ctx context.Context, cancel context.CancelFunc, client *peer.Client, reply peer.OfferReply, t *transfer.Transfer, entries []transfer.Entry) error {
	// Nothing tells the sender when the receiver went away without a
	// word, such as when its lid closed, so a transfer that stops moving
	// counts as interrupted.
	var stalled atomic.Bool
	stopWatch := t.WatchStall(func() {
		stalled.Store(true)
		cancel()
	})
	defer stopWatch()
	write := func(ctx context.Context, w io.Writer) error {
		if t.Kind != transfer.Text {
			return transfer.WriteTar(ctx, w, entries, &t.Done)
		}
		n, err := io.WriteString(w, t.Text())
		t.Done.Add(int64(n))
		return err
	}
	err := client.Upload(ctx, reply, write)
	if err != nil && stalled.Load() {
		return transfer.ErrInterrupted
	}
	return err
}

// waitForAnswer polls the receiver until it accepts or turns the transfer
// down.
func waitForAnswer(ctx context.Context, client *peer.Client, offer peer.OfferReply) error {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	for {
		reply, err := client.Status(ctx, offer)
		if err != nil {
			return err
		}
		switch reply.Status {
		case transfer.Accepted:
			return nil
		case transfer.Waiting:
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-ticker.C:
			}
		default:
			if reply.Error != "" {
				return errors.New(network.Truncate(reply.Error, 255))
			}
			return peer.ErrDeclined
		}
	}
}

// noOffersError is a device that answered but takes no transfers at that
// port, such as loka share on the port where its loka receive was before.
// The offer created nothing there, so the sender can safely offer it
// elsewhere.
type noOffersError struct {
	error
	fingerprint string // of the certificate the device showed
}

func (e *noOffersError) Unwrap() error { return e.error }

// ErrOldReceiver is what a Loka from before text answers to text.
var ErrOldReceiver = errors.New("The receiver's Loka can't receive text. Update it there")

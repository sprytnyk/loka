package transfer

import (
	"context"
	"errors"
	"io"
	"net"
	"sync"
	"time"
)

// WatchStall calls stalled once if done stays the same for StallTimeout.
// The returned stop ends the watch.
func (t *Transfer) WatchStall(stalled func()) (stop func()) {
	timeout, quit := t.StallTimeout, make(chan struct{})
	go func() {
		ticker := time.NewTicker(timeout / 10)
		defer ticker.Stop()
		last, since := t.Done.Load(), time.Now()
		for {
			select {
			case <-quit:
				return
			case now := <-ticker.C:
				if n := t.Done.Load(); n != last {
					last, since = n, now
				} else if now.Sub(since) >= timeout {
					stalled()
					return
				}
			}
		}
	}()
	return sync.OnceFunc(func() { close(quit) })
}

// ErrInterrupted means the connection ended in the middle of a transfer.
var ErrInterrupted = errors.New("The connection was interrupted")

// transferError keeps a cancelled context as the reason, since reads after a
// cancel fail in ways that hide it. A stream cut short or a connection
// reset reads as interrupted, rather than as socket details.
func transferError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if Interrupted(err) {
		return ErrInterrupted
	}
	return err
}

// Interrupted reports whether err comes from a connection that broke
// after it was made: cut short, reset, or closed.
func Interrupted(err error) bool {
	if opErr, ok := errors.AsType[*net.OpError](err); ok && opErr.Op != "dial" {
		return true
	}
	return errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, net.ErrClosed)
}

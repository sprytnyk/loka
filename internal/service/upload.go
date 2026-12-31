package service

import (
	"errors"
	"io"
	"sync/atomic"
	"unicode/utf8"

	"github.com/sprytnyk/loka/internal/transfer"
)

var ErrReceiverCancelled = errors.New("The receiver cancelled the transfer")
var errTextMismatch = errors.New("The text didn't match what the sender offered")

func Receive(t *transfer.Transfer, body io.Reader, interrupt func()) error {
	if t.Kind == transfer.Text {
		return receiveText(t, body)
	}
	var stalled atomic.Bool
	stop := t.WatchStall(func() {
		stalled.Store(true)
		interrupt()
	})
	defer stop()
	names, err := transfer.Receive(t.Context(), body, t.Destination(), t.Size, len(t.Items), &t.Done, transfer.LocalName)
	if err == nil {
		t.SetSavedItems(names)
	} else if stalled.Load() {
		err = transfer.ErrInterrupted
	}
	return finishUpload(t, err)
}

func receiveText(t *transfer.Transfer, body io.Reader) error {
	data, err := io.ReadAll(io.LimitReader(body, t.Size+1))
	t.Done.Store(min(int64(len(data)), t.Size))
	switch {
	case err != nil:
		return finishUpload(t, transfer.ErrInterrupted)
	case int64(len(data)) != t.Size || !utf8.Valid(data):
		return finishUpload(t, errTextMismatch)
	case !t.ReceiveText(string(data)):
		return ErrReceiverCancelled
	default:
		return nil
	}
}

func finishUpload(t *transfer.Transfer, err error) error {
	t.Finish(err)
	if t.Context().Err() != nil {
		return ErrReceiverCancelled
	}
	return err
}

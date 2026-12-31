package service

import (
	"errors"

	"github.com/sprytnyk/loka/internal/transfer"
)

var ErrTextTooLong = errors.New("The text is longer than 1 MB. Send it as a file instead")

type Payload struct {
	Entries []transfer.Entry
	items   []string
	size    int64
	text    string
}

func Prepare(paths []string, text string) (Payload, error) {
	if len(text) > transfer.MaxText {
		return Payload{}, ErrTextTooLong
	}
	if text != "" {
		return Payload{text: text}, nil
	}
	entries, items, size, err := transfer.Collect(paths)
	return Payload{Entries: entries, items: items, size: size}, err
}

func (p Payload) Transfer(name string) *transfer.Transfer {
	if p.text != "" {
		return transfer.NewText(transfer.Outgoing, name, p.text, transfer.Pairing)
	}
	return transfer.New(transfer.Outgoing, name, p.items, p.size, transfer.Pairing)
}

func Share(paths []string, text string) (*transfer.Transfer, error) {
	switch {
	case len(text) > transfer.MaxText:
		return nil, ErrTextTooLong
	case text != "":
		return transfer.NewTextLink(text), nil
	default:
		return transfer.NewLink(paths)
	}
}

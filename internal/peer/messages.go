package peer

import (
	"errors"

	"github.com/sprytnyk/loka/internal/transfer"
)

type Offer struct {
	Name       string        `json:"name"`
	Kind       transfer.Kind `json:"kind,omitempty"`
	Items      []string      `json:"items"`
	Size       int64         `json:"size"`
	Commitment string        `json:"commitment,omitempty"`
	Token      string        `json:"token,omitempty"`
}

type OfferReply struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
	Name   string `json:"name"`
	Nonce  string `json:"nonce,omitempty"`
}

type RevealRequest struct {
	Nonce         string `json:"nonce"`
	ReceiverKnown bool   `json:"receiver_known,omitempty"`
}

type StatusReply struct {
	Status transfer.Status `json:"status"`
	Error  string          `json:"error,omitempty"`
}

var ErrInvalidOffer = errors.New("Invalid offer")
var ErrDeclined = errors.New("The receiver declined or cancelled")

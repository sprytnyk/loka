package service

import (
	"cmp"
	"sync"
	"sync/atomic"
	"time"

	"github.com/sprytnyk/loka/internal/network"
	"github.com/sprytnyk/loka/internal/repository"
	"github.com/sprytnyk/loka/internal/transfer"
	"github.com/sprytnyk/loka/internal/trust"
)

type Session struct {
	Transfers      repository.Transfers
	ReceiveToken   string
	AnswerTimeout  time.Duration
	PairingTimeout time.Duration

	Trust       *trust.Store
	Name        string
	destination atomic.Pointer[string]
	mu          sync.Mutex
	budgets     map[string]*pairingBudget
}

func NewSession(name string, store *trust.Store) *Session {
	return &Session{
		Trust:          store,
		Name:           name,
		ReceiveToken:   transfer.RandomToken(18),
		AnswerTimeout:  time.Minute,
		PairingTimeout: 10 * time.Second,
		budgets:        make(map[string]*pairingBudget),
	}
}

func (s *Session) Send(paths []string, text string, target network.Peer) (*transfer.Transfer, error) {
	payload, err := Prepare(paths, text)
	if err != nil {
		return nil, err
	}
	target.Port = cmp.Or(target.Port, network.DefaultPort)
	t := payload.Transfer(target.Host)
	s.Transfers.Add(t)
	go func() {
		t.Finish(SendTo(t, payload.Entries, s.Trust, s.Name, target))
	}()
	return t, nil
}

package service

import (
	"cmp"
	"context"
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
	stopped     bool
	active      sync.WaitGroup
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
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return nil, context.Canceled
	}
	t := payload.Transfer(target.Host)
	s.Transfers.Add(t)
	s.active.Go(func() {
		t.Finish(SendTo(t, payload.Entries, s.Trust, s.Name, target))
	})
	return t, nil
}

func (s *Session) AddLink(t *transfer.Transfer) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		t.Stop()
		return context.Canceled
	}
	s.Transfers.Add(t)
	return nil
}

func (s *Session) BeginUpload(t *transfer.Transfer) func() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped || !t.Move(transfer.Receiving, transfer.Accepted) {
		return nil
	}
	s.active.Add(1)
	return s.active.Done
}

func (s *Session) Stop() {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.stopped {
		return
	}
	s.stopped = true
	for _, t := range s.Transfers.All() {
		t.Stop()
	}
}

func (s *Session) Wait() {
	s.active.Wait()
}

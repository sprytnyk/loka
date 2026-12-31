package repository

import (
	"slices"
	"sync"

	"github.com/sprytnyk/loka/internal/transfer"
)

const MaxEnded = 100

// Transfers hold the transfers still under way and the latest that ended.
// Its lock guards only the lookup tables, never a transfer's own state.
type Transfers struct {
	mu      sync.Mutex
	ordered []*transfer.Transfer
	byID    map[string]*transfer.Transfer
	byToken map[string]*transfer.Transfer
}

// Add records a new transfer.
func (r *Transfers) Add(t *transfer.Transfer) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.byID == nil {
		r.byID = map[string]*transfer.Transfer{}
		r.byToken = map[string]*transfer.Transfer{}
	}
	r.ordered = append(r.ordered, t)
	r.byID[t.ID] = t
	if t.Token != "" {
		r.byToken[t.Token] = t
	}
	if len(r.ordered) <= MaxEnded {
		return
	}
	ended := 0
	for _, item := range r.ordered {
		if droppable(item) {
			ended++
		}
	}
	if ended > MaxEnded {
		r.removeEnded(ended - MaxEnded)
	}
}

// droppable reports whether a transfer has ended and holds no text
// waiting to be read.
func droppable(t *transfer.Transfer) bool {
	return t.Status().Final() && !t.Unread()
}

// Get returns the transfer with this ID, or nil.
func (r *Transfers) Get(id string) *transfer.Transfer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byID[id]
}

// Link returns the download link with this token, or nil.
func (r *Transfers) Link(token string) *transfer.Transfer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.byToken[token]
}

// All returns every transfer, oldest first.
func (r *Transfers) All() []*transfer.Transfer {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Clone(r.ordered)
}

// ClearEnded removes finished transfers that hold no unread text.
func (r *Transfers) ClearEnded() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.removeEnded(len(r.ordered))
}

func (r *Transfers) removeEnded(n int) {
	r.ordered = slices.DeleteFunc(r.ordered, func(t *transfer.Transfer) bool {
		if n == 0 || !droppable(t) {
			return false
		}
		n--
		delete(r.byID, t.ID)
		if t.Token != "" {
			delete(r.byToken, t.Token)
		}
		return true
	})
}

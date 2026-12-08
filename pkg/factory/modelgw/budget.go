package modelgw

import (
	"context"
	"fmt"
	"math"
	"sync"
)

// Unlimited is a budget limit with no ceiling.
const Unlimited int64 = -1

// Budget is one budget in weighted tokens. Scope names its level (job, hire,
// mission, project, team) for error messages.
type Budget struct {
	ID       string `json:"id" yaml:"id"`
	Scope    string `json:"scope" yaml:"scope"`
	Limit    int64  `json:"limit_total_tokens" yaml:"limit_total_tokens"` // Unlimited for no ceiling
	Used     int64  `json:"used_total_tokens" yaml:"used_total_tokens"`
	Reserved int64  `json:"reserved_tokens" yaml:"reserved_tokens"`
}

// Reservation is a pending charge on every budget of a chain.
type Reservation struct {
	ID     string
	Chain  []string
	Amount int64
	// Remaining is the smallest room left across the chain after the
	// reservation (Unlimited when no budget has a ceiling).
	Remaining int64
}

// BudgetExhaustedError is the refusal of a call because a budget in the
// chain has no room for its reservation. The server answers it with 403 and
// problem code budget_exhausted.
type BudgetExhaustedError struct {
	BudgetID  string
	Scope     string
	Limit     int64
	Used      int64
	Reserved  int64
	Requested int64
}

func (e *BudgetExhaustedError) Error() string {
	return fmt.Sprintf("the %s budget %s is spent (%d of %d weighted tokens used, %d reserved, %d requested)",
		e.Scope, e.BudgetID, e.Used, e.Limit, e.Reserved, e.Requested)
}

// UnknownBudgetError is a chain that names a budget the store does not have.
type UnknownBudgetError struct{ BudgetID string }

func (e *UnknownBudgetError) Error() string { return "unknown budget " + e.BudgetID }

// BudgetStore is the ledger. Reserve must be all-or-nothing across the
// chain (one transaction in a database-backed store, so enforcement holds
// across gateway replicas).
type BudgetStore interface {
	Reserve(ctx context.Context, chain []string, amount int64) (*Reservation, error)
	// Settle moves the reservation out of reserved and adds used (weighted)
	// to every budget of the chain. Used may exceed the limit; the next
	// reservation is then refused.
	Settle(ctx context.Context, r *Reservation, used int64) error
	// Release drops a reservation without charging (refused or failed calls).
	Release(ctx context.Context, r *Reservation) error
}

// MemoryBudgets is an in-memory BudgetStore.
type MemoryBudgets struct {
	mu      sync.Mutex
	budgets map[string]*Budget
	open    map[string]bool
}

// NewMemoryBudgets returns a store holding the given budgets.
func NewMemoryBudgets(bs ...Budget) *MemoryBudgets {
	m := &MemoryBudgets{budgets: map[string]*Budget{}, open: map[string]bool{}}
	for _, b := range bs {
		m.Set(b)
	}
	return m
}

// Set adds or replaces a budget.
func (m *MemoryBudgets) Set(b Budget) {
	m.mu.Lock()
	defer m.mu.Unlock()
	cp := b
	m.budgets[b.ID] = &cp
}

// Get returns a budget's current state.
func (m *MemoryBudgets) Get(id string) (Budget, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	b, ok := m.budgets[id]
	if !ok {
		return Budget{}, false
	}
	return *b, true
}

func (m *MemoryBudgets) Reserve(ctx context.Context, chain []string, amount int64) (*Reservation, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	remaining := int64(math.MaxInt64)
	for _, id := range chain {
		b, ok := m.budgets[id]
		if !ok {
			return nil, &UnknownBudgetError{id}
		}
		if b.Limit == Unlimited {
			continue
		}
		if b.Used+b.Reserved+amount > b.Limit {
			return nil, &BudgetExhaustedError{BudgetID: b.ID, Scope: b.Scope, Limit: b.Limit, Used: b.Used, Reserved: b.Reserved, Requested: amount}
		}
		remaining = min(remaining, b.Limit-b.Used-b.Reserved-amount)
	}
	for _, id := range chain {
		m.budgets[id].Reserved += amount
	}
	if remaining == math.MaxInt64 {
		remaining = Unlimited
	}
	r := &Reservation{ID: randomID(8), Chain: append([]string(nil), chain...), Amount: amount, Remaining: remaining}
	m.open[r.ID] = true
	return r, nil
}

func (m *MemoryBudgets) finish(r *Reservation, used int64) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if r == nil || !m.open[r.ID] {
		return nil // settled already: settling twice must not double-charge
	}
	delete(m.open, r.ID)
	for _, id := range r.Chain {
		if b, ok := m.budgets[id]; ok {
			b.Reserved = max(0, b.Reserved-r.Amount)
			b.Used += used
		}
	}
	return nil
}

func (m *MemoryBudgets) Settle(ctx context.Context, r *Reservation, used int64) error {
	return m.finish(r, used)
}

func (m *MemoryBudgets) Release(ctx context.Context, r *Reservation) error {
	return m.finish(r, 0)
}

package api

import (
	"net/http"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/ai"
	"github.com/nuulab/goflow/pkg/core"
)

type budgetKey struct{}
type usageBudget struct {
	mu     sync.Mutex
	grant  Grant
	day    string
	tokens int64
	busy   bool
}

func (b *usageBudget) over() bool {
	g := b.grant
	return g.TokensPerDay > 0 && b.tokens >= g.TokensPerDay || g.USDPerDay > 0 && (g.USDPerK <= 0 || float64(b.tokens)*g.USDPerK/1000 >= g.USDPerDay)
}
func (b *usageBudget) begin() bool {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.busy {
		return false
	}
	if today := time.Now().UTC().Format(time.DateOnly); today != b.day {
		b.day = today
		b.tokens = 0
	}
	if b.over() {
		return false
	}
	b.busy = true
	return true
}
func (b *usageBudget) end() { b.mu.Lock(); b.busy = false; b.mu.Unlock() }
func charge(r *http.Request, u core.Usage) {
	budgets, _ := r.Context().Value(budgetKey{}).([]*usageBudget)
	for _, b := range budgets {
		b.mu.Lock()
		b.tokens += int64(max(0, u.TotalTokens, u.InputTokens+u.OutputTokens))
		b.mu.Unlock()
	}
}
func budgetStop(r *http.Request, req *aiGenerateAPIRequest) []ai.StopCondition {
	budgets, ok := r.Context().Value(budgetKey{}).([]*usageBudget)
	if !ok {
		return nil
	}
	limit := req.MaxSteps
	if limit == 0 {
		limit = 1
		if len(req.ToolNames) > 0 {
			limit = ai.DefaultMaxToolSteps
		}
	}
	return []ai.StopCondition{ai.StepCountIs(limit), func([]ai.StepResult) bool {
		for _, b := range budgets {
			b.mu.Lock()
			over := b.over()
			b.mu.Unlock()
			if over {
				return true
			}
		}
		return false
	}}
}

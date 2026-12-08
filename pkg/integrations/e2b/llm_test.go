package e2b

import (
	"context"
	"sync"

	"github.com/nuulab/goflow/pkg/core"
)

type oneShotLLM struct {
	mu        sync.Mutex
	responses []string
}

func (m *oneShotLLM) Generate(ctx context.Context, p string, o ...core.Option) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.responses) == 0 {
		return `{"action":"final_answer","action_input":"done"}`, nil
	}
	r := m.responses[0]
	m.responses = m.responses[1:]
	return r, nil
}
func (m *oneShotLLM) GenerateChat(ctx context.Context, msgs []core.Message, o ...core.Option) (string, error) {
	return m.Generate(ctx, "")
}
func (m *oneShotLLM) Stream(ctx context.Context, p string, o ...core.Option) (<-chan string, error) {
	ch := make(chan string)
	close(ch)
	return ch, nil
}
func (m *oneShotLLM) StreamChat(ctx context.Context, msgs []core.Message, o ...core.Option) (<-chan string, error) {
	return m.Stream(ctx, "")
}

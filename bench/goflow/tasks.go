package main

import (
	"context"
	"encoding/json"
	"fmt"
	"runtime"
	"sync/atomic"
	"time"

	"github.com/nuulab/goflow/pkg/ai"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/tools"
	"github.com/nuulab/goflow/pkg/workflow"
)

const (
	agentToolCalls = 10
	fanoutCalls    = 100
	slowToolDelay  = 10 * time.Millisecond
	workflowSteps  = 10
	queueJobs      = 10_000
)

// mockModel is a deterministic, zero-latency core.ToolLLM. Like the mocks of
// the other runners, it decides its reply from the conversation it receives:
// it counts the tool results it already holds.
type mockModel struct {
	// toolCalls returns the tool calls for a turn given the number of tool
	// results in the conversation, or nil to answer with final text.
	toolCalls func(results int) []core.ToolCall
	final     string
}

func (m *mockModel) GenerateWithTools(_ context.Context, req core.ModelRequest) (*core.ModelResponse, error) {
	n := 0
	for _, msg := range req.Messages {
		if msg.Role == core.RoleTool {
			n++
		}
	}
	usage := core.Usage{InputTokens: 1, OutputTokens: 1, TotalTokens: 2}
	if calls := m.toolCalls(n); len(calls) > 0 {
		return &core.ModelResponse{ToolCalls: calls, FinishReason: "tool_calls", Usage: usage}, nil
	}
	return &core.ModelResponse{Text: m.final, FinishReason: "stop", Usage: usage}, nil
}

func (m *mockModel) Generate(context.Context, string, ...core.Option) (string, error) {
	return m.final, nil
}
func (m *mockModel) GenerateChat(context.Context, []core.Message, ...core.Option) (string, error) {
	return m.final, nil
}
func (m *mockModel) Stream(context.Context, string, ...core.Option) (<-chan string, error) {
	return nil, fmt.Errorf("not used")
}
func (m *mockModel) StreamChat(context.Context, []core.Message, ...core.Option) (<-chan string, error) {
	return nil, fmt.Errorf("not used")
}

func call(i int) core.ToolCall {
	return core.ToolCall{ID: fmt.Sprintf("call_%d", i), Name: "echo", Arguments: json.RawMessage(fmt.Sprintf(`{"i":%d}`, i))}
}

var loopModel = &mockModel{final: "done", toolCalls: func(n int) []core.ToolCall {
	if n >= agentToolCalls {
		return nil
	}
	return []core.ToolCall{call(n)}
}}

var fanoutModel = &mockModel{final: "joined", toolCalls: func(n int) []core.ToolCall {
	if n > 0 {
		return nil
	}
	calls := make([]core.ToolCall, fanoutCalls)
	for i := range calls {
		calls[i] = call(i)
	}
	return calls
}}

type echoIn struct {
	I int `json:"i" description:"index"`
}

func echoRegistry(delay time.Duration) *tools.Registry {
	reg := tools.NewRegistry()
	_ = reg.Register(tools.NewTool("echo", "Echo the input index", func(ctx context.Context, in echoIn) (string, error) {
		if delay > 0 {
			t := time.NewTimer(delay)
			defer t.Stop()
			select {
			case <-t.C:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return fmt.Sprintf("ok %d", in.I), nil
	}))
	return reg
}

var (
	fastTools = echoRegistry(0)
	slowTools = echoRegistry(slowToolDelay)
)

// agentLoop: one prompt, 10 model turns that each call one tool, then a
// final answer (11 model calls, 10 tool executions).
func agentLoop(ctx context.Context) error {
	res, err := ai.GenerateText(ctx, ai.GenerateTextRequest{
		Model:    loopModel,
		Prompt:   "run",
		Tools:    fastTools,
		MaxSteps: agentToolCalls + 2,
	})
	if err != nil {
		return err
	}
	if res.Text != "done" || len(res.Steps) != agentToolCalls+1 {
		return fmt.Errorf("agent_loop: bad result (%d steps)", len(res.Steps))
	}
	return nil
}

// fanout: one model turn returns 100 tool calls, the framework executes them
// and joins the results, then the model answers.
func fanout(ctx context.Context, reg *tools.Registry) error {
	res, err := ai.GenerateText(ctx, ai.GenerateTextRequest{
		// Match the other harnesses (Promise.all / asyncio.gather): all calls in flight at once.
		ToolConcurrency: fanoutCalls,
		Model:           fanoutModel,
		Prompt:          "run",
		Tools:           reg,
		MaxSteps:        3,
	})
	if err != nil {
		return err
	}
	if res.Text != "joined" || len(res.Steps[0].ToolResults) != fanoutCalls {
		return fmt.Errorf("fanout: bad result")
	}
	return nil
}

// pipeline: a 10-step sequential workflow, each step increments a counter
// in workflow state. No persistence (in-memory run).
var (
	wfEngine   = workflow.NewEngine(nil)
	wfPipeline = buildPipeline()
)

func buildPipeline() *workflow.Workflow {
	b := workflow.New("bench-pipeline")
	for i := 0; i < workflowSteps; i++ {
		b.Add(workflow.Action(fmt.Sprintf("step-%d", i), func(_ context.Context, s *workflow.State) (any, error) {
			v, _ := s.Get("n")
			n, _ := v.(int)
			s.Set("n", n+1)
			return n + 1, nil
		}))
	}
	return b.Build()
}

func pipeline(ctx context.Context) error {
	st, err := wfEngine.Execute(ctx, wfPipeline, map[string]any{"n": 0})
	if err != nil {
		return err
	}
	if v, _ := st.Get("n"); v != workflowSteps {
		return fmt.Errorf("workflow: bad result %v", v)
	}
	return nil
}

// queueThroughput enqueues 10k no-op jobs on the in-memory queue and drains
// them with GOMAXPROCS workers. Returns jobs/second.
func queueThroughput(ctx context.Context) (float64, time.Duration, error) {
	q := queue.NewMemoryQueue(queue.DefaultConfig())
	defer q.Close()
	w := queue.NewWorker(q)
	var done atomic.Int64
	finished := make(chan struct{})
	w.Handle("noop", func(context.Context, *queue.Job) error {
		if done.Add(1) == queueJobs {
			close(finished)
		}
		return nil
	})
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()

	start := time.Now()
	w.Start(ctx, runtime.GOMAXPROCS(0))
	for i := 0; i < queueJobs; i++ {
		job, err := queue.NewJob("noop", struct{}{})
		if err != nil {
			return 0, 0, err
		}
		if err := q.Enqueue(ctx, job); err != nil {
			return 0, 0, err
		}
	}
	select {
	case <-finished:
	case <-time.After(60 * time.Second):
		return 0, 0, fmt.Errorf("queue: timed out after %d jobs", done.Load())
	}
	elapsed := time.Since(start)
	w.Stop()
	return float64(queueJobs) / elapsed.Seconds(), elapsed, nil
}

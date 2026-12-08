// Command eino-bench measures CloudWeGo Eino's framework overhead with a mock
// ToolCallingChatModel (no network) and prints one JSON object on stdout.
// The tasks mirror ../goflow exactly. See ../README.md.
//
//	go build -o bin/eino-bench . && ./bin/eino-bench [-iters N] [-warmup N] [-coldstart]
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"runtime/debug"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/cloudwego/eino/components/model"
	"github.com/cloudwego/eino/components/tool"
	"github.com/cloudwego/eino/components/tool/utils"
	"github.com/cloudwego/eino/compose"
	"github.com/cloudwego/eino/flow/agent/react"
	"github.com/cloudwego/eino/schema"
)

const (
	agentToolCalls = 10
	fanoutCalls    = 100
	slowToolDelay  = 10 * time.Millisecond
	workflowSteps  = 10
)

// mockModel is a deterministic, zero-latency model.ToolCallingChatModel that
// decides its reply from the number of tool results in its input.
type mockModel struct {
	toolCalls func(results int) []schema.ToolCall
	final     string
}

func (m *mockModel) Generate(_ context.Context, input []*schema.Message, _ ...model.Option) (*schema.Message, error) {
	n := 0
	for _, msg := range input {
		if msg.Role == schema.Tool {
			n++
		}
	}
	if calls := m.toolCalls(n); len(calls) > 0 {
		return schema.AssistantMessage("", calls), nil
	}
	return schema.AssistantMessage(m.final, nil), nil
}

func (m *mockModel) Stream(ctx context.Context, input []*schema.Message, opts ...model.Option) (*schema.StreamReader[*schema.Message], error) {
	msg, err := m.Generate(ctx, input, opts...)
	if err != nil {
		return nil, err
	}
	return schema.StreamReaderFromArray([]*schema.Message{msg}), nil
}

func (m *mockModel) WithTools([]*schema.ToolInfo) (model.ToolCallingChatModel, error) { return m, nil }

func call(i int) schema.ToolCall {
	return schema.ToolCall{ID: fmt.Sprintf("call_%d", i), Type: "function", Function: schema.FunctionCall{Name: "echo", Arguments: fmt.Sprintf(`{"i":%d}`, i)}}
}

type echoIn struct {
	I int `json:"i" jsonschema:"description=index"`
}

func echoTool(delay time.Duration) tool.BaseTool {
	t, err := utils.InferTool("echo", "Echo the input index", func(ctx context.Context, in echoIn) (string, error) {
		if delay > 0 {
			tm := time.NewTimer(delay)
			defer tm.Stop()
			select {
			case <-tm.C:
			case <-ctx.Done():
				return "", ctx.Err()
			}
		}
		return fmt.Sprintf("ok %d", in.I), nil
	})
	if err != nil {
		panic(err)
	}
	return t
}

func newAgent(ctx context.Context, m *mockModel, t tool.BaseTool) *react.Agent {
	a, err := react.NewAgent(ctx, &react.AgentConfig{
		ToolCallingModel: m,
		ToolsConfig:      compose.ToolsNodeConfig{Tools: []tool.BaseTool{t}},
		MaxStep:          1000,
	})
	if err != nil {
		panic(err)
	}
	return a
}

var (
	loopModel = &mockModel{final: "done", toolCalls: func(n int) []schema.ToolCall {
		if n >= agentToolCalls {
			return nil
		}
		return []schema.ToolCall{call(n)}
	}}
	fanoutModel = &mockModel{final: "joined", toolCalls: func(n int) []schema.ToolCall {
		if n > 0 {
			return nil
		}
		calls := make([]schema.ToolCall, fanoutCalls)
		for i := range calls {
			calls[i] = call(i)
		}
		return calls
	}}
)

func run(ctx context.Context, a *react.Agent, want string) error {
	out, err := a.Generate(ctx, []*schema.Message{schema.UserMessage("run")})
	if err != nil {
		return err
	}
	if out.Content != want {
		return fmt.Errorf("bad result %q", out.Content)
	}
	return nil
}

func buildPipeline(ctx context.Context) compose.Runnable[int, int] {
	c := compose.NewChain[int, int]()
	for i := 0; i < workflowSteps; i++ {
		c.AppendLambda(compose.InvokableLambda(func(_ context.Context, n int) (int, error) { return n + 1, nil }))
	}
	r, err := c.Compile(ctx)
	if err != nil {
		panic(err)
	}
	return r
}

type stats struct {
	Unit   string  `json:"unit"`
	N      int     `json:"n"`
	Median float64 `json:"median"`
	P95    float64 `json:"p95"`
	Mean   float64 `json:"mean"`
	Min    float64 `json:"min"`
	Max    float64 `json:"max"`
}

func summarize(samples []float64) stats {
	sort.Float64s(samples)
	q := func(p float64) float64 {
		i := int(p * float64(len(samples)))
		if i >= len(samples) {
			i = len(samples) - 1
		}
		return samples[i]
	}
	var sum float64
	for _, s := range samples {
		sum += s
	}
	return stats{Unit: "us", N: len(samples), Median: q(0.5), P95: q(0.95), Mean: sum / float64(len(samples)), Min: samples[0], Max: samples[len(samples)-1]}
}

func measure(ctx context.Context, fn func(context.Context) error, iters, warmup int) (stats, error) {
	for i := 0; i < warmup; i++ {
		if err := fn(ctx); err != nil {
			return stats{}, err
		}
	}
	out := make([]float64, 0, iters)
	for i := 0; i < iters; i++ {
		t0 := time.Now()
		if err := fn(ctx); err != nil {
			return stats{}, err
		}
		out = append(out, float64(time.Since(t0).Nanoseconds())/1e3)
	}
	return summarize(out), nil
}

func rssKB() int64 {
	out, err := exec.Command("ps", "-o", "rss=", "-p", strconv.Itoa(os.Getpid())).Output()
	if err != nil {
		return -1
	}
	n, _ := strconv.ParseInt(strings.TrimSpace(string(out)), 10, 64)
	return n
}

func peakRSSKB() int64 {
	var ru syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &ru); err != nil {
		return -1
	}
	if runtime.GOOS == "darwin" {
		return ru.Maxrss / 1024
	}
	return ru.Maxrss
}

func einoVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "github.com/cloudwego/eino" {
				return d.Version
			}
		}
	}
	return "unknown"
}

func main() {
	iters := flag.Int("iters", 200, "measured iterations per task")
	warmup := flag.Int("warmup", 50, "warm-up iterations per task")
	cold := flag.Bool("coldstart", false, "run one agent loop and exit (cold-start probe)")
	flag.Parse()

	ctx := context.Background()
	meta := map[string]any{"framework": "eino", "name": "Eino (CloudWeGo)", "version": einoVersion(), "runtime": runtime.Version()}
	enc := json.NewEncoder(os.Stdout)

	loopAgent := newAgent(ctx, loopModel, echoTool(0))
	agentLoop := func(c context.Context) error { return run(c, loopAgent, "done") }

	if *cold {
		if err := agentLoop(ctx); err != nil {
			fail(err)
		}
		meta["coldstart"] = true
		_ = enc.Encode(meta)
		return
	}

	fanAgent := newAgent(ctx, fanoutModel, echoTool(0))
	fanSlowAgent := newAgent(ctx, fanoutModel, echoTool(slowToolDelay))
	pipe := buildPipeline(ctx)

	tasks := map[string]any{}
	do := func(name string, fn func(context.Context) error, it, wu int) {
		s, err := measure(ctx, fn, it, wu)
		if err != nil {
			fail(fmt.Errorf("%s: %w", name, err))
		}
		tasks[name] = s
	}
	do("agent_loop", agentLoop, *iters, *warmup)
	rssAfterWarmup := rssKB()
	do("fanout_0ms", func(c context.Context) error { return run(c, fanAgent, "joined") }, *iters, *warmup)
	do("fanout_10ms", func(c context.Context) error { return run(c, fanSlowAgent, "joined") }, max(5, *iters/20), 1)
	do("workflow", func(c context.Context) error {
		n, err := pipe.Invoke(c, 0)
		if err == nil && n != workflowSteps {
			err = fmt.Errorf("workflow: bad result %d", n)
		}
		return err
	}, *iters, *warmup)
	tasks["queue"] = map[string]any{"skipped": "Eino has no job queue."}

	meta["tasks"] = tasks
	meta["memory"] = map[string]any{"rss_after_warmup_kb": rssAfterWarmup, "peak_rss_kb": peakRSSKB()}
	_ = enc.Encode(meta)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "eino-bench:", err)
	os.Exit(1)
}

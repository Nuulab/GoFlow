// Command langchaingo-bench measures langchaingo's agent-loop overhead with a
// mock llms.Model (no network) and prints one JSON object on stdout.
//
// Only the agent loop is comparable: langchaingo's agents.Executor runs one
// action per model turn (no parallel tool fan-out) and the library has no
// workflow engine or job queue. See ../README.md.
//
//	go build -o bin/langchaingo-bench . && ./bin/langchaingo-bench [-iters N] [-warmup N] [-coldstart]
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

	"github.com/tmc/langchaingo/agents"
	"github.com/tmc/langchaingo/chains"
	"github.com/tmc/langchaingo/llms"
	"github.com/tmc/langchaingo/tools"
)

const agentToolCalls = 10

// mockModel replies in the MRKL text format the OneShot agent parses. It
// counts the observations already in the prompt's scratchpad, the same rule
// the other runners' mocks apply to tool-result messages.
type mockModel struct{}

func (mockModel) GenerateContent(_ context.Context, msgs []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	var prompt strings.Builder
	for _, m := range msgs {
		for _, p := range m.Parts {
			if t, ok := p.(llms.TextContent); ok {
				prompt.WriteString(t.Text)
			}
		}
	}
	n := strings.Count(prompt.String(), "Observation: ok ")
	text := "Final Answer: done"
	if n < agentToolCalls {
		text = fmt.Sprintf("Thought: call the tool\nAction: echo\nAction Input: %d", n)
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: text, StopReason: "stop"}}}, nil
}

func (m mockModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	return llms.GenerateFromSinglePrompt(ctx, m, prompt, options...)
}

type echo struct{}

func (echo) Name() string        { return "echo" }
func (echo) Description() string { return "Echo the input index" }
func (echo) Call(_ context.Context, input string) (string, error) {
	return "ok " + strings.TrimSpace(input), nil
}

var executor = agents.NewExecutor(
	agents.NewOneShotAgent(mockModel{}, []tools.Tool{echo{}}),
	agents.WithMaxIterations(agentToolCalls+2),
)

func agentLoop(ctx context.Context) error {
	out, err := chains.Run(ctx, executor, "run")
	if err != nil {
		return err
	}
	if out != "done" {
		return fmt.Errorf("agent_loop: bad result %q", out)
	}
	return nil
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

func libVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "github.com/tmc/langchaingo" {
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
	meta := map[string]any{"framework": "langchaingo", "name": "langchaingo", "version": libVersion(), "runtime": runtime.Version()}
	enc := json.NewEncoder(os.Stdout)

	if *cold {
		if err := agentLoop(ctx); err != nil {
			fail(err)
		}
		meta["coldstart"] = true
		_ = enc.Encode(meta)
		return
	}

	s, err := measure(ctx, agentLoop, *iters, *warmup)
	if err != nil {
		fail(err)
	}
	rssAfterWarmup := rssKB()
	skip := "agents.Executor runs one action per model turn; there is no parallel tool fan-out primitive."
	meta["tasks"] = map[string]any{
		"agent_loop":  s,
		"fanout_0ms":  map[string]any{"skipped": skip},
		"fanout_10ms": map[string]any{"skipped": skip},
		"workflow":    map[string]any{"skipped": "langchaingo has no workflow engine (chains are not a durable/step workflow runtime)."},
		"queue":       map[string]any{"skipped": "langchaingo has no job queue."},
	}
	meta["memory"] = map[string]any{"rss_after_warmup_kb": rssAfterWarmup, "peak_rss_kb": peakRSSKB()}
	_ = enc.Encode(meta)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "langchaingo-bench:", err)
	os.Exit(1)
}

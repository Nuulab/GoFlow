// Command goflow-bench measures GoFlow's framework overhead with a mocked
// model (no network) and prints one JSON object on stdout. See ../README.md.
//
//	go build -o bin/goflow-bench . && ./bin/goflow-bench [-iters N] [-warmup N] [-coldstart]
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
)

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
		return ru.Maxrss / 1024 // bytes on macOS
	}
	return ru.Maxrss // KiB on Linux
}

func goflowVersion() string {
	if bi, ok := debug.ReadBuildInfo(); ok {
		for _, d := range bi.Deps {
			if d.Path == "github.com/nuulab/goflow" {
				if d.Replace != nil {
					return "working tree (replace ../..)"
				}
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
	meta := map[string]any{
		"framework": "goflow",
		"name":      "GoFlow",
		"version":   goflowVersion(),
		"runtime":   runtime.Version(),
	}
	enc := json.NewEncoder(os.Stdout)

	if *cold {
		if err := agentLoop(ctx); err != nil {
			fail(err)
		}
		meta["coldstart"] = true
		_ = enc.Encode(meta)
		return
	}

	tasks := map[string]any{}
	run := func(name string, fn func(context.Context) error, it, wu int) {
		s, err := measure(ctx, fn, it, wu)
		if err != nil {
			fail(fmt.Errorf("%s: %w", name, err))
		}
		tasks[name] = s
	}

	run("agent_loop", agentLoop, *iters, *warmup)
	rssAfterWarmup := rssKB()
	run("fanout_0ms", func(c context.Context) error { return fanout(c, fastTools) }, *iters, *warmup)
	run("fanout_10ms", func(c context.Context) error { return fanout(c, slowTools) }, max(5, *iters/20), 1)
	run("workflow", pipeline, *iters, *warmup)

	jobsPerSec, elapsed, err := queueThroughput(ctx)
	if err != nil {
		fail(err)
	}
	tasks["queue"] = map[string]any{
		"unit":        "jobs/s",
		"jobs":        queueJobs,
		"workers":     runtime.GOMAXPROCS(0),
		"jobs_per_s":  jobsPerSec,
		"elapsed_ms":  float64(elapsed.Microseconds()) / 1e3,
		"description": "in-memory queue.MemoryQueue + queue.Worker, no-op handler",
	}

	meta["tasks"] = tasks
	meta["memory"] = map[string]any{"rss_after_warmup_kb": rssAfterWarmup, "peak_rss_kb": peakRSSKB()}
	_ = enc.Encode(meta)
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "goflow-bench:", err)
	os.Exit(1)
}

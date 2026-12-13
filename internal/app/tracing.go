package app

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

// setupTracing installs the process-wide trace recorder:
//
//   - an in-memory store (served at /api/traces), restored from disk on start
//   - a rotating JSONL file under .goflow/traces/ (one file per process mode,
//     so separate api/worker/scheduler processes never share a file)
//   - an OTLP/HTTP exporter when OTEL_EXPORTER_OTLP_ENDPOINT is set
//
// GOFLOW_TRACING=off disables all of it. GOFLOW_TRACE_FILE and GOFLOW_TRACE_MAX
// (traces kept in memory, default 5000) override the defaults.
func (a *App) setupTracing() (*trace.MemoryStore, func()) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GOFLOW_TRACING"))) {
	case "off", "none", "disabled", "false", "0":
		return nil, func() {}
	}
	max, _ := strconv.Atoi(os.Getenv("GOFLOW_TRACE_MAX"))
	if max <= 0 {
		max = 5000
	}
	path := os.Getenv("GOFLOW_TRACE_FILE")
	if path == "" {
		name := "spans.jsonl"
		if m := strings.ToLower(string(a.Config.Mode)); m != "" && m != "all" && m != "api" {
			name = "spans-" + m + ".jsonl"
		}
		path = filepath.Join(".goflow", "traces", name)
	}

	store, err := trace.RestoreMemoryStore(path, max)
	if err != nil {
		a.log.Printf("⚠️  Trace history not restored: %v", err)
		store = trace.NewMemoryStore(max)
	}
	recorders := trace.Multi{store}
	if a.db != nil {
		sink := dbTrace{a}
		if err := sink.restore(store, max); err != nil {
			a.log.Printf("restore traces: %v", err)
		}
		recorders = append(recorders, sink)
	}
	var closers []func()

	if err := os.MkdirAll(filepath.Dir(path), 0o755); err == nil {
		if file, err := trace.NewFileRecorder(trace.FileRecorderOptions{Path: path}); err != nil {
			a.log.Printf("⚠️  Trace file disabled: %v", err)
		} else {
			recorders = append(recorders, file)
			closers = append(closers, func() { _ = file.Close() })
		}
	}
	if cfg, ok := trace.OTLPConfigFromEnv(); ok {
		if exp, err := trace.NewOTLPExporter(cfg); err != nil {
			a.log.Printf("⚠️  OTLP export disabled: %v", err)
		} else {
			var sink trace.Recorder = exp
			if rate, err := strconv.ParseFloat(os.Getenv("GOFLOW_TRACE_SAMPLE_RATE"), 64); err == nil && rate >= 0 && rate <= 1 {
				slow, _ := time.ParseDuration(os.Getenv("GOFLOW_TRACE_KEEP_SLOW"))
				sink = &trace.Sampled{Next: exp, Rate: rate, KeepErrors: on(os.Getenv("GOFLOW_TRACE_KEEP_ERRORS")), Slow: slow}
			}
			recorders = append(recorders, sink)
			closers = append(closers, func() { _ = exp.Shutdown(context.Background()) })
			a.log.Printf("📡 Exporting traces to %s", cfg.Endpoint)
		}
	}
	trace.SetRecorder(recorders)
	a.log.Printf("🔎 Tracing: enabled (%s, /api/traces)", path)
	return store, func() {
		trace.SetRecorder(nil)
		for _, c := range closers {
			c()
		}
	}
}

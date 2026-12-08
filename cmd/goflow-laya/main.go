// Command goflow-laya serves the Laya decision API (pkg/factory/laya):
// POST /v1/decide,
// POST /v1/decide/batch, GET /v1/catalogue, GET /v1/version, GET /healthz.
//
//	goflow-laya                                   # rules backend, starter catalogue, 127.0.0.1:7801
//	goflow-laya -catalogue factory/laya -spool /var/lib/goflow/laya/decisions.jsonl
//	goflow-laya -backend model -base-url http://127.0.0.1:11434/v1 -model qwen3:8b   # a local model (Ollama)
//	goflow-laya -backend model -model anthropic/claude-haiku-5-5                     # through pkg/gateway (provider keys from env)
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/factory/laya"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/llm/openai"
)

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "goflow-laya:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("goflow-laya", flag.ContinueOnError)
	addr := fs.String("addr", "127.0.0.1:7801", "listen address")
	catalogue := fs.String("catalogue", "", "catalogue directory (area files, or a dir with questions/); empty: the embedded starter catalogue")
	backend := fs.String("backend", "rules", "decision backend: rules or model")
	model := fs.String("model", "", "model backend: a pkg/gateway spec (provider/model), or the model name at -base-url")
	baseURL := fs.String("base-url", "", "model backend: an OpenAI-compatible endpoint (Ollama, llama.cpp, vLLM)")
	apiKeyEnv := fs.String("api-key-env", "LAYA_API_KEY", "environment variable with the key for -base-url (optional)")
	spool := fs.String("spool", "", "append every decision to this JSONL file")
	cacheSize := fs.Int("cache", 10000, "prediction cache entries (0: off)")
	cacheTTL := fs.Duration("cache-ttl", 24*time.Hour, "prediction cache lifetime")
	concurrency := fs.Int("concurrency", 2, "decide calls at once")
	queueWait := fs.Duration("queue-wait", 2*time.Second, "wait for a slot before answering busy")
	if err := fs.Parse(args); err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	cfg := laya.Config{Concurrency: *concurrency, QueueWait: *queueWait}
	if *catalogue != "" {
		c, err := laya.LoadDir(*catalogue, laya.DefaultStakes())
		if err != nil {
			return err
		}
		cfg.Catalogue = c
	}
	switch *backend {
	case "rules":
		cfg.Backend = laya.NewRulesBackend()
	case "model":
		if *model == "" {
			return errors.New("-backend model needs -model")
		}
		var llm core.ToolLLM
		if *baseURL != "" {
			key := os.Getenv(*apiKeyEnv)
			if key == "" {
				key = "local"
			}
			llm = openai.New(key, openai.WithBaseURL(*baseURL), openai.WithModel(*model))
		} else {
			llm = gateway.NewFromEnv().Model(*model)
		}
		cfg.Backend = &laya.ModelBackend{LLM: llm, Model: *model}
	default:
		return fmt.Errorf("unknown backend %q (rules, model)", *backend)
	}
	if *cacheSize > 0 {
		cfg.Cache = laya.NewCache(*cacheSize, *cacheTTL)
	}
	if *spool != "" {
		cfg.Log = laya.NewJSONLLog(*spool)
	}
	svc := laya.New(cfg)
	srv := &http.Server{Addr: *addr, Handler: svc.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logger.Info("goflow-laya listening", "addr", *addr, "runtime", cfg.Backend.Runtime(), "catalogue", svc.Catalogue().Version())
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

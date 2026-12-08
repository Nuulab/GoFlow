package app

import (
	"context"
	"os"
	"strings"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/memory"
	"github.com/nuulab/goflow/pkg/memory/memconfig"
)

// openMemory builds long-term memory from GOFLOW_MEMORY_* / MEM0_* env vars.
// The server defaults to the file store (.goflow/memory) so memories survive
// restarts; GOFLOW_MEMORY_BACKEND=off disables memory. Fact extraction uses the
// configured LLM (never the stub), and embeddings come from the gateway when a
// provider that can embed (OpenAI or Google) is registered.
func (a *App) openMemory() (memory.Memory, func() error, error) {
	switch strings.ToLower(strings.TrimSpace(os.Getenv("GOFLOW_MEMORY_BACKEND"))) {
	case "off", "none", "disabled", "false":
		return nil, func() error { return nil }, nil
	}
	opts, err := memconfig.FromEnv()
	if err != nil {
		return nil, nil, err
	}
	if opts.Store == "" && opts.Backend != "mem0" {
		opts.Store = "file"
	}
	if a.LLMProvider != "stub" {
		opts.LLM = a.LLM
	}
	opts.Embedder = a.embedder()
	return memconfig.Open(context.Background(), opts)
}

func (a *App) embedder() core.Embedder {
	if a.Gateway != nil {
		for _, p := range a.Gateway.Providers() {
			if p.Name == "openai" || p.Name == "google" {
				return a.Gateway.EmbeddingModel("")
			}
		}
	}
	if e, ok := a.LLM.(core.Embedder); ok && a.LLMProvider != "stub" {
		return e
	}
	return nil
}

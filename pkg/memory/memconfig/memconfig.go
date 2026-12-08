// Package memconfig builds a memory.Memory from configuration or environment
// variables, so servers and CLIs pick the backend and store without code.
//
//	GOFLOW_MEMORY_BACKEND     native (default) | mem0
//	GOFLOW_MEMORY_STORE       memory (default) | file | postgres
//	GOFLOW_MEMORY_DIR         file store directory (default ".goflow/memory")
//	GOFLOW_MEMORY_DATABASE_URL, falling back to DATABASE_URL (postgres store)
//	GOFLOW_MEMORY_TABLE       postgres table (default "goflow_memories")
//	GOFLOW_MEMORY_DIMENSIONS  embedding dimensions for the HNSW index (postgres)
//	MEM0_URL                  self-hosted Mem0 server (empty = Mem0 Platform)
//	MEM0_API_KEY              Mem0 API key
package memconfig

import (
	"context"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/memory"
	"github.com/nuulab/goflow/pkg/memory/mem0"
	"github.com/nuulab/goflow/pkg/memory/pgstore"
)

// Options selects and configures the backend.
type Options struct {
	Backend     string // "native" or "mem0"
	Store       string // "memory", "file" or "postgres" (native backend)
	Dir         string
	DatabaseURL string
	Table       string
	Dimensions  int
	Mem0URL     string
	Mem0APIKey  string

	// LLM and Embedder are used by the native engine (both optional).
	LLM      core.LLM
	Embedder core.Embedder
}

// FromEnv reads Options from the environment (LLM and Embedder unset).
func FromEnv() (Options, error) {
	o := Options{
		Backend:     strings.ToLower(os.Getenv("GOFLOW_MEMORY_BACKEND")),
		Store:       strings.ToLower(os.Getenv("GOFLOW_MEMORY_STORE")),
		Dir:         os.Getenv("GOFLOW_MEMORY_DIR"),
		DatabaseURL: os.Getenv("GOFLOW_MEMORY_DATABASE_URL"),
		Table:       os.Getenv("GOFLOW_MEMORY_TABLE"),
		Mem0URL:     os.Getenv("MEM0_URL"),
		Mem0APIKey:  os.Getenv("MEM0_API_KEY"),
	}
	if o.DatabaseURL == "" {
		o.DatabaseURL = os.Getenv("DATABASE_URL")
	}
	if v := os.Getenv("GOFLOW_MEMORY_DIMENSIONS"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return o, fmt.Errorf("memconfig: GOFLOW_MEMORY_DIMENSIONS must be a non-negative integer")
		}
		o.Dimensions = n
	}
	return o, nil
}

// Open builds the memory. The returned close function releases the store.
func Open(ctx context.Context, o Options) (memory.Memory, func() error, error) {
	noop := func() error { return nil }
	switch o.Backend {
	case "", "native":
	case "mem0":
		c, err := mem0.New(mem0.Config{BaseURL: o.Mem0URL, APIKey: o.Mem0APIKey})
		if err != nil {
			return nil, noop, err
		}
		return c, noop, nil
	default:
		return nil, noop, fmt.Errorf("memconfig: unknown backend %q (want native or mem0)", o.Backend)
	}

	var store memory.Store
	switch o.Store {
	case "", "memory", "inmemory":
		store = memory.NewInMemoryStore()
	case "file", "json":
		dir := o.Dir
		if dir == "" {
			dir = ".goflow/memory"
		}
		fs, err := memory.NewFileStore(dir)
		if err != nil {
			return nil, noop, err
		}
		store = fs
	case "postgres", "pg", "pgvector":
		if o.DatabaseURL == "" {
			return nil, noop, fmt.Errorf("memconfig: the postgres store needs GOFLOW_MEMORY_DATABASE_URL or DATABASE_URL")
		}
		pg, err := pgstore.New(ctx, pgstore.Config{URL: o.DatabaseURL, Table: o.Table, Dimensions: o.Dimensions})
		if err != nil {
			return nil, noop, err
		}
		store = pg
	default:
		return nil, noop, fmt.Errorf("memconfig: unknown store %q (want memory, file or postgres)", o.Store)
	}
	e := memory.New(memory.Config{Store: store, LLM: o.LLM, Embedder: o.Embedder})
	return e, e.Close, nil
}

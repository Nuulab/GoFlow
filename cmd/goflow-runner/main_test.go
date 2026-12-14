package main

import (
	"context"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/factory/sandbox"
)

func TestLoadRunnerConfig(t *testing.T) {
	dir := t.TempDir()

	// Missing sandboxSocket rejected.
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"gatewayUrl":"http://gw"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(bad); err == nil || !strings.Contains(err.Error(), "sandboxSocket") {
		t.Fatalf("expected sandboxSocket error, got %v", err)
	}

	// Unknown fields rejected.
	unknown := filepath.Join(dir, "unknown.json")
	if err := os.WriteFile(unknown, []byte(`{"sandboxSocket":"/tmp/s.sock","unknownField":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := load(unknown); err == nil {
		t.Fatal("expected unknown field error")
	}

	// Defaults SandboxUID/SandboxGID to -1 when omitted.
	good := filepath.Join(dir, "good.json")
	if err := os.WriteFile(good, []byte(`{"sandboxSocket":"/tmp/s.sock","slots":2}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := load(good)
	if err != nil {
		t.Fatalf("load: %v", err)
	}
	if cfg.SandboxSocket != "/tmp/s.sock" || cfg.Slots != 2 || cfg.SandboxUID != -1 || cfg.SandboxGID != -1 {
		t.Fatalf("unexpected config: %+v", cfg)
	}
}

func TestPooledEgressIdentity(t *testing.T) {
	pe := &pooledEgress{
		free:  []string{"10.99.0.0/28", "10.99.0.16/28"},
		inUse: map[string]string{},
	}
	ctx := context.Background()

	r1, err := pe.identity(ctx, &sandbox.Sandbox{ID: "sb-1"})
	if err != nil || len(r1.Subnets) != 1 || r1.Subnets[0] != "10.99.0.0/28" {
		t.Fatalf("first alloc: %+v err=%v", r1, err)
	}
	// Re-requesting same sandbox returns its existing subnet.
	r1Again, err := pe.identity(ctx, &sandbox.Sandbox{ID: "sb-1"})
	if err != nil || r1Again.Subnets[0] != r1.Subnets[0] {
		t.Fatalf("idempotent alloc: %+v err=%v", r1Again, err)
	}
	r2, err := pe.identity(ctx, &sandbox.Sandbox{ID: "sb-2"})
	if err != nil || r2.Subnets[0] != "10.99.0.16/28" {
		t.Fatalf("second alloc: %+v err=%v", r2, err)
	}
	if _, err := pe.identity(ctx, &sandbox.Sandbox{ID: "sb-3"}); err == nil {
		t.Fatal("expected pool exhaustion error")
	}
}

func TestRunRejectsEgressControlWithoutSubnets(t *testing.T) {
	dir := t.TempDir()
	cfg := filepath.Join(dir, "runner.json")
	if err := os.WriteFile(cfg, []byte(`{"sandboxSocket":"/tmp/s.sock","egressControl":"/tmp/e.sock"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	if err := run(cfg, "", log); err == nil || !strings.Contains(err.Error(), "egressSubnets") {
		t.Fatalf("expected egressSubnets validation error, got %v", err)
	}
}

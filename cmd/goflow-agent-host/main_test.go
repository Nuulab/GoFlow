package main

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/nuulab/goflow/pkg/factory/agenthost"
)

func TestLoadRunContextRejectsMissingAndInvalid(t *testing.T) {
	dir := t.TempDir()
	if _, err := agenthost.LoadRunContext(filepath.Join(dir, "missing.json")); err == nil {
		t.Fatal("expected error for missing run context file")
	}

	invalid := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(invalid, []byte(`{not-json`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := agenthost.LoadRunContext(invalid); err == nil {
		t.Fatal("expected error for malformed run context JSON")
	}
}

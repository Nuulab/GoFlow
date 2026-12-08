package app

import (
	"os"
	"path/filepath"
	"testing"
)

// TestMain keeps trace and memory files out of the source tree: tests run with
// the package directory as cwd, and both default to paths under .goflow/.
func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "goflow-app-test-*")
	if err != nil {
		panic(err)
	}
	os.Setenv("GOFLOW_TRACE_FILE", filepath.Join(dir, "traces", "spans.jsonl"))
	os.Setenv("GOFLOW_MEMORY_DIR", filepath.Join(dir, "memory"))
	os.Setenv("GOFLOW_FACTORY_DIR", filepath.Join(dir, "factory"))
	os.Setenv("GOFLOW_WORKFLOW_KIT_DIR", filepath.Join(dir, "workflow-kit"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

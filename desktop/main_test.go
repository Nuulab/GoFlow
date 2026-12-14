package main

import (
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/nuulab/goflow/desktop/internal/shell"
)

func TestDesktopHandlerStatus(t *testing.T) {
	session := shell.NewSession(&shell.MemoryKeychain{}, filepath.Join(t.TempDir(), "desktop.json"), nil)
	req := httptest.NewRequest(http.MethodGet, "/desktop/api/status", nil)
	rec := httptest.NewRecorder()
	shell.Handler(session).ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
}

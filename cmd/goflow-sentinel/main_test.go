package main

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestRunOnce(t *testing.T) {
	var snap map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer ro" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_ = json.NewEncoder(w).Encode(snap)
	}))
	defer srv.Close()
	dir := t.TempDir()
	cfg := filepath.Join(dir, "sentinel.yaml")
	state := filepath.Join(dir, "state.json")
	_ = os.WriteFile(cfg, []byte(`
status: {url: "`+srv.URL+`", token_env: SENTINEL_TOKEN}
rules: {confirm_ticks: 1}
notify:
  slack: [{webhook_url_env: SLACK_URL}]
`), 0o600)
	env := func(k string) string { return map[string]string{"SENTINEL_TOKEN": "ro"}[k] }

	// Healthy: exit 0.
	snap = map[string]any{"taken_at": time.Now().UTC(), "tokens_spent": 1}
	var out, errb bytes.Buffer
	if code := run([]string{"-config", cfg, "-once", "-dry-run", "-state", state}, &out, &errb, env); code != 0 {
		t.Fatalf("healthy: exit %d\n%s\n%s", code, out.String(), errb.String())
	}
	// Stale: exit 2, the alert printed and the dry-run page written.
	snap = map[string]any{"taken_at": time.Now().Add(-time.Hour).UTC()}
	out.Reset()
	if code := run([]string{"-config", cfg, "-once", "-dry-run", "-state", state}, &out, &errb, env); code != 2 {
		t.Fatalf("stale: exit %d\n%s", code, errb.String())
	}
	if !strings.Contains(out.String(), "snapshot_stale") || !strings.Contains(out.String(), "FIRING") {
		t.Fatalf("output %s", out.String())
	}
	// Without the notifier credential and without -dry-run: a config error.
	if code := run([]string{"-config", cfg, "-once"}, &out, &errb, env); code != 1 {
		t.Fatalf("missing slack credential: exit %d", code)
	}
	// Shadow needs no notifier.
	if code := run([]string{"-config", cfg, "-once", "-shadow", "-dry-run"}, &out, &errb, env); code != 2 {
		t.Fatalf("shadow: exit %d", code)
	}
	if code := run(nil, &out, &errb, env); code != 1 {
		t.Fatal("no -config")
	}
}

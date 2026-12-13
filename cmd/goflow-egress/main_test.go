package main

import (
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadFileValidation(t *testing.T) {
	dir := t.TempDir()

	// Missing required fields.
	bad := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(bad, []byte(`{"allowList":"a.json"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadFile(bad); err == nil || !strings.Contains(err.Error(), "required") {
		t.Fatalf("expected required error, got %v", err)
	}

	// Unknown fields rejected.
	unknown := filepath.Join(dir, "unknown.json")
	if err := os.WriteFile(unknown, []byte(`{"allowList":"a.json","listen":[":0"],"control":"c.sock","extra":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := loadFile(unknown); err == nil {
		t.Fatal("expected error for unknown JSON field")
	}

	// Valid config.
	good := filepath.Join(dir, "good.json")
	if err := os.WriteFile(good, []byte(`{"allowList":"a.json","listen":["127.0.0.1:0"],"control":"c.sock"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	fc, err := loadFile(good)
	if err != nil {
		t.Fatalf("loadFile: %v", err)
	}
	if fc.AllowList != "a.json" || len(fc.Listen) != 1 || fc.Control != "c.sock" {
		t.Fatalf("unexpected config: %+v", fc)
	}
}

func TestUpstreamTLS(t *testing.T) {
	tc, err := upstreamTLS(serviceConfig{Name: "gw"})
	if err != nil || tc != nil {
		t.Fatalf("empty TLS config: tc=%v err=%v", tc, err)
	}

	dir := t.TempDir()
	badCA := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(badCA, []byte("not-a-cert"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := upstreamTLS(serviceConfig{Name: "gw", CAFile: badCA}); err == nil {
		t.Fatal("expected invalid CA error")
	}
}

func TestRunCheckOnly(t *testing.T) {
	dir := t.TempDir()
	allow := filepath.Join(dir, "allowlist.json")
	if err := os.WriteFile(allow, []byte(`{"version":1,"profiles":{"default":{"connect":["example.com:443"]}}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg := filepath.Join(dir, "egress.json")
	content := `{"allowList":` + `"` + filepath.ToSlash(allow) + `"` + `,"listen":["127.0.0.1:0"],"control":"` + filepath.ToSlash(filepath.Join(dir, "ctrl.sock")) + `"}`
	if err := os.WriteFile(cfg, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	log := slog.New(slog.NewJSONHandler(io.Discard, nil))
	if err := run(cfg, true, log); err != nil {
		t.Fatalf("run(checkOnly): %v", err)
	}
}

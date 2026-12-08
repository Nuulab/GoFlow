package main

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const digest = "sha256:4f1c2a9d7b3e6f805a1c2d3e4f5a6b7c8d9e0f1a2b3c4d5e6f708192a3b4c5d6"

func writeFile(t *testing.T, dir, name, body string) string {
	t.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestRunRequiresConfig(t *testing.T) {
	var out, errb bytes.Buffer
	if err := run(context.Background(), nil, &out, &errb); err == nil || !strings.Contains(err.Error(), "-config") {
		t.Fatalf("err = %v", err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"nopolicy.json": `{"docker":{}}`,
		"unknown.json":  `{"policy":{},"bogus":1}`,
		"badpol.json":   `{"policy":{"mountRoots":["relative"]}}`,
	} {
		p := writeFile(t, dir, name, body)
		if err := run(context.Background(), []string{"-config", p}, &out, &errb); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestRunCheckSpec(t *testing.T) {
	dir := t.TempDir()
	cfg := writeFile(t, dir, "cfg.json", `{"policy":{"imageDigests":["`+digest+`"],"envNames":["GOFLOW_*"]}}`)
	good := writeFile(t, dir, "good.json", `{
	  "schema_version": "1.1", "provider": "docker", "key": "k1", "sandbox": "sb-one",
	  "image": "alpine@`+digest+`", "user": "10001:10001", "capDrop": ["ALL"],
	  "securityOpt": ["no-new-privileges"], "seccompProfile": "default", "pidsLimit": 256,
	  "size": "small", "network": "none", "mounts": [{"type": "tmpfs", "target": "/tmp"}],
	  "labels": {"goflow.sandbox": "sb-one", "goflow.job": "j1"}, "env": {"GOFLOW_X": "1"},
	  "timeoutMs": 600000}`)
	var out, errb bytes.Buffer
	if err := run(context.Background(), []string{"-config", cfg, "-check", good}, &out, &errb); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "ok: sb-one") {
		t.Fatalf("out = %q", out.String())
	}
	bad := writeFile(t, dir, "bad.json", strings.Replace(string(mustRead(t, good)), `"GOFLOW_X"`, `"OTHER_VAR"`, 1))
	if err := run(context.Background(), []string{"-config", cfg, "-check", bad}, &out, &errb); err == nil ||
		!strings.Contains(err.Error(), "OTHER_VAR") {
		t.Fatalf("bad spec: %v", err)
	}
}

func mustRead(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMintAndCheck(t *testing.T) {
	dir := t.TempDir()
	reg := filepath.Join(dir, "models.yaml")
	os.WriteFile(reg, []byte(`
providers:
  - key: anthropic
routes:
  - id: claude-opus-5-5
    model_id: claude-opus-5-5
    provider_key: anthropic
    adapter: anthropic
`), 0o600)
	cfg := filepath.Join(dir, "gw.yaml")
	os.WriteFile(cfg, []byte("registry: ["+reg+"]\ntoken_key_env: TEST_GW_KEY\nbudgets:\n  - {id: job-1, scope: job, limit_total_tokens: 500}\npolicies:\n  GF: {allowed_providers: [anthropic]}\n"), 0o600)
	t.Setenv("TEST_GW_KEY", strings.Repeat("x", 32))

	c, err := loadConfig(cfg)
	if err != nil || len(c.Budgets) != 1 || c.Budgets[0].Limit != 500 || c.Policies["GF"].AllowedProviders[0] != "anthropic" {
		t.Fatalf("config from YAML: %v %+v", err, c)
	}
	var out bytes.Buffer
	if err := run(context.Background(), []string{"check", "-registry", reg}, &out, &out); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "claude-opus-5-5") {
		t.Fatalf("check output %q", out.String())
	}
	out.Reset()
	if err := run(context.Background(), []string{"mint", "-config", cfg, "-team", "dev2", "-routes", "claude-opus-5-5", "-budgets", "job-1", "-json"}, &out, &out); err != nil {
		t.Fatal(err)
	}
	var m struct {
		Token  string `json:"token"`
		Claims struct {
			Team   string   `json:"team"`
			Routes []string `json:"routes"`
		} `json:"claims"`
	}
	if err := json.Unmarshal(out.Bytes(), &m); err != nil || !strings.HasPrefix(m.Token, "gfrt_k1.") || m.Claims.Team != "dev2" {
		t.Fatalf("mint output %q %v", out.String(), err)
	}
	if err := run(context.Background(), []string{"mint", "-config", cfg, "-routes", "x"}, &out, &out); err == nil {
		t.Fatal("mint without a team succeeded")
	}
	if err := run(context.Background(), []string{"bogus"}, &out, &out); err == nil {
		t.Fatal("unknown command accepted")
	}
}

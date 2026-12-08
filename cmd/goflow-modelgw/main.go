// Command goflow-modelgw runs the GoFlow model gateway (pkg/factory/modelgw):
// the only path from a sandbox to a model and the only process that holds
// provider keys.
//
//	goflow-modelgw serve -config modelgw.yaml
//	goflow-modelgw mint  -config modelgw.yaml -team dev2 -project GF -routes claude-opus-5-5 -budgets job-1,proj-1
//	goflow-modelgw check -registry factory/models
//
// Provider keys come from the environment (each provider's key_ref, by
// default <PROVIDER>_API_KEY). The run-token key comes from the variable
// named by token_key_env (default GOFLOW_MODELGW_TOKEN_KEY), at least 32
// bytes, raw or base64.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"go.yaml.in/yaml/v3"

	"github.com/nuulab/goflow/pkg/factory/modelgw"
	"github.com/nuulab/goflow/pkg/trace"
)

// fileConfig is the gateway's configuration file (YAML or JSON).
type fileConfig struct {
	Listen           string                         `json:"listen" yaml:"listen"`
	Registry         []string                       `json:"registry" yaml:"registry"`
	TokenKeyEnv      string                         `json:"token_key_env" yaml:"token_key_env"`
	TokenKeyID       string                         `json:"token_kid" yaml:"token_kid"`
	PreviousKeys     map[string]string              `json:"previous_token_keys_env" yaml:"previous_token_keys_env"` // kid → env var
	Issuer           string                         `json:"issuer" yaml:"issuer"`
	ServiceTokenEnv  string                         `json:"service_token_env" yaml:"service_token_env"`
	Transcripts      string                         `json:"transcripts" yaml:"transcripts"`
	CallLog          string                         `json:"call_log" yaml:"call_log"`
	TraceFile        string                         `json:"trace_file" yaml:"trace_file"`
	Budgets          []modelgw.Budget               `json:"budgets" yaml:"budgets"`
	Policies         map[string]modelgw.ModelPolicy `json:"policies" yaml:"policies"`
	TeamMaxInFlight  int                            `json:"team_max_in_flight" yaml:"team_max_in_flight"`
	TokenMaxInFlight int                            `json:"token_max_in_flight" yaml:"token_max_in_flight"`
	QueueMaxWait     string                         `json:"queue_max_wait" yaml:"queue_max_wait"`
	MaxBodyBytes     int64                          `json:"max_body_bytes" yaml:"max_body_bytes"`
	AnthropicBetas   []string                       `json:"anthropic_betas" yaml:"anthropic_betas"`
}

func loadConfig(path string) (*fileConfig, error) {
	c := &fileConfig{}
	if path != "" {
		data, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		if t := bytes.TrimSpace(data); len(t) > 0 && t[0] == '{' {
			err = json.Unmarshal(t, c)
		} else {
			err = yaml.Unmarshal(data, c)
		}
		if err != nil {
			return nil, fmt.Errorf("%s: %w", path, err)
		}
	}
	if c.Listen == "" {
		c.Listen = "127.0.0.1:8090"
	}
	if c.TokenKeyEnv == "" {
		c.TokenKeyEnv = "GOFLOW_MODELGW_TOKEN_KEY"
	}
	if c.TokenKeyID == "" {
		c.TokenKeyID = "k1"
	}
	if c.ServiceTokenEnv == "" {
		c.ServiceTokenEnv = "GOFLOW_MODELGW_SERVICE_TOKEN"
	}
	return c, nil
}

func keyFromEnv(name string) ([]byte, error) {
	v := os.Getenv(name)
	if v == "" {
		return nil, fmt.Errorf("%s is not set (the run-token key, at least 32 bytes)", name)
	}
	if b, err := base64.StdEncoding.DecodeString(v); err == nil && len(b) >= 32 {
		return b, nil
	}
	return []byte(v), nil
}

func (c *fileConfig) signer() (*modelgw.TokenSigner, error) {
	key, err := keyFromEnv(c.TokenKeyEnv)
	if err != nil {
		return nil, err
	}
	s, err := modelgw.NewTokenSigner(c.TokenKeyID, key)
	if err != nil {
		return nil, err
	}
	s.Issuer = c.Issuer
	for kid, env := range c.PreviousKeys {
		k, err := keyFromEnv(env)
		if err != nil {
			return nil, err
		}
		if err := s.AddKey(kid, k, false); err != nil {
			return nil, err
		}
	}
	return s, nil
}

func main() {
	if err := run(context.Background(), os.Args[1:], os.Stdout, os.Stderr); err != nil {
		fmt.Fprintln(os.Stderr, "goflow-modelgw:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, stdout, stderr io.Writer) error {
	cmd := "serve"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	switch cmd {
	case "serve":
		return serve(ctx, args, stderr)
	case "mint":
		return mint(args, stdout)
	case "check":
		return check(args, stdout)
	}
	return fmt.Errorf("unknown command %q (serve, mint, check)", cmd)
}

func serve(ctx context.Context, args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("serve", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "configuration file (YAML or JSON)")
	listen := fs.String("listen", "", "listen address (overrides the config)")
	registry := fs.String("registry", "", "registry file or directory (overrides the config)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	if *listen != "" {
		c.Listen = *listen
	}
	if *registry != "" {
		c.Registry = []string{*registry}
	}
	if len(c.Registry) == 0 {
		return errors.New("no registry: set registry in the config or pass -registry")
	}
	reg, err := modelgw.LoadRegistry(c.Registry...)
	if err != nil {
		return err
	}
	signer, err := c.signer()
	if err != nil {
		return err
	}
	logger := slog.New(slog.NewJSONHandler(stderr, nil))
	cfg := modelgw.Config{
		Registry: reg, Signer: signer, Policies: c.Policies, Logger: logger,
		TeamMaxInFlight: c.TeamMaxInFlight, TokenMaxInFlight: c.TokenMaxInFlight, MaxBodyBytes: c.MaxBodyBytes,
		AnthropicBetas: c.AnthropicBetas, ServiceToken: os.Getenv(c.ServiceTokenEnv),
	}
	if c.QueueMaxWait != "" {
		d, err := time.ParseDuration(c.QueueMaxWait)
		if err != nil {
			return fmt.Errorf("queue_max_wait: %w", err)
		}
		cfg.QueueMaxWait = d
	}
	if len(c.Budgets) > 0 {
		cfg.Budgets = modelgw.NewMemoryBudgets(c.Budgets...)
	} else {
		logger.Warn("no budgets configured: budget enforcement is off")
	}
	if c.Transcripts != "" {
		cfg.Transcripts = modelgw.NewJSONLSink(c.Transcripts)
	}
	if c.CallLog != "" {
		f, err := os.OpenFile(c.CallLog, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
		if err != nil {
			return err
		}
		defer f.Close()
		enc := json.NewEncoder(f)
		var mu sync.Mutex
		cfg.OnCall = func(r modelgw.CallRecord) {
			mu.Lock()
			defer mu.Unlock()
			_ = enc.Encode(r)
		}
	}
	if c.TraceFile != "" {
		rec, err := trace.NewFileRecorder(trace.FileRecorderOptions{Path: c.TraceFile})
		if err != nil {
			return err
		}
		defer rec.Close()
		cfg.Tracer = rec
	}
	gw, err := modelgw.New(ctx, cfg)
	if err != nil {
		return err
	}
	srv := &http.Server{Addr: c.Listen, Handler: gw.Handler(), ReadHeaderTimeout: 10 * time.Second}
	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()
	errc := make(chan error, 1)
	go func() { errc <- srv.ListenAndServe() }()
	logger.Info("goflow-modelgw listening", "addr", c.Listen, "routes", len(reg.Routes))
	select {
	case err := <-errc:
		return err
	case <-ctx.Done():
	}
	// Drain: finish in-flight calls (streams included) before exiting.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
	defer cancel()
	return srv.Shutdown(shutdownCtx)
}

func mint(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("mint", flag.ContinueOnError)
	cfgPath := fs.String("config", "", "configuration file")
	team := fs.String("team", "", "team (required)")
	project := fs.String("project", "", "project")
	run := fs.String("run", "", "run id")
	job := fs.String("job", "", "job id")
	hire := fs.String("hire", "", "hire key")
	role := fs.String("role", "", "role")
	routes := fs.String("routes", "", "comma-separated route ids (required)")
	budgets := fs.String("budgets", "", "comma-separated budget chain, innermost first")
	ttl := fs.Duration("ttl", time.Hour, "lifetime (at most 4h)")
	priority := fs.Int("priority", 1, "queue class 0, 1 or 2")
	maxOut := fs.Int("max-output", 0, "output token cap (0: none)")
	asJSON := fs.Bool("json", false, "print the token and its claims as JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	c, err := loadConfig(*cfgPath)
	if err != nil {
		return err
	}
	signer, err := c.signer()
	if err != nil {
		return err
	}
	tok, claims, err := signer.Mint(modelgw.RunClaims{Team: *team, Project: *project, Run: *run, Job: *job, Hire: *hire, Role: *role,
		Routes: splitList(*routes), BudgetChain: splitList(*budgets), Priority: *priority, MaxOutputTokens: *maxOut}, *ttl)
	if err != nil {
		return err
	}
	if *asJSON {
		return json.NewEncoder(stdout).Encode(map[string]any{"token": tok, "claims": claims})
	}
	fmt.Fprintln(stdout, tok)
	return nil
}

func check(args []string, stdout io.Writer) error {
	fs := flag.NewFlagSet("check", flag.ContinueOnError)
	registry := fs.String("registry", "", "registry file or directory")
	if err := fs.Parse(args); err != nil {
		return err
	}
	paths := fs.Args()
	if *registry != "" {
		paths = append([]string{*registry}, paths...)
	}
	if len(paths) == 0 {
		return errors.New("check: pass -registry")
	}
	reg, err := modelgw.LoadRegistry(paths...)
	if err != nil {
		return err
	}
	for _, rt := range reg.Routes {
		w := "unweighted (unit weights)"
		if rt.Weights != nil {
			w = fmt.Sprintf("%d tier(s)", len(rt.Weights.Tiers))
		}
		fmt.Fprintf(stdout, "%-28s %-16s %-10s %s → %s, %s\n", rt.ID, rt.Adapter, rt.Status, rt.ProviderKey, rt.ModelID, w)
	}
	return nil
}

func splitList(s string) []string {
	var out []string
	for _, p := range strings.Split(s, ",") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

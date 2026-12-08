// Command full is adoption path 3, "run the whole factory", with everything
// that is built today wired into one process:
//
//   - core     pkg/factory: missions, QA gate, signed receipts, merge decision,
//     REST and SSE at /api/factory/v1, on a file store
//   - gateway  pkg/gateway: provider keys from the environment
//   - trace    pkg/trace: an in-memory store served at /api/traces (the
//     console's trace views), a JSONL file, OTLP when configured, and an http
//     span per request
//   - sandbox  pkg/factory/sandbox: a goflow-sandboxd client when
//     GOFLOW_SANDBOX_SOCKET is set, else the in-memory provider
//   - console  pkg/console: the UI at /console/, whose session also
//     authorizes /api calls from the browser
//
// Components still being built (policy, audit, pgstore, modelgw, runner,
// egress, laya, sentinel, …) are listed by `goflow factory components`; this
// program gains them as they land. It needs no build tags.
//
//	go run ./playbooks/factory/examples/full -demo
//	open http://localhost:8080/console/   (GOFLOW_CONSOLE_PASSWORD, or GOFLOW_CONSOLE_AUTH=off locally)
//
// -demo creates a temporary git repository and a simulated project on it, so
// the loop runs without an API key.
package main

import (
	"context"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/nuulab/goflow/pkg/console"
	"github.com/nuulab/goflow/pkg/factory"
	"github.com/nuulab/goflow/pkg/factory/sandbox"
	"github.com/nuulab/goflow/pkg/gateway"
	"github.com/nuulab/goflow/pkg/trace"
)

type options struct {
	Addr   string
	Dir    string
	APIKey string
	Demo   bool
	// ready, when set, receives the base URL once the server listens.
	ready func(baseURL string, f *factory.Factory)
}

func main() {
	var o options
	flag.StringVar(&o.Addr, "addr", envOr("GOFLOW_ADDR", ":8080"), "listen address")
	flag.StringVar(&o.Dir, "dir", envOr("GOFLOW_FACTORY_DIR", filepath.Join(".goflow", "factory")), "state directory")
	flag.BoolVar(&o.Demo, "demo", false, "create a temporary repository and a simulated project on it")
	flag.Parse()
	o.APIKey = strings.TrimSpace(os.Getenv("GOFLOW_API_KEY"))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, o, os.Stderr); err != nil {
		log.Fatal(err)
	}
}

func run(ctx context.Context, o options, logw io.Writer) error {
	logger := log.New(logw, "", log.LstdFlags)

	// trace
	spans := trace.NewMemoryStore(2000)
	recorders := trace.Multi{spans}
	if err := os.MkdirAll(o.Dir, 0o700); err != nil {
		return err
	}
	file, err := trace.NewFileRecorder(trace.FileRecorderOptions{Path: filepath.Join(o.Dir, "traces.jsonl")})
	if err != nil {
		return err
	}
	defer file.Close()
	recorders = append(recorders, file)
	if cfg, ok := trace.OTLPConfigFromEnv(); ok {
		exp, err := trace.NewOTLPExporter(cfg)
		if err != nil {
			return err
		}
		defer func() {
			sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = exp.Shutdown(sctx)
		}()
		recorders = append(recorders, exp)
	}
	trace.SetRecorder(recorders)
	defer trace.SetRecorder(nil)

	// core + gateway
	store, err := factory.NewFileStore(filepath.Join(o.Dir, "store"))
	if err != nil {
		return err
	}
	f, err := factory.New(factory.Config{
		Store:         store,
		Gateway:       gateway.NewFromEnv(),
		Model:         os.Getenv("GOFLOW_FACTORY_MODEL"),
		WorkspaceRoot: filepath.Join(o.Dir, "workspaces"),
		KeyPath:       filepath.Join(o.Dir, "receipt.ed25519"),
	})
	if err != nil {
		return err
	}
	if err := f.Start(ctx); err != nil {
		return err
	}
	defer f.Close()
	logger.Printf("core: receipt key %s", f.PublicKey().KeyID)

	// sandbox
	var sandboxes sandbox.Provider
	if sock := os.Getenv("GOFLOW_SANDBOX_SOCKET"); sock != "" {
		sandboxes = sandbox.NewClient(sock)
	} else {
		sandboxes = sandbox.NewMemoryProvider(sandbox.DefaultPolicy())
	}
	logger.Printf("sandbox: provider %s", sandboxes.Name())

	// console + HTTP
	ui := console.New(console.ConfigFromEnv())
	authorized := func(r *http.Request) bool {
		if o.APIKey == "" {
			return true
		}
		got, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
		return (ok && subtle.ConstantTimeCompare([]byte(strings.TrimSpace(got)), []byte(o.APIKey)) == 1) || ui.Authenticated(r)
	}
	if o.APIKey == "" {
		logger.Print("api: GOFLOW_API_KEY is not set; /api is open")
	}
	mux := http.NewServeMux()
	api := guard(authorized, factory.Handler(f))
	mux.Handle("/api/factory/", api)
	mux.Handle("/api/factory", api)
	traces := guard(authorized, trace.Handler(spans))
	mux.Handle("/api/traces/", traces)
	mux.Handle("/api/traces", traces)
	mux.Handle("/console/", ui.Handler())
	mux.Handle("/console", ui.Handler())
	mux.Handle("GET /{$}", http.RedirectHandler("/console/", http.StatusFound))
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, r *http.Request) {
		status := map[string]string{"factory": "ok", "sandbox": "ok"}
		code := http.StatusOK
		cctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
		defer cancel()
		if _, err := sandboxes.List(cctx, map[string]string{"goflow.health": "1"}); err != nil {
			status["sandbox"], code = err.Error(), http.StatusServiceUnavailable
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(code)
		_ = json.NewEncoder(w).Encode(status)
	})
	handler := trace.NewMiddleware(trace.MiddlewareOptions{})(mux)

	ln, err := net.Listen("tcp", o.Addr)
	if err != nil {
		return err
	}
	host, port, _ := net.SplitHostPort(ln.Addr().String())
	if ip := net.ParseIP(host); ip == nil || ip.IsUnspecified() {
		host = "localhost"
	}
	base := "http://" + net.JoinHostPort(host, port)
	srv := &http.Server{Handler: handler, ReadHeaderTimeout: 10 * time.Second}
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	logger.Printf("factory: API %s/api/factory/v1, console %s/console/, traces %s/api/traces", base, base, base)

	if o.Demo {
		p, err := demoProject(ctx, f, o.Dir)
		if err != nil {
			return err
		}
		logger.Printf("demo: project %s on %s; try: goflow factory work-order create --project %s --title \"Add a status page\" --criteria \"The page shows the build status\" --tier t1", p.Key, p.Repo.Path, p.Key)
	}
	if o.ready != nil {
		go o.ready(base, f)
	}
	if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func guard(authorized func(*http.Request) bool, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !authorized(r) {
			http.Error(w, `{"error":"unauthorized","code":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// demoProject creates (or reuses) a simulated project on a git repository
// under dir/demo-repo.
func demoProject(ctx context.Context, f *factory.Factory, dir string) (*factory.Project, error) {
	ps, err := f.ListProjects(ctx)
	if err != nil {
		return nil, err
	}
	for _, p := range ps {
		if p.Key == "DEMO" {
			return p, nil
		}
	}
	repo, err := filepath.Abs(filepath.Join(dir, "demo-repo"))
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(filepath.Join(repo, ".git")); err != nil {
		if err := os.MkdirAll(repo, 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(repo, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
			return nil, err
		}
		for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "initial"}} {
			cmd := exec.CommandContext(ctx, "git", args...)
			cmd.Dir = repo
			cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Demo", "GIT_AUTHOR_EMAIL=demo@example.com",
				"GIT_COMMITTER_NAME=Demo", "GIT_COMMITTER_EMAIL=demo@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull)
			if out, err := cmd.CombinedOutput(); err != nil {
				return nil, fmt.Errorf("git %v: %v\n%s", args, err, out)
			}
		}
	}
	return f.CreateProject(ctx, factory.ProjectInput{
		Key: "DEMO", Name: "Demo (simulated)",
		Repo: factory.Repo{Provider: factory.ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &factory.ProjectSettings{
			Simulated: true,
			Checks: []factory.Check{
				{Name: "readme", Command: "test -f README.md", TimeoutSeconds: 30},
				{Name: "work-order-doc", Command: "ls factory/*.md", TimeoutSeconds: 30},
			},
		},
	})
}

func envOr(name, def string) string {
	if v := strings.TrimSpace(os.Getenv(name)); v != "" {
		return v
	}
	return def
}

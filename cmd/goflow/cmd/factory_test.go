package cmd

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
	playbook "github.com/nuulab/goflow/playbooks/factory"
)

// goflowRoot is this checkout's module root (the package dir is cmd/goflow/cmd).
func goflowRoot(t *testing.T) string {
	t.Helper()
	root, err := filepath.Abs(filepath.Join("..", "..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "go.mod")); err != nil {
		t.Fatalf("no go.mod at %s", root)
	}
	return root
}

func TestFactoryComponentsListsEveryComponent(t *testing.T) {
	resetCLI(t)
	out, err := run(t, "", "factory", "components")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range playbook.Components() {
		if !strings.Contains(out, c.ID) || !strings.Contains(out, strings.TrimPrefix(c.Package, "github.com/nuulab/goflow/")) {
			t.Errorf("components output lacks %s (%s)", c.ID, c.Package)
		}
	}
	for _, want := range []string{"built", "SUMMARY", "Holds provider keys"} {
		if !strings.Contains(out, want) {
			t.Errorf("components output lacks %q", want)
		}
	}
	out, err = run(t, "", "factory", "components", "--json")
	if err != nil {
		t.Fatal(err)
	}
	var comps []playbook.Component
	if err := json.Unmarshal([]byte(out), &comps); err != nil || len(comps) != len(playbook.Components()) {
		t.Fatalf("--json: %v (%d components)", err, len(comps))
	}
}

// TestFactoryInitBuilds generates projects into a temp dir and builds them
// against this checkout through a replace directive, offline.
func TestFactoryInitBuilds(t *testing.T) {
	if testing.Short() {
		t.Skip("builds generated projects")
	}
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("go not on PATH")
	}
	root := goflowRoot(t)
	// resetCLI moves HOME; keep using the real module and build caches.
	goenv, err := exec.Command(gobin, "env", "GOMODCACHE", "GOCACHE", "GOPATH").Output()
	if err != nil {
		t.Fatal(err)
	}
	vals := strings.Split(strings.TrimSpace(string(goenv)), "\n")
	if len(vals) != 3 {
		t.Fatalf("go env: %q", goenv)
	}
	resetCLI(t)
	for _, tc := range []struct {
		name string
		args []string
	}{
		{"default", []string{"--simulated"}},
		{"all", []string{"--with", "all"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "acme-factory")
			args := append([]string{"factory", "init", dir, "--module", "example.com/acme/factory", "--replace", root}, tc.args...)
			out, err := run(t, "", args...)
			if err != nil {
				t.Fatalf("init: %v\n%s", err, out)
			}
			if !strings.Contains(out, "Scaffolded") || !strings.Contains(out, "go mod tidy") {
				t.Errorf("init output:\n%s", out)
			}
			if _, err := run(t, "", args...); err == nil || !strings.Contains(err.Error(), "--force") {
				t.Errorf("init over an existing project: %v", err)
			}
			gomod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
			wantReplace := "replace github.com/nuulab/goflow => " + filepath.ToSlash(root)
			wantQuoted := `replace github.com/nuulab/goflow => "` + filepath.ToSlash(root) + `"`
			if !strings.Contains(string(gomod), "module example.com/acme/factory") || (!strings.Contains(string(gomod), wantReplace) && !strings.Contains(string(gomod), wantQuoted)) {
				t.Fatalf("go.mod:\n%s", gomod)
			}
			env := append(os.Environ(), "GOFLAGS=-mod=mod", "GOPROXY=off", "GOWORK=off", "GOTOOLCHAIN=local",
				"GOMODCACHE="+vals[0], "GOCACHE="+vals[1], "GOPATH="+vals[2])
			// -e: offline, tidy can't fetch test-only dependencies of
			// dependencies; build and vet below prove the project compiles.
			for _, step := range [][]string{{"mod", "tidy", "-e"}, {"build", "-o", filepath.Join(t.TempDir(), "factory-server"), "."}, {"vet", "./..."}} {
				cmd := exec.Command(gobin, step...)
				cmd.Dir = dir
				cmd.Env = env
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Fatalf("go %s: %v\n%s", strings.Join(step, " "), err, out)
				}
			}
		})
	}
}

func TestFactoryInitRejectsUnknownComponent(t *testing.T) {
	resetCLI(t)
	_, err := run(t, "", "factory", "init", filepath.Join(t.TempDir(), "x"), "--with", "core,warp-drive")
	if err == nil || !strings.Contains(err.Error(), "warp-drive") {
		t.Fatalf("err = %v", err)
	}
}

func newGitRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "initial"}} {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=T", "GIT_AUTHOR_EMAIL=t@example.com",
			"GIT_COMMITTER_NAME=T", "GIT_COMMITTER_EMAIL=t@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// factoryServer serves a real, simulated factory behind a bearer API key, the
// way goflow-server mounts it.
func factoryServer(t *testing.T) (*httptest.Server, *factory.Factory) {
	t.Helper()
	tmp := t.TempDir()
	f, err := factory.New(factory.Config{
		Store:         factory.NewMemoryStore(),
		WorkspaceRoot: filepath.Join(tmp, "ws"),
		KeyPath:       filepath.Join(tmp, "receipt.ed25519"),
		GitHubToken:   "-",
		StageAttempts: 1,
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	h := factory.Handler(f)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer k" {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = w.Write([]byte(`{"error":"unauthorized: missing or invalid API key"}`))
			return
		}
		h.ServeHTTP(w, r)
	}))
	t.Cleanup(func() { srv.Close(); _ = f.Close() })
	return srv, f
}

func TestFactoryClientCommands(t *testing.T) {
	resetCLI(t)
	repo := newGitRepo(t)
	srv, f := factoryServer(t)
	cli := func(args ...string) (string, error) {
		t.Helper()
		return run(t, "", append([]string{"--url", srv.URL, "--api-key", "k"}, args...)...)
	}
	must := func(args ...string) string {
		t.Helper()
		out, err := cli(args...)
		if err != nil {
			t.Fatalf("goflow %s: %v\n%s", strings.Join(args, " "), err, out)
		}
		return out
	}

	// Without the key the server refuses.
	if _, err := run(t, "", "--url", srv.URL, "factory", "project", "list"); err == nil || !strings.Contains(err.Error(), "401") {
		t.Fatalf("no api key: %v", err)
	}

	// project create (flags) and list
	out := must("factory", "project", "create", "--key", "GF", "--name", "Demo", "--repo", repo, "--simulated",
		"--check", "readme=test -f README.md", "--check", "doc=ls factory/*.md")
	if !strings.Contains(out, "Created project") || !strings.Contains(out, "GF") {
		t.Fatalf("project create: %s", out)
	}
	if out := must("factory", "project", "list"); !strings.Contains(out, "GF") || !strings.Contains(out, repo) {
		t.Fatalf("project list: %s", out)
	}
	// project create --file
	pj := filepath.Join(t.TempDir(), "project.json")
	body, _ := json.Marshal(factory.ProjectInput{Key: "FX", Name: "From file",
		Repo:     factory.Repo{Provider: factory.ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &factory.ProjectSettings{Simulated: true, Checks: []factory.Check{{Name: "readme", Command: "test -f README.md"}}}})
	if err := os.WriteFile(pj, body, 0o644); err != nil {
		t.Fatal(err)
	}
	if out := must("factory", "project", "create", "--file", pj); !strings.Contains(out, "FX") {
		t.Fatalf("project create --file: %s", out)
	}

	// work-order create, list, start, mission watch until merged
	out = must("factory", "work-order", "create", "-p", "GF", "-t", "Add a status page",
		"-c", "The page shows the build status", "-c", "The page links to the README", "--tier", "t1", "--created-by", "pat")
	if !strings.Contains(out, "GF-1") {
		t.Fatalf("work-order create: %s", out)
	}
	if out := must("factory", "wo", "list", "-p", "GF"); !strings.Contains(out, "GF-1") || !strings.Contains(out, "approved") {
		t.Fatalf("work-order list: %s", out)
	}
	if out := must("factory", "work-order", "start", "GF-1"); !strings.Contains(out, "GF-M1") {
		t.Fatalf("start: %s", out)
	}
	out = must("factory", "mission", "watch", "GF-M1")
	if !strings.Contains(out, "GF-M1 merged as") {
		t.Fatalf("watch: %s", out)
	}
	out = must("factory", "mission", "show", "GF-M1", "--json")
	var m factory.Mission
	if err := json.Unmarshal([]byte(out), &m); err != nil || m.Status != factory.MissionMerged || m.ReceiptID == "" {
		t.Fatalf("show --json: %v %+v", err, m)
	}
	if out := must("factory", "mission", "show", m.ID); !strings.Contains(out, "auto_merge") || !strings.Contains(out, "qa") {
		t.Fatalf("show: %s", out)
	}
	if out := must("factory", "mission", "list", "-p", "GF", "--status", "merged"); !strings.Contains(out, "GF-M1") {
		t.Fatalf("mission list: %s", out)
	}

	// verify-receipt: offline with the /keys JSON, with a wrong head, tampered, and via the server
	rec, err := f.GetReceipt(context.Background(), m.ReceiptID)
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	recFile, keyFile, pemFile, badFile := filepath.Join(dir, "r.json"), filepath.Join(dir, "k.json"), filepath.Join(dir, "k.pem"), filepath.Join(dir, "bad.json")
	writeJSONFile(t, recFile, rec)
	writeJSONFile(t, keyFile, f.PublicKey())
	if err := os.WriteFile(pemFile, []byte(f.PublicKey().PEM), 0o644); err != nil {
		t.Fatal(err)
	}
	tampered := *rec
	tampered.HeadSHA = strings.Repeat("0", 40)
	writeJSONFile(t, badFile, &tampered)

	if out := must("factory", "verify-receipt", recFile, "--key", keyFile, "--head", rec.HeadSHA); !strings.Contains(out, "valid") {
		t.Fatalf("verify offline: %s", out)
	}
	if out := must("factory", "verify-receipt", recFile, "--key", pemFile); !strings.Contains(out, "valid only for head") {
		t.Fatalf("verify offline (PEM): %s", out)
	}
	if _, err := cli("factory", "verify-receipt", recFile, "--key", keyFile, "--head", strings.Repeat("1", 40)); err == nil || !strings.Contains(err.Error(), "receipt_stale") {
		t.Fatalf("wrong head: %v", err)
	}
	if _, err := cli("factory", "verify-receipt", badFile, "--key", keyFile); err == nil || !strings.Contains(err.Error(), "receipt_signature_invalid") {
		t.Fatalf("tampered: %v", err)
	}
	if out := must("factory", "verify-receipt", recFile); !strings.Contains(out, "valid") {
		t.Fatalf("verify via --url: %s", out)
	}
	if _, err := cli("factory", "verify-receipt", badFile, "--server", srv.URL); err == nil {
		t.Fatal("tampered receipt verified by the server")
	}

	// t3: start --watch stops at the review; an agent cannot approve; a person can.
	must("factory", "work-order", "create", "-p", "GF", "-t", "Rotate the key", "-c", "The key rotates", "--tier", "t3")
	if out := must("factory", "work-order", "start", "GF-2", "--watch"); !strings.Contains(out, "waits for one person's review") {
		t.Fatalf("t3 start --watch: %s", out)
	}
	out = must("factory", "approvals", "--json")
	var approvals []factory.Approval
	if err := json.Unmarshal([]byte(out), &approvals); err != nil || len(approvals) != 1 {
		t.Fatalf("approvals: %v %s", err, out)
	}
	if _, err := cli("factory", "approve", approvals[0].ID, "--by", "agent:critic"); err == nil || !strings.Contains(err.Error(), "403") {
		t.Fatalf("agent approval: %v", err)
	}
	if out := must("factory", "approve", approvals[0].ID, "--by", "alice", "-m", "receipt and diff reviewed"); !strings.Contains(out, "approved by alice") {
		t.Fatalf("approve: %s", out)
	}
	if out := must("factory", "mission", "watch", "GF-M2"); !strings.Contains(out, "GF-M2 merged") {
		t.Fatalf("watch after approval: %s", out)
	}

	// reject: a third t3 mission goes to changes_requested.
	must("factory", "work-order", "create", "-p", "GF", "-t", "Change billing", "-c", "Billing changes", "--tier", "t3")
	must("factory", "work-order", "start", "GF-3", "--watch")
	out = must("factory", "approvals", "--json")
	approvals = nil
	if err := json.Unmarshal([]byte(out), &approvals); err != nil || len(approvals) != 1 {
		t.Fatalf("approvals: %v %s", err, out)
	}
	if out := must("factory", "reject", approvals[0].ID, "--by", "bob", "-m", "not like this"); !strings.Contains(out, "rejected by bob") {
		t.Fatalf("reject: %s", out)
	}
	deadline := time.Now().Add(30 * time.Second)
	for {
		out = must("factory", "mission", "show", "GF-M3", "--json")
		_ = json.Unmarshal([]byte(out), &m)
		if m.Status == factory.MissionChangesRequested || m.Status == factory.MissionBlocked {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("after reject: %s", m.Status)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

func TestFactoryWatchProjectStreamsEvents(t *testing.T) {
	resetCLI(t)
	repo := newGitRepo(t)
	srv, f := factoryServer(t)
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	p, err := f.CreateProject(ctx, factory.ProjectInput{Key: "EV", Name: "Events",
		Repo:     factory.Repo{Provider: factory.ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &factory.ProjectSettings{Simulated: true, Checks: []factory.Check{{Name: "readme", Command: "test -f README.md"}, {Name: "doc", Command: "ls factory/*.md"}}}})
	if err != nil {
		t.Fatal(err)
	}
	wo, err := f.CreateWorkOrder(ctx, p.ID, factory.WorkOrderInput{Title: "Docs", AcceptanceCriteria: []string{"Documented"}, RiskTier: factory.TierT0})
	if err != nil {
		t.Fatal(err)
	}

	var buf safeBuffer
	old := stdout
	stdout = &buf
	defer func() { stdout = old }()
	c := &APIClient{BaseURL: srv.URL, APIKey: "k", Client: srv.Client()}
	done := make(chan error, 1)
	go func() { done <- watchEvents(ctx, c, url.Values{"project_id": {p.ID}}, "", true, true) }()

	// The stream is open once the server has a subscriber; then start.
	time.Sleep(200 * time.Millisecond)
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	for !strings.Contains(buf.String(), `"status":"merged"`) {
		if ctx.Err() != nil {
			t.Fatalf("no merged event:\n%s", buf.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("watch: %v", err)
	}
	for _, want := range []string{`"type":"mission.created"`, `"type":"receipt.issued"`, `"type":"merge.decided"`, m.ID} {
		if !strings.Contains(buf.String(), want) {
			t.Errorf("stream lacks %s", want)
		}
	}
}

type safeBuffer struct {
	mu sync.Mutex
	b  strings.Builder
}

func (s *safeBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *safeBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func writeJSONFile(t *testing.T, path string, v any) {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

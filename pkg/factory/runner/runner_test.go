package runner

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/agenthost"
	"github.com/nuulab/goflow/pkg/factory/blob"
	"github.com/nuulab/goflow/pkg/factory/egress"
	"github.com/nuulab/goflow/pkg/factory/hooks"
	"github.com/nuulab/goflow/pkg/factory/sandbox"
	"github.com/nuulab/goflow/pkg/queue"
)

/* ───────────────────────── fakes ───────────────────────── */

type fakeTokens struct {
	mu      sync.Mutex
	minted  int
	renewed int
	revoked int
}

func (f *fakeTokens) MintTokens(_ context.Context, job *Job, sb string) (Tokens, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.minted++
	return Tokens{Run: "run-token-for-" + job.RunID, MCP: "mcp-token-1-" + job.RunID}, nil
}
func (f *fakeTokens) RenewMCP(_ context.Context, job *Job) (string, time.Time, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.renewed++
	return fmt.Sprintf("mcp-token-%d-%s", f.renewed+1, job.RunID), time.Now().Add(time.Hour), nil
}
func (f *fakeTokens) Revoke(context.Context, *Job) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.revoked++
	return nil
}

type fakeEgress struct {
	mu    sync.Mutex
	log   []string
	phase map[string]string
}

func (f *fakeEgress) Register(_ context.Context, r egress.Registration) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, "register:"+r.Sandbox+":"+r.Phase+":"+r.Profile)
	f.phase[r.Sandbox] = r.Phase
	return nil
}
func (f *fakeEgress) SetPhase(_ context.Context, sb, phase string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, "phase:"+sb+":"+phase)
	f.phase[sb] = phase
	return nil
}
func (f *fakeEgress) Unregister(_ context.Context, sb string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = append(f.log, "unregister:"+sb)
	delete(f.phase, sb)
	return nil
}
func (f *fakeEgress) currentPhase(sb string) string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.phase[sb]
}

type sinkResults struct{ ch chan *Result }

func (s sinkResults) PostResult(_ context.Context, r *Result) error { s.ch <- r; return nil }

type leaseFunc func() error

func (l leaseFunc) RenewLease(context.Context, *Job) error { return l() }

// hookedProvider is a MemoryProvider that tells the test when the agent
// host is started and can be made to fail Verify.
type hookedProvider struct {
	*sandbox.MemoryProvider
	onStart   func(id string)
	verifyErr error
	mu        sync.Mutex
	destroyed []string
	started   int
}

func (h *hookedProvider) Start(ctx context.Context, id string, cmd []string, o sandbox.StartOptions) (string, error) {
	pid, err := h.MemoryProvider.Start(ctx, id, cmd, o)
	if err == nil {
		h.mu.Lock()
		h.started++
		h.mu.Unlock()
		if h.onStart != nil {
			go h.onStart(id)
		}
	}
	return pid, err
}

func (h *hookedProvider) Verify(ctx context.Context, id string, spec sandbox.Spec) error {
	if h.verifyErr != nil {
		return h.verifyErr
	}
	return h.MemoryProvider.Verify(ctx, id, spec)
}

func (h *hookedProvider) Destroy(ctx context.Context, id string) error {
	h.mu.Lock()
	h.destroyed = append(h.destroyed, id)
	h.mu.Unlock()
	return h.MemoryProvider.Destroy(ctx, id)
}

func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "commit.gpgsign=false", "-c", "init.defaultBranch=main"}, args...)...)
	c.Dir = dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1")
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

type cloneWorkspace struct {
	t      *testing.T
	origin string
}

func (w cloneWorkspace) Prepare(_ context.Context, job *Job, dir string) error {
	_ = os.RemoveAll(dir)
	gitRun(w.t, filepath.Dir(dir), "clone", "-q", w.origin, dir)
	gitRun(w.t, dir, "checkout", "-q", "-b", job.Branch, job.BaseSHA)
	return nil
}

type testEnv struct {
	root, origin, base string
	prov               *hookedProvider
	eg                 *fakeEgress
	tok                *fakeTokens
	results            chan *Result
	cfg                Config
	setupSawToken      bool
	setupPhase         string
	mu                 sync.Mutex
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	root, err := os.MkdirTemp("/tmp", "gfr")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	e := &testEnv{root: root, tok: &fakeTokens{}, eg: &fakeEgress{phase: map[string]string{}}, results: make(chan *Result, 4)}
	for _, d := range []string{"work", "out", "run", "repos", "evidence", "bundle", "seed"} {
		if err := os.MkdirAll(filepath.Join(root, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// origin with a base commit, and the runner's mirror of it.
	seed := filepath.Join(root, "seed")
	gitRun(t, seed, "init", "-q")
	os.WriteFile(filepath.Join(seed, "README.md"), []byte("hello\n"), 0o644)
	gitRun(t, seed, "add", ".")
	gitRun(t, seed, "-c", "user.name=s", "-c", "user.email=s@example.com", "commit", "-q", "-m", "base")
	e.base = gitRun(t, seed, "rev-parse", "HEAD")
	e.origin = filepath.Join(root, "origin.git")
	gitRun(t, root, "clone", "-q", "--bare", seed, e.origin)
	gitRun(t, root, "clone", "-q", "--bare", e.origin, filepath.Join(root, "repos", "gf.git"))

	mp := sandbox.NewMemoryProvider(nil)
	runDir := filepath.Join(root, "run")
	mp.Handler = func(ctx context.Context, sb *sandbox.MemorySandbox, cmd []string, _ io.Reader, stdout, stderr io.Writer) (int, error) {
		args := mapMounts(sb.Spec, cmd)
		switch args[0] {
		case "go":
			_, err := os.Stat(filepath.Join(runDir, sb.Info.ID, "token", "run.jwt"))
			e.mu.Lock()
			e.setupSawToken = err == nil
			e.setupPhase = e.eg.currentPhase(sb.Info.ID)
			e.mu.Unlock()
			return 0, nil
		case "git":
			c := exec.CommandContext(ctx, "git", args[1:]...)
			c.Stdout, c.Stderr = stdout, stderr
			c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
			if err := c.Run(); err != nil {
				var ee *exec.ExitError
				if errors.As(err, &ee) {
					return ee.ExitCode(), nil
				}
				return 127, nil
			}
			return 0, nil
		}
		return 127, nil
	}
	e.prov = &hookedProvider{MemoryProvider: mp}
	e.cfg = Config{
		Provider: e.prov, Tokens: e.tok, Results: sinkResults{e.results},
		Evidence: DirEvidence{Root: filepath.Join(root, "evidence")},
		Egress:   e.eg,
		EgressIdentity: func(context.Context, *sandbox.Sandbox) (egress.Registration, error) {
			return egress.Registration{Subnets: []string{"10.77.0.0/28"}}, nil
		},
		Workspace: cloneWorkspace{t: t, origin: e.origin},
		Roots: Roots{Work: filepath.Join(root, "work"), Out: filepath.Join(root, "out"), Run: runDir,
			Bundle: filepath.Join(root, "bundle")},
		Images:     map[string]string{"go": "registry.example.com/goflow/sandbox-go:1"},
		GatewayURL: "http://gateway.factory.internal", MCPURL: "http://mcp.factory.internal/mcp",
		SandboxUID: -1,
		PushGate: &PushGate{Provider: e.prov, Image: "registry.example.com/goflow/gate:1", RepoDir: filepath.Join(root, "repos"),
			Pusher: &GitPusher{Remote: e.origin}, Rules: PushRules{RequireCoAuthoredBy: true}},
		LeaseEvery: time.Hour, MCPRenewEvery: time.Hour,
	}
	return e
}

// mapMounts rewrites sandbox paths in argv to their host bind sources.
func mapMounts(spec sandbox.Spec, cmd []string) []string {
	mounts := slices.Clone(spec.Mounts)
	sort.Slice(mounts, func(i, j int) bool { return len(mounts[i].Target) > len(mounts[j].Target) })
	out := make([]string, len(cmd))
	for i, a := range cmd {
		out[i] = a
		for _, m := range mounts {
			if m.Type != "bind" {
				continue
			}
			if a == m.Target || strings.HasPrefix(a, m.Target+"/") {
				out[i] = m.Source + strings.TrimPrefix(a, m.Target)
				break
			}
		}
	}
	return out
}

func (e *testEnv) job(id string) *Job {
	return &Job{ID: id, RunID: "run-" + id, Kind: "build", Role: "dev", Team: "dev2", HireKey: "H-dev2-1",
		Project: "GF", Mission: "GF-M1", Checkpoint: "cp01", Repo: "gf", Branch: "m/GF-M1--cp01", BaseSHA: e.base,
		Areas: []string{"pkg/**"}, Toolchain: "go", Prompt: "Build cp01.",
		Route:  &agenthost.Route{ID: "claude-route", Adapter: "anthropic", ModelID: "claude-x"},
		Budget: agenthost.Budget{MaxTurns: 10}, Settings: agenthost.Settings{Write: true}, MCPTools: []string{"post_handoff"},
		Push: true, Trailers: map[string]string{"Factory-Run": "run-" + id}, AuthorEmail: "h-dev2-1@agents.goflow.local"}
}

// agentConn connects to the run's event socket like goflow-agent-host does.
func agentConn(t *testing.T, e *testEnv, sb string) (net.Conn, *bufio.Reader, *agenthost.RunContext) {
	run := filepath.Join(e.cfg.Roots.Run, sb)
	data, err := os.ReadFile(filepath.Join(run, "context.json"))
	if err != nil {
		t.Error(err)
		return nil, nil, nil
	}
	rc, err := agenthost.ParseRunContext(data)
	if err != nil {
		t.Error(err)
		return nil, nil, nil
	}
	c, err := net.Dial("unix", filepath.Join(run, "events.sock"))
	if err != nil {
		t.Error(err)
		return nil, nil, nil
	}
	return c, bufio.NewReader(c), rc
}

func emit(c net.Conn, kind string, data any) {
	b, _ := json.Marshal(agenthost.Event{Kind: kind, Time: time.Now(), Data: data})
	c.Write(append(b, '\n'))
}

func commit(t *testing.T, dir, file, content, msg string) {
	if err := os.MkdirAll(filepath.Dir(filepath.Join(dir, file)), 0o755); err != nil {
		t.Error(err)
	}
	os.WriteFile(filepath.Join(dir, file), []byte(content), 0o644)
	gitRun(t, dir, "add", "-A")
	gitRun(t, dir, "-c", "user.name=agent", "-c", "user.email=h-dev2-1@agents.goflow.local", "commit", "-q", "-m", msg)
}

/* ───────────────────────── tests ───────────────────────── */

func TestRunnerJobEndToEnd(t *testing.T) {
	e := newEnv(t)
	var gotRC *agenthost.RunContext
	var tokenMode os.FileMode
	var pushCheckSeen string
	e.prov.onStart = func(sb string) {
		st, err := os.Stat(filepath.Join(e.cfg.Roots.Run, sb, "token", "run.jwt"))
		if err == nil {
			tokenMode = st.Mode().Perm()
		}
		c, br, rc := agentConn(t, e, sb)
		if c == nil {
			return
		}
		defer c.Close()
		gotRC = rc
		emit(c, agenthost.EventSessionStart, map[string]any{"role": "dev"})
		work := filepath.Join(e.cfg.Roots.Work, sb)
		commit(t, work, "pkg/hello.go", "package pkg\n", "feat: add hello\n\nFactory-Run: run-job-1\nCo-Authored-By: GoFlow Agent <agent@goflow.local>")
		out := filepath.Join(e.cfg.Roots.Out, sb)
		os.WriteFile(filepath.Join(out, "report.txt"), []byte("all good"), 0o644)
		os.Symlink("/etc/hosts", filepath.Join(out, "leak"))
		os.WriteFile(filepath.Join(e.cfg.Roots.Run, sb, "handoff.json"), []byte(`{"end_reason":"completed","posted":true}`), 0o644)
		// The runner forwards a push check when it sees the step event.
		emit(c, agenthost.EventStep, map[string]any{"step": 1})
		c.SetReadDeadline(time.Now().Add(2 * time.Second))
		line, _ := br.ReadString('\n')
		pushCheckSeen = line
		emit(c, agenthost.EventSessionEnd, map[string]any{"exit_code": 0, "end_reason": "completed"})
	}
	var events []string
	var evMu sync.Mutex
	var r *Runner
	e.cfg.OnEvent = func(job *Job, ev Event) {
		evMu.Lock()
		events = append(events, ev.Kind)
		evMu.Unlock()
		if ev.Kind == agenthost.EventStep {
			if err := r.ForwardPushCheck(job.ID, hooks.PushCheck{HeadSHA: "abc1234", Result: "fail"}); err != nil {
				t.Error(err)
			}
		}
	}
	q := queue.NewMemoryQueue(queue.Config{})
	e.cfg.Queue = q
	var err error
	r, err = New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	qj, _ := queue.NewJob(JobType, e.job("job-1"))
	if err := q.Enqueue(context.Background(), qj); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Serve(ctx) }()
	var res *Result
	select {
	case res = <-e.results:
	case <-time.After(30 * time.Second):
		t.Fatal("no result")
	}
	cancel()
	<-done

	if res.Status != StatusSucceeded || !res.Verified || res.ExitCode != 0 || res.EndReason != "completed" {
		t.Fatalf("result %+v", res)
	}
	if res.Push == nil || !res.Push.Pushed || res.Push.Rejected || len(res.Push.Commits) != 1 {
		t.Fatalf("push %+v", res.Push)
	}
	// The branch reached origin at the agent's head.
	if got := gitRun(t, e.origin, "rev-parse", "refs/heads/m/GF-M1--cp01"); got != res.Push.Head {
		t.Fatalf("origin head %s, want %s", got, res.Push.Head)
	}
	if string(res.Handoff) != `{"end_reason":"completed","posted":true}` {
		t.Fatalf("handoff %s", res.Handoff)
	}
	if !slices.Contains(res.Evidence, "report.txt") || slices.Contains(res.Evidence, "leak") {
		t.Fatalf("evidence %v", res.Evidence)
	}
	if b, _ := os.ReadFile(filepath.Join(e.root, "evidence", "gf-job-1", "report.txt")); string(b) != "all good" {
		t.Fatal("evidence not stored")
	}
	if tokenMode != 0o400 {
		t.Fatalf("token mode %v", tokenMode)
	}
	if gotRC == nil || gotRC.Gateway.RunTokenFile != "/run/factory/token/run.jwt" || gotRC.MCP.TokenFile != "/run/factory/token/mcp.jwt" ||
		gotRC.Route.ID != "claude-route" || len(gotRC.Settings.Stop.Commands) == 0 || gotRC.Events.Socket != "/run/factory/events.sock" {
		t.Fatalf("run context %+v", gotRC)
	}
	ctxJSON, _ := json.Marshal(gotRC)
	if strings.Contains(string(ctxJSON), "run-token-for") {
		t.Fatal("a token leaked into the run context")
	}
	if !strings.Contains(pushCheckSeen, `"push_check"`) || !strings.Contains(pushCheckSeen, "abc1234") {
		t.Fatalf("push check not forwarded: %q", pushCheckSeen)
	}
	e.mu.Lock()
	sawToken, phase := e.setupSawToken, e.setupPhase
	e.mu.Unlock()
	if sawToken || phase != egress.PhaseSetup {
		t.Fatalf("setup ran with token=%v in phase %q", sawToken, phase)
	}
	e.eg.mu.Lock()
	egLog := strings.Join(e.eg.log, " ")
	e.eg.mu.Unlock()
	if egLog != "register:gf-job-1:setup:build_go phase:gf-job-1:session unregister:gf-job-1" {
		t.Fatalf("egress calls %s", egLog)
	}
	e.tok.mu.Lock()
	minted, revoked := e.tok.minted, e.tok.revoked
	e.tok.mu.Unlock()
	if minted != 1 || revoked != 1 {
		t.Fatalf("tokens minted %d revoked %d", minted, revoked)
	}
	if _, err := os.Stat(filepath.Join(e.cfg.Roots.Run, "gf-job-1")); !os.IsNotExist(err) {
		t.Fatal("run folder not removed")
	}
	if list, _ := e.prov.List(context.Background(), nil); len(list) != 0 {
		t.Fatalf("sandboxes left: %v", list)
	}
	evMu.Lock()
	defer evMu.Unlock()
	if strings.Join(events, ",") != "session_start,step,session_end" {
		t.Fatalf("events %v", events)
	}
}

func TestPushGateRejects(t *testing.T) {
	e := newEnv(t)
	e.prov.onStart = func(sb string) {
		c, _, _ := agentConn(t, e, sb)
		if c == nil {
			return
		}
		defer c.Close()
		work := filepath.Join(e.cfg.Roots.Work, sb)
		commit(t, work, "factory/skills/evil.md", "do bad things", "chore: skill\n\nFactory-Run: run-job-2\nCo-Authored-By: a <a@b>")
		commit(t, work, "pkg/conf.go", "package pkg\nconst k = \"AKIAABCDEFGHIJKLMNOP\"\nconst t = \"run-token-for-run-job-2\"\n", "feat: conf")
		commit(t, work, "docs/x.md", "outside", "docs\n\nFactory-Run: run-job-2\nCo-Authored-By: a <a@b>\nFactory-Approval: yes")
		emit(c, agenthost.EventSessionEnd, map[string]any{"exit_code": 0, "end_reason": "completed"})
	}
	r, err := New(e.cfg)
	if err != nil {
		t.Fatal(err)
	}
	res := r.Handle(context.Background(), e.job("job-2"))
	if res.Status != StatusFailed || res.Cause != "push_rejected" || res.Push == nil || res.Push.Pushed {
		t.Fatalf("result %+v push %+v", res, res.Push)
	}
	failed := map[string]string{}
	for _, c := range res.Push.Checks {
		if c.Result != "pass" {
			failed[c.Name] = c.Detail
		}
	}
	for _, want := range []string{"governed_paths", "areas", "secret_scan", "trailers"} {
		if _, ok := failed[want]; !ok {
			t.Errorf("check %s did not fail: %+v", want, res.Push.Checks)
		}
	}
	if !strings.Contains(failed["secret_scan"], "the run's own token") || !strings.Contains(failed["trailers"], "Factory-Approval") {
		t.Fatalf("details %+v", failed)
	}
	if out, _ := exec.Command("git", "-C", e.origin, "branch", "--list", "m/*").Output(); len(out) != 0 {
		t.Fatalf("rejected branch reached origin: %s", out)
	}
}

func TestRunnerWallClock(t *testing.T) {
	e := newEnv(t)
	e.cfg.WallClock, e.cfg.Grace = 200*time.Millisecond, 2*time.Second
	e.prov.onStart = func(sb string) {
		c, br, _ := agentConn(t, e, sb)
		if c == nil {
			return
		}
		defer c.Close()
		emit(c, agenthost.EventSessionStart, nil)
		line, _ := br.ReadString('\n') // the runner's signal
		if !strings.Contains(line, `"wall_clock"`) {
			t.Errorf("signal %q", line)
		}
		emit(c, agenthost.EventSessionEnd, map[string]any{"exit_code": hooks.ExitWallClock, "end_reason": "wall_clock"})
	}
	r, _ := New(e.cfg)
	j := e.job("job-3")
	j.Push = false
	res := r.Handle(context.Background(), j)
	if res.Status != StatusFailed || res.EndReason != "wall_clock" || res.ExitCode != hooks.ExitWallClock || res.Cause != "agent_exit_wall_clock" {
		t.Fatalf("%+v", res)
	}
}

func TestRunnerLeaseLostPushesNothing(t *testing.T) {
	e := newEnv(t)
	e.cfg.LeaseEvery, e.cfg.Grace = 30*time.Millisecond, 200*time.Millisecond
	e.cfg.Lease = leaseFunc(func() error { return errors.New("timeout") })
	e.prov.onStart = func(sb string) {
		c, br, _ := agentConn(t, e, sb)
		if c == nil {
			return
		}
		defer c.Close()
		commit(t, filepath.Join(e.cfg.Roots.Work, sb), "pkg/a.go", "package pkg\n", "x\n\nFactory-Run: run-job-4\nCo-Authored-By: a <a@b>")
		emit(c, agenthost.EventSessionStart, nil)
		c.SetReadDeadline(time.Now().Add(3 * time.Second))
		_, _ = br.ReadString('\n') // fired; the agent ignores it
		time.Sleep(time.Second)
	}
	r, _ := New(e.cfg)
	res := r.Handle(context.Background(), e.job("job-4"))
	if res.Status != StatusLost || res.Push != nil {
		t.Fatalf("%+v", res)
	}
	if out, _ := exec.Command("git", "-C", e.origin, "branch", "--list", "m/*").Output(); len(out) != 0 {
		t.Fatal("a lost job pushed")
	}
}

func TestRunnerVerifyMismatchNeverStartsAgent(t *testing.T) {
	e := newEnv(t)
	e.prov.verifyErr = &sandbox.MismatchError{ID: "x", Diffs: []string{"user differs"}}
	r, _ := New(e.cfg)
	res := r.Handle(context.Background(), e.job("job-5"))
	if res.Status != StatusFailed || res.Cause != "sandbox_mismatch" || res.Verified {
		t.Fatalf("%+v", res)
	}
	e.prov.mu.Lock()
	started, destroyed := e.prov.started, slices.Clone(e.prov.destroyed)
	e.prov.mu.Unlock()
	if started != 0 || !slices.Contains(destroyed, "gf-job-5") {
		t.Fatalf("started %d destroyed %v", started, destroyed)
	}
	e.tok.mu.Lock()
	defer e.tok.mu.Unlock()
	if e.tok.revoked != 1 {
		t.Fatal("tokens not revoked")
	}
}

func TestDecideSpec(t *testing.T) {
	e := newEnv(t)
	r, _ := New(e.cfg)
	j := e.job("Job_6/X")
	spec, err := r.DecideSpec(j)
	if err != nil {
		t.Fatal(err)
	}
	if spec.Sandbox != "gf-job-6-x" || spec.NetworkMode != "goflow-net-gf-job-6-x" || spec.Network != "" || spec.User != sandbox.DefaultUser {
		t.Fatalf("%+v", spec)
	}
	targets := map[string]sandbox.Mount{}
	for _, m := range spec.Mounts {
		targets[m.Target] = m
	}
	if !targets["/run/factory"].ReadOnly || targets["/work"].ReadOnly || !targets["/opt/factory"].ReadOnly ||
		targets["/run/factory/events.sock"].Source == "" || targets["/run/factory/handoff.json"].ReadOnly {
		t.Fatalf("mounts %+v", spec.Mounts)
	}
	for k := range spec.Env {
		if sandbox.LooksLikeCredential(k) {
			t.Fatalf("credential env %s", k)
		}
	}
	e.cfg.Egress = nil
	r2, _ := New(e.cfg)
	spec2, _ := r2.DecideSpec(j)
	if spec2.Network != "none" || spec2.NetworkMode != "" {
		t.Fatalf("no egress must mean no network: %+v", spec2)
	}
	j.Toolchain = "cobol"
	if _, err := r.DecideSpec(j); err == nil {
		t.Fatal("unknown toolchain accepted")
	}
	j.Route = nil
	res := r.Handle(context.Background(), j)
	if res.Cause != "no_route" {
		t.Fatalf("%+v", res)
	}
}

func TestMCPRenewalWritesTokenAtomically(t *testing.T) {
	e := newEnv(t)
	e.cfg.MCPRenewEvery = 50 * time.Millisecond
	seen := make(chan string, 1)
	e.prov.onStart = func(sb string) {
		c, _, _ := agentConn(t, e, sb)
		if c == nil {
			return
		}
		defer c.Close()
		p := filepath.Join(e.cfg.Roots.Run, sb, "token", "mcp.jwt")
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			b, _ := os.ReadFile(p)
			if strings.HasPrefix(string(b), "mcp-token-2") {
				st, _ := os.Stat(p)
				seen <- fmt.Sprintf("%s %v", b, st.Mode().Perm())
				break
			}
			time.Sleep(20 * time.Millisecond)
		}
		emit(c, agenthost.EventSessionEnd, map[string]any{"exit_code": 0, "end_reason": "completed"})
	}
	r, _ := New(e.cfg)
	j := e.job("job-7")
	j.Push = false
	if res := r.Handle(context.Background(), j); res.Status != StatusSucceeded {
		t.Fatalf("%+v", res)
	}
	select {
	case s := <-seen:
		if !strings.HasSuffix(s, "-r--------") {
			t.Fatalf("renewed token %s", s)
		}
	default:
		t.Fatal("MCP token was not renewed")
	}
}

func TestTrailers(t *testing.T) {
	tr := Trailers("feat: x\n\nbody text\n\nFactory-Run: r1\nCo-Authored-By: A <a@b>\nFactory-Run: r2\n")
	if len(tr["factory-run"]) != 2 || tr["co-authored-by"][0] != "A <a@b>" {
		t.Fatalf("%v", tr)
	}
	if len(Trailers("subject only")) != 0 || len(Trailers("s\n\nnot a trailer line\nKey: v")) != 0 {
		t.Fatal("non-trailer paragraph parsed")
	}
}

func TestHTTPControlPlane(t *testing.T) {
	var paths []string
	var mu sync.Mutex
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.Method+" "+r.URL.Path+" "+r.Header.Get("Authorization"))
		mu.Unlock()
		switch {
		case strings.HasSuffix(r.URL.Path, "/tokens") && r.Method == http.MethodPost:
			io.WriteString(w, `{"run_token":"rt","mcp_token":"mt"}`)
		case strings.HasSuffix(r.URL.Path, "/mcp-token"):
			io.WriteString(w, `{"mcp_token":"mt2"}`)
		case strings.HasSuffix(r.URL.Path, "/lease"):
			w.WriteHeader(http.StatusConflict)
		default:
			w.WriteHeader(http.StatusNoContent)
		}
	}))
	defer srv.Close()
	c := &HTTPControlPlane{BaseURL: srv.URL, AuthHeader: func(context.Context) (string, error) { return "Bearer runner", nil }}
	ctx := context.Background()
	j := &Job{ID: "j1", RunID: "r1"}
	if tk, err := c.MintTokens(ctx, j, "gf-j1"); err != nil || tk.Run != "rt" || tk.MCP != "mt" {
		t.Fatalf("%+v %v", tk, err)
	}
	if m, _, err := c.RenewMCP(ctx, j); err != nil || m != "mt2" {
		t.Fatal(m, err)
	}
	if err := c.RenewLease(ctx, j); !errors.Is(err, ErrLeaseLost) {
		t.Fatal(err)
	}
	if err := c.Revoke(ctx, j); err != nil {
		t.Fatal(err)
	}
	if err := c.PostResult(ctx, &Result{JobID: "j1"}); err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(paths) != 5 || !strings.HasSuffix(paths[0], "Bearer runner") || !strings.Contains(paths[0], "/api/v1/runner/runs/r1/tokens") {
		t.Fatalf("%v", paths)
	}
}

func TestSandboxName(t *testing.T) {
	for in, want := range map[string]string{"Job_1": "gf-job-1", "--x--": "gf-x", strings.Repeat("a", 100): "gf-" + strings.Repeat("a", 60)} {
		if got := SandboxName(in); got != want {
			t.Errorf("%q: %q", in, got)
		}
	}
}

func TestBlobEvidence(t *testing.T) {
	fs, err := blob.NewFS(t.TempDir(), blob.FSOptions{})
	if err != nil {
		t.Fatal(err)
	}
	ev := BlobEvidence{Store: fs, Prefix: "factory/"}
	if err := ev.Put(context.Background(), "job-9", "shots/a.png", strings.NewReader("png"), 3); err != nil {
		t.Fatal(err)
	}
	data, _, err := blob.ReadAll(context.Background(), fs, "factory/runs/gf-job-9/out/shots/a.png")
	if err != nil || string(data) != "png" {
		t.Fatalf("%q %v", data, err)
	}
	if err := ev.Put(context.Background(), "job-9", "shots/a.png", strings.NewReader("png"), 3); err == nil {
		t.Fatal("evidence overwritten")
	}
}

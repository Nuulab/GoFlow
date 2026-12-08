package runner

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/factory/agenthost"
	"github.com/nuulab/goflow/pkg/factory/egress"
	"github.com/nuulab/goflow/pkg/factory/gate"
	"github.com/nuulab/goflow/pkg/factory/hooks"
	"github.com/nuulab/goflow/pkg/factory/sandbox"
	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/trace"
)

// Roots are the host directories the runner owns. Each job gets
// <root>/<sandbox> under Work, Out and Run (the sandbox policy's
// PerSandboxRoots should name all three).
type Roots struct {
	Work string `json:"work"`
	Out  string `json:"out"`
	Run  string `json:"run"`
	// Bundle is the role bundle (mounted read-only at /opt/factory).
	Bundle string `json:"bundle,omitempty"`
	// Cache is the offline dependency cache (mounted read-only at /cache).
	Cache string `json:"cache,omitempty"`
}

// Config configures a Runner.
type Config struct {
	Provider sandbox.Provider
	Queue    queue.Queue
	Tokens   TokenSource
	Lease    LeaseKeeper
	Results  ResultSink
	Evidence EvidenceStore
	// Egress registers sandboxes with the egress proxy (optional; without it
	// sandboxes get network "none").
	Egress Egress
	// EgressIdentity says how the proxy identifies a sandbox (its subnet or
	// address on its network). Required with Egress.
	EgressIdentity func(ctx context.Context, sb *sandbox.Sandbox) (egress.Registration, error)
	// NetworkPrefix names each sandbox's network ("goflow-net-").
	NetworkPrefix string
	PushGate      *PushGate
	Workspace     Workspace
	Roots         Roots
	// Images maps a toolchain to its sandbox image.
	Images map[string]string
	// Profiles maps a toolchain to its profile (gate.Profiles() when nil).
	Profiles map[string]gate.ToolchainProfile
	// AgentCommand starts the agent host inside the sandbox.
	AgentCommand []string
	// EventsFile uses /out/events.jsonl instead of the socket.
	EventsFile bool
	// Gateway and MCP are the URLs as seen from inside the sandbox.
	GatewayURL       string
	OpenAIGatewayURL string
	MCPURL           string
	LayaURL          string
	// Env is added to every sandbox (names must pass the sandbox policy).
	Env map[string]string
	// SandboxUID/GID own the run folder's files (-1: leave as the runner).
	SandboxUID, SandboxGID int
	// Limits.
	WallClock      time.Duration // default 90m (the job's budget overrides)
	Grace          time.Duration // after the stop signal (30s)
	StartTimeout   time.Duration // for the agent host to connect (2m)
	LeaseEvery     time.Duration // 1m
	MCPRenewEvery  time.Duration // 30m
	LeaseFailures  int           // 2
	SetupTimeout   time.Duration // 15m
	MaxEvidence    int64         // per file (64 MiB)
	Slots          int           // concurrent jobs (1)
	ReconcileEvery time.Duration // 5m
	// OnEvent sees every agent event (optional).
	OnEvent func(job *Job, ev Event)
	// SpecHook adjusts a decided Spec (optional).
	SpecHook func(spec *sandbox.Spec, job *Job)
	Logger   *slog.Logger
	Now      func() time.Time
}

// Runner runs factory jobs.
type Runner struct {
	cfg Config
	log *slog.Logger

	mu     sync.Mutex
	active map[string]*session
}

// session is one running job.
type session struct {
	job  *Job
	sb   string
	conn net.Conn
	wmu  sync.Mutex
}

// New checks the configuration and returns a Runner.
func New(cfg Config) (*Runner, error) {
	var errs []string
	if cfg.Provider == nil {
		errs = append(errs, "Provider is required")
	}
	if cfg.Tokens == nil {
		errs = append(errs, "Tokens is required")
	}
	if cfg.Roots.Work == "" || cfg.Roots.Out == "" || cfg.Roots.Run == "" {
		errs = append(errs, "Roots.Work, Roots.Out and Roots.Run are required")
	}
	if cfg.Egress != nil && cfg.EgressIdentity == nil {
		errs = append(errs, "EgressIdentity is required with Egress")
	}
	if cfg.GatewayURL == "" {
		errs = append(errs, "GatewayURL is required")
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("runner: %s", strings.Join(errs, "; "))
	}
	if cfg.Profiles == nil {
		cfg.Profiles = gate.Profiles()
	}
	if len(cfg.AgentCommand) == 0 {
		cfg.AgentCommand = []string{"goflow-agent-host", "-context", agenthost.DefaultContextFile, "-bundle", agenthost.DefaultBundleDir}
	}
	if cfg.NetworkPrefix == "" {
		cfg.NetworkPrefix = "goflow-net-"
	}
	def := func(d *time.Duration, v time.Duration) {
		if *d <= 0 {
			*d = v
		}
	}
	def(&cfg.WallClock, 90*time.Minute)
	def(&cfg.Grace, 30*time.Second)
	def(&cfg.StartTimeout, 2*time.Minute)
	def(&cfg.LeaseEvery, time.Minute)
	def(&cfg.MCPRenewEvery, 30*time.Minute)
	def(&cfg.SetupTimeout, 15*time.Minute)
	def(&cfg.ReconcileEvery, 5*time.Minute)
	if cfg.LeaseFailures <= 0 {
		cfg.LeaseFailures = 2
	}
	if cfg.MaxEvidence <= 0 {
		cfg.MaxEvidence = 64 << 20
	}
	if cfg.Slots <= 0 {
		cfg.Slots = 1
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	log := cfg.Logger
	if log == nil {
		log = slog.Default()
	}
	return &Runner{cfg: cfg, log: log, active: map[string]*session{}}, nil
}

var reNotName = regexp.MustCompile(`[^a-z0-9-]+`)

// SandboxName derives the sandbox name from a job id: "gf-" and the id,
// lower-cased, with anything else replaced, at most 63 characters.
func SandboxName(jobID string) string {
	n := "gf-" + strings.Trim(reNotName.ReplaceAllString(strings.ToLower(jobID), "-"), "-")
	if len(n) > 63 {
		n = strings.TrimRight(n[:63], "-")
	}
	return n
}

var reNotLabel = regexp.MustCompile(`[^A-Za-z0-9._:@-]+`)

func labelValue(s string) string {
	s = strings.TrimLeft(reNotLabel.ReplaceAllString(s, "-"), "-._:@")
	if len(s) > 128 {
		s = s[:128]
	}
	return s
}

func (r *Runner) wallClock(job *Job) time.Duration {
	if job.Budget.WallClockMinutes > 0 {
		return time.Duration(job.Budget.WallClockMinutes) * time.Minute
	}
	return r.cfg.WallClock
}

// DecideSpec decides a job's sandbox Spec: the toolchain's image, the
// hardening defaults of sandbox.NewSpec, the worktree read-write at /work,
// /out read-write, the run folder read-only at /run/factory with the
// handoff file and the event socket bound read-write over it, the bundle and
// the dependency cache read-only, and either no network or the sandbox's own
// network behind the egress proxy.
func (r *Runner) DecideSpec(job *Job) (sandbox.Spec, error) {
	sb := SandboxName(job.ID)
	image := r.cfg.Images[job.Toolchain]
	if image == "" {
		return sandbox.Spec{}, fmt.Errorf("runner: no image for toolchain %q", job.Toolchain)
	}
	key := regexp.MustCompile(`[^A-Za-z0-9._-]+`).ReplaceAllString(job.ID, "-")
	if len(key) > 120 {
		key = key[:120]
	}
	spec := sandbox.NewSpec(strings.TrimLeft(key, "-._"), sb, image, labelValue(job.ID))
	if v := labelValue(job.HireKey); v != "" {
		spec.Labels[sandbox.LabelHire] = v
	}
	if v := labelValue(job.Team); v != "" {
		spec.Labels[sandbox.LabelTeam] = v
	}
	if v := labelValue(job.Role); v != "" {
		spec.Labels[sandbox.LabelRole] = v
	}
	spec.Size = sandbox.Size{Preset: "medium"}
	if job.Size != "" {
		spec.Size = sandbox.Size{Preset: job.Size}
	}
	timeout := r.wallClock(job) + r.cfg.SetupTimeout + r.cfg.Grace + 5*time.Minute
	spec.TimeoutMs = timeout.Milliseconds()
	run := filepath.Join(r.cfg.Roots.Run, sb)
	spec.Mounts = append(spec.Mounts,
		sandbox.Mount{Type: "bind", Source: filepath.Join(r.cfg.Roots.Work, sb), Target: "/work"},
		sandbox.Mount{Type: "bind", Source: filepath.Join(r.cfg.Roots.Out, sb), Target: "/out"},
		sandbox.Mount{Type: "bind", Source: run, Target: "/run/factory", ReadOnly: true},
		sandbox.Mount{Type: "bind", Source: filepath.Join(run, "handoff.json"), Target: "/run/factory/handoff.json"},
	)
	if !r.cfg.EventsFile {
		spec.Mounts = append(spec.Mounts, sandbox.Mount{Type: "bind", Source: filepath.Join(run, "events.sock"), Target: "/run/factory/events.sock"})
	}
	if r.cfg.Roots.Bundle != "" {
		spec.Mounts = append(spec.Mounts, sandbox.Mount{Type: "bind", Source: r.cfg.Roots.Bundle, Target: "/opt/factory", ReadOnly: true})
	}
	if r.cfg.Roots.Cache != "" {
		spec.Mounts = append(spec.Mounts, sandbox.Mount{Type: "bind", Source: r.cfg.Roots.Cache, Target: "/cache", ReadOnly: true})
	}
	if r.cfg.Egress != nil {
		spec.Network, spec.NetworkMode = "", r.cfg.NetworkPrefix+sb
	}
	spec.Env["CI"] = "1"
	spec.Env["GOFLOW_RUN_CONTEXT"] = agenthost.DefaultContextFile
	if job.Toolchain == "go" {
		spec.Env["GOMODCACHE"] = "/home/agent/go/pkg/mod"
		spec.Env["GOCACHE"] = "/home/agent/.cache/go-build"
		spec.Env["GOFLAGS"] = "-mod=mod"
	}
	maps.Copy(spec.Env, r.cfg.Env)
	if r.cfg.SpecHook != nil {
		r.cfg.SpecHook(&spec, job)
	}
	return spec, spec.Validate()
}

// contextFor builds the run context the agent host reads.
func (r *Runner) contextFor(job *Job) *agenthost.RunContext {
	rc := &agenthost.RunContext{
		Role: job.Role, Team: job.Team, HireID: job.HireID, HireKey: job.HireKey, RunID: job.RunID, JobID: job.ID,
		JobKind: job.Kind, Mode: job.Mode, ProjectKey: job.Project, MissionKey: job.Mission, WorkOrderKey: job.WorkOrder,
		CheckpointKey: job.Checkpoint, Branch: job.Branch, BaseSHA: job.BaseSHA, Areas: job.Areas,
		OpenFindings: job.OpenFindings, Budget: job.Budget, Route: job.Route, Skills: job.Skills, LayaURL: r.cfg.LayaURL,
		Gateway: &agenthost.Gateway{BaseURL: r.cfg.GatewayURL, OpenAIBaseURL: r.cfg.OpenAIGatewayURL,
			RunTokenFile: "/run/factory/token/run.jwt"},
		Workdir: "/work", OutDir: "/out", Prompt: job.Prompt, HandoffFile: "/run/factory/handoff.json",
		Settings: job.Settings, ContextDir: "/run/factory/context",
	}
	if job.Route != nil {
		rc.Gateway.Model = job.Route.ID
	}
	if r.cfg.MCPURL != "" {
		rc.MCP = &agenthost.MCPConfig{URL: r.cfg.MCPURL, TokenFile: "/run/factory/token/mcp.jwt", Tools: job.MCPTools}
	}
	if r.cfg.EventsFile {
		rc.Events.File = "/out/events.jsonl"
	} else {
		rc.Events.Socket = "/run/factory/events.sock"
	}
	if len(rc.Settings.Stop.Commands) == 0 {
		if p, ok := r.cfg.Profiles[job.Toolchain]; ok {
			for _, c := range append(slices.Clone(p.Static), p.Unit...) {
				rc.Settings.Stop.Commands = append(rc.Settings.Stop.Commands, hooks.Command{Name: c.Name, Argv: c.Argv, FailOnOutput: c.FailOnOutput})
			}
		}
	}
	return rc
}

// Handle runs one job end to end and returns its result (also posted to the
// ResultSink). Cleanup (revoke, destroy, unregister) runs whatever happens.
func (r *Runner) Handle(ctx context.Context, job *Job) (res *Result) {
	sb := SandboxName(job.ID)
	res = &Result{JobID: job.ID, RunID: job.RunID, Sandbox: sb, Status: StatusFailed, ExitCode: -1, StartedAt: r.cfg.Now().UTC()}
	ctx, span := trace.Start(ctx, trace.KindJob, "runner.job", trace.WithAttrs(map[string]any{"job": job.ID, "role": job.Role, "sandbox": sb}))
	log := r.log.With("job", job.ID, "sandbox", sb)
	var cleanups []func()
	defer func() {
		if p := recover(); p != nil {
			res.Status, res.Cause, res.Error = StatusFailed, "runner_panic", fmt.Sprint(p)
		}
		for i := len(cleanups) - 1; i >= 0; i-- {
			cleanups[i]()
		}
		res.FinishedAt = r.cfg.Now().UTC()
		if r.cfg.Results != nil {
			pctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
			if err := r.cfg.Results.PostResult(pctx, res); err != nil {
				log.Error("post result", "error", err.Error())
			}
			cancel()
		}
		span.SetAttrs(map[string]any{"status": res.Status, "cause": res.Cause})
		var err error
		if res.Status != StatusSucceeded {
			err = fmt.Errorf("%s: %s", res.Status, res.Cause)
		}
		span.End(err)
	}()
	bg := func() context.Context { return context.WithoutCancel(ctx) }
	fail := func(cause string, err error) *Result {
		res.Cause = cause
		if err != nil {
			res.Error = err.Error()
			log.Error("job failed", "cause", cause, "error", err.Error())
		}
		return res
	}
	if job.Route == nil {
		return fail("no_route", errors.New("the job has no model route; the agent host would refuse to start"))
	}

	// Host folders.
	work, out, run := filepath.Join(r.cfg.Roots.Work, sb), filepath.Join(r.cfg.Roots.Out, sb), filepath.Join(r.cfg.Roots.Run, sb)
	if r.cfg.Workspace != nil {
		if err := r.cfg.Workspace.Prepare(ctx, job, work); err != nil {
			return fail("workspace", err)
		}
	} else if st, err := os.Stat(work); err != nil || !st.IsDir() {
		return fail("workspace", fmt.Errorf("worktree %s does not exist", work))
	}
	_ = os.RemoveAll(run)
	if err := r.prepareDirs(out, run); err != nil {
		return fail("folders", err)
	}
	cleanups = append(cleanups, func() { _ = os.RemoveAll(run) })
	var events net.Listener
	if !r.cfg.EventsFile {
		ln, err := net.Listen("unix", filepath.Join(run, "events.sock"))
		if err != nil {
			return fail("events", err)
		}
		_ = os.Chmod(filepath.Join(run, "events.sock"), 0o666)
		events = ln
		cleanups = append(cleanups, func() { ln.Close() })
	}

	// Tokens (once per run).
	tokens, err := r.cfg.Tokens.MintTokens(ctx, job, sb)
	if err != nil {
		return fail("tokens", err)
	}
	cleanups = append(cleanups, func() {
		if err := r.cfg.Tokens.Revoke(bg(), job); err != nil {
			log.Warn("revoke tokens", "error", err.Error())
		}
	})

	// Spec, create, verify.
	spec, err := r.DecideSpec(job)
	if err != nil {
		return fail("spec", err)
	}
	info, err := r.cfg.Provider.Create(ctx, spec)
	if err != nil {
		if errors.Is(err, sandbox.ErrRefused) {
			return fail("sandbox_refused", err)
		}
		return fail("sandbox_create", err)
	}
	cleanups = append(cleanups, func() {
		if err := r.cfg.Provider.Destroy(bg(), sb); err != nil {
			log.Error("destroy sandbox", "error", err.Error())
		}
	})
	if err := r.cfg.Provider.Verify(ctx, sb, spec); err != nil {
		return fail("sandbox_mismatch", err)
	}
	res.Verified = true

	// Egress: setup phase, setup step, session phase.
	prof := r.cfg.Profiles[job.Toolchain]
	if r.cfg.Egress != nil {
		reg, err := r.cfg.EgressIdentity(ctx, info)
		if err != nil {
			return fail("egress_identity", err)
		}
		reg.Sandbox, reg.Hire, reg.Team, reg.Role, reg.JobKind, reg.Image = sb, job.HireKey, job.Team, job.Role, job.Kind, spec.Image
		reg.Phase, reg.JobHosts = egress.PhaseSetup, job.JobHosts
		if reg.Profile == "" {
			reg.Profile = prof.EgressProfile
		}
		if err := r.cfg.Egress.Register(ctx, reg); err != nil {
			return fail("egress_register", err)
		}
		cleanups = append(cleanups, func() { _ = r.cfg.Egress.Unregister(bg(), sb) })
	}
	if err := r.setup(ctx, sb, prof); err != nil {
		return fail("setup_failed", err)
	}
	if r.cfg.Egress != nil {
		if err := r.cfg.Egress.SetPhase(ctx, sb, egress.PhaseSession); err != nil {
			return fail("egress_phase", err)
		}
	}

	// Run folder: context and tokens, after setup so setup never sees them.
	if err := r.writeRunFolder(run, job, tokens); err != nil {
		return fail("run_folder", err)
	}

	// Start the agent host and supervise it.
	if _, err := r.cfg.Provider.Start(ctx, sb, r.cfg.AgentCommand, sandbox.StartOptions{WorkDir: "/work"}); err != nil {
		return fail("agent_start", err)
	}
	sess := &session{job: job, sb: sb}
	r.mu.Lock()
	r.active[sb] = sess
	r.mu.Unlock()
	cleanups = append(cleanups, func() {
		r.mu.Lock()
		delete(r.active, sb)
		r.mu.Unlock()
	})
	outcome := r.supervise(ctx, sess, events, filepath.Join(out, "events.jsonl"), run)
	res.Events, res.ExitCode, res.EndReason = outcome.events, outcome.exitCode, outcome.endReason
	if data, err := readRegular(filepath.Join(run, "handoff.json"), 4<<20); err == nil && len(data) > 0 && json.Valid(data) {
		res.Handoff = data
	}

	// Evidence.
	if r.cfg.Evidence != nil {
		names, err := r.uploadEvidence(ctx, job, out)
		res.Evidence = names
		if err != nil {
			log.Warn("evidence upload", "error", err.Error())
		}
	}
	switch {
	case outcome.lost:
		res.Status, res.Cause = StatusLost, "lease_lost"
		return res
	case outcome.err != nil:
		return fail(outcome.cause, outcome.err)
	case ctx.Err() != nil:
		res.Status, res.Cause = StatusCancelled, "cancelled"
		return res
	}

	// Push gate: the agent sandbox is destroyed first; the export runs in
	// its own offline container.
	if job.Push && r.cfg.PushGate != nil {
		_ = r.cfg.Provider.Destroy(ctx, sb)
		rep, err := r.cfg.PushGate.Run(ctx, PushInput{Job: job, Sandbox: sb, WorkDir: work, OutDir: out,
			Secrets: []string{tokens.Run, tokens.MCP}, Key: spec.Key + "-push"})
		res.Push = rep
		if err != nil {
			return fail("push_gate", err)
		}
		if rep != nil && !rep.Pushed && rep.Rejected {
			return fail("push_rejected", errors.New(rep.Summary()))
		}
	}
	if res.ExitCode == hooks.ExitDone || res.ExitCode == hooks.ExitBlocked {
		res.Status = StatusSucceeded
	} else {
		res.Cause = "agent_exit_" + outcome.endReason
	}
	return res
}

func (r *Runner) prepareDirs(out, run string) error {
	if err := os.MkdirAll(out, 0o777); err != nil {
		return err
	}
	_ = os.Chmod(out, 0o777) // the sandbox user writes evidence here
	for _, d := range []string{run, filepath.Join(run, "token"), filepath.Join(run, "context")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return err
		}
	}
	// The handoff file must exist to be bind-mounted, writable by the
	// sandbox user.
	if err := os.WriteFile(filepath.Join(run, "handoff.json"), nil, 0o666); err != nil {
		return err
	}
	_ = os.Chmod(filepath.Join(run, "handoff.json"), 0o666)
	return r.chown(filepath.Join(run, "handoff.json"))
}

func (r *Runner) chown(p string) error {
	if r.cfg.SandboxUID < 0 || (r.cfg.SandboxUID == 0 && r.cfg.SandboxGID == 0) {
		return nil
	}
	return os.Lchown(p, r.cfg.SandboxUID, r.cfg.SandboxGID)
}

// setup runs the toolchain's setup commands (dependency fetch).
func (r *Runner) setup(ctx context.Context, sb string, prof gate.ToolchainProfile) error {
	for _, c := range prof.Setup {
		res, err := r.cfg.Provider.Exec(ctx, sb, c.Argv, sandbox.ExecOptions{WorkDir: "/work", Timeout: r.cfg.SetupTimeout})
		if err != nil {
			return fmt.Errorf("%s: %w", c.Name, err)
		}
		if res.TimedOut || res.ExitCode != 0 {
			return fmt.Errorf("%s: exit %d: %s", c.Name, res.ExitCode, strings.TrimSpace(string(res.Stderr)))
		}
	}
	return nil
}

// writeRunFolder writes context.json and the tokens (0400).
func (r *Runner) writeRunFolder(run string, job *Job, t Tokens) error {
	rc := r.contextFor(job)
	if err := hooks.WriteJSONAtomic(filepath.Join(run, "context.json"), rc, 0o444); err != nil {
		return err
	}
	if err := writeSecret(filepath.Join(run, "token", "run.jwt"), t.Run); err != nil {
		return err
	}
	if t.MCP != "" {
		if err := writeSecret(filepath.Join(run, "token", "mcp.jwt"), t.MCP); err != nil {
			return err
		}
	}
	for _, p := range []string{filepath.Join(run, "token", "run.jwt"), filepath.Join(run, "token", "mcp.jwt")} {
		if _, err := os.Lstat(p); err == nil {
			if err := r.chown(p); err != nil {
				return err
			}
		}
	}
	return nil
}

// writeSecret writes a token file with mode 0400, atomically (temp + rename).
func writeSecret(path, value string) error {
	tmp := fmt.Sprintf("%s.%s.tmp", path, randHex(6))
	f, err := os.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o400)
	if err != nil {
		return err
	}
	_, werr := f.WriteString(value)
	cerr := f.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp)
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

type supervision struct {
	events    int
	exitCode  int
	endReason string
	lost      bool
	cause     string
	err       error
}

// supervise reads the event stream until the session ends, renewing the
// lease and the MCP token and enforcing the wall clock.
func (r *Runner) supervise(ctx context.Context, sess *session, ln net.Listener, eventsFile, run string) (out supervision) {
	job := sess.job
	out.exitCode = -1
	wall := r.wallClock(job)
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	lines := make(chan []byte, 64)
	readErr := make(chan error, 1)

	if ln != nil {
		go func() {
			if ul, ok := ln.(*net.UnixListener); ok {
				_ = ul.SetDeadline(time.Now().Add(r.cfg.StartTimeout))
			}
			c, err := ln.Accept()
			if err != nil {
				readErr <- fmt.Errorf("the agent host did not connect: %w", err)
				return
			}
			r.mu.Lock()
			sess.conn = c
			r.mu.Unlock()
			go func() { <-ctx.Done(); c.Close() }()
			sc := bufio.NewScanner(c)
			sc.Buffer(make([]byte, 64<<10), 4<<20)
			for sc.Scan() {
				lines <- append([]byte(nil), sc.Bytes()...)
			}
			readErr <- sc.Err()
		}()
	} else {
		go tailFile(ctx, eventsFile, lines, readErr)
	}

	lease := time.NewTicker(r.cfg.LeaseEvery)
	defer lease.Stop()
	mcpT := time.NewTicker(r.cfg.MCPRenewEvery)
	defer mcpT.Stop()
	wallT := time.NewTimer(wall)
	defer wallT.Stop()
	var graceC <-chan time.Time
	leaseFails := 0
	signal := func(reason string) {
		if err := r.Send(sess.sb, agenthost.MsgSignal, map[string]string{"signal": reason}); err != nil {
			_ = r.cfg.Provider.Destroy(context.WithoutCancel(ctx), sess.sb)
		}
		graceC = time.After(r.cfg.Grace)
	}
	for {
		select {
		case line := <-lines:
			var ev Event
			if json.Unmarshal(line, &ev) != nil {
				continue
			}
			out.events++
			if r.cfg.OnEvent != nil {
				r.cfg.OnEvent(job, ev)
			}
			if ev.Kind == agenthost.EventSessionEnd {
				var d struct {
					ExitCode  int    `json:"exit_code"`
					EndReason string `json:"end_reason"`
				}
				b, _ := json.Marshal(ev.Data)
				_ = json.Unmarshal(b, &d)
				out.exitCode, out.endReason = d.ExitCode, d.EndReason
				return out
			}
		case err := <-readErr:
			if out.exitCode < 0 {
				out.cause, out.err = "agent_lost", fmt.Errorf("event stream ended without session_end: %v", err)
				if err == nil {
					out.err = errors.New("event stream ended without session_end")
				}
			}
			return out
		case <-lease.C:
			if r.cfg.Lease == nil {
				continue
			}
			if err := r.cfg.Lease.RenewLease(ctx, job); err != nil {
				leaseFails++
				r.log.Warn("lease renewal failed", "job", job.ID, "failures", leaseFails, "error", err.Error())
				if errors.Is(err, ErrLeaseLost) || leaseFails >= r.cfg.LeaseFailures {
					out.lost = true
					signal(hooks.EndFired)
				}
			} else {
				leaseFails = 0
			}
		case <-mcpT.C:
			if tok, _, err := r.cfg.Tokens.RenewMCP(ctx, job); err != nil {
				r.log.Warn("MCP token renewal failed", "job", job.ID, "error", err.Error())
			} else if err := writeSecret(filepath.Join(run, "token", "mcp.jwt"), tok); err != nil {
				r.log.Warn("MCP token write failed", "job", job.ID, "error", err.Error())
			} else {
				_ = r.chown(filepath.Join(run, "token", "mcp.jwt"))
			}
		case <-wallT.C:
			out.endReason = hooks.EndWallClock
			signal(hooks.EndWallClock)
		case <-graceC:
			_ = r.cfg.Provider.Destroy(context.WithoutCancel(ctx), sess.sb)
			if out.lost {
				return out
			}
			out.cause, out.err = "wall_clock", fmt.Errorf("the agent did not stop within %s of the signal", r.cfg.Grace)
			out.exitCode = hooks.ExitWallClock
			return out
		case <-ctx.Done():
			_ = r.Send(sess.sb, agenthost.MsgSignal, map[string]string{"signal": hooks.EndFired})
			return out
		}
	}
}

// tailFile follows an events file (the file mode).
func tailFile(ctx context.Context, path string, lines chan<- []byte, done chan<- error) {
	var off int64
	var partial []byte
	for {
		if f, err := os.Open(path); err == nil {
			if st, err := f.Stat(); err == nil && st.Mode().IsRegular() && st.Size() > off {
				_, _ = f.Seek(off, io.SeekStart)
				data, _ := io.ReadAll(io.LimitReader(f, 4<<20))
				off += int64(len(data))
				partial = append(partial, data...)
				for {
					i := slices.Index(partial, '\n')
					if i < 0 {
						break
					}
					lines <- append([]byte(nil), partial[:i]...)
					partial = partial[i+1:]
				}
			}
			f.Close()
		}
		select {
		case <-ctx.Done():
			done <- ctx.Err()
			return
		case <-time.After(200 * time.Millisecond):
		}
	}
}

// Send writes one message to a running sandbox's agent host (a push_check
// result, a signal).
func (r *Runner) Send(sb, kind string, data any) error {
	r.mu.Lock()
	sess := r.active[sb]
	var conn net.Conn
	if sess != nil {
		conn = sess.conn
	}
	r.mu.Unlock()
	if conn == nil {
		return fmt.Errorf("runner: no event connection for %s", sb)
	}
	b, err := json.Marshal(map[string]any{"kind": kind, "data": data})
	if err != nil {
		return err
	}
	sess.wmu.Lock()
	defer sess.wmu.Unlock()
	_ = conn.SetWriteDeadline(time.Now().Add(5 * time.Second))
	_, err = conn.Write(append(b, '\n'))
	return err
}

// ForwardPushCheck sends a push_check result to the job's agent host, where
// the stop hook reads it.
func (r *Runner) ForwardPushCheck(jobID string, pc hooks.PushCheck) error {
	return r.Send(SandboxName(jobID), agenthost.MsgPushCheck, pc)
}

// uploadEvidence uploads every regular file under out (no symlinks, no
// special files, at most MaxEvidence bytes each).
func (r *Runner) uploadEvidence(ctx context.Context, job *Job, out string) ([]string, error) {
	var names []string
	var errs []error
	err := filepath.WalkDir(out, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() {
			return nil
		}
		rel, _ := filepath.Rel(out, p)
		rel = filepath.ToSlash(rel)
		if strings.HasPrefix(rel, ".push/") {
			return nil
		}
		f, err := openRegular(p)
		if err != nil {
			errs = append(errs, err)
			return nil
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || st.Size() > r.cfg.MaxEvidence {
			errs = append(errs, fmt.Errorf("%s: skipped (size %d)", rel, st.Size()))
			return nil
		}
		if err := r.cfg.Evidence.Put(ctx, job.ID, rel, f, st.Size()); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", rel, err))
			return nil
		}
		names = append(names, rel)
		return nil
	})
	return names, errors.Join(append(errs, err)...)
}

// Serve pulls jobs from the queue until ctx ends, running up to Slots at
// once, and reconciles sandboxes every ReconcileEvery.
func (r *Runner) Serve(ctx context.Context) error {
	if r.cfg.Queue == nil {
		return errors.New("runner: no queue")
	}
	slots := make(chan struct{}, r.cfg.Slots)
	var wg sync.WaitGroup
	defer wg.Wait()
	rec := time.NewTicker(r.cfg.ReconcileEvery)
	defer rec.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-rec.C:
			if reaped, err := r.Reconcile(ctx); err != nil {
				r.log.Warn("reconcile", "error", err.Error())
			} else if len(reaped) > 0 {
				r.log.Info("reaped sandboxes", "ids", reaped)
			}
		case slots <- struct{}{}:
			qj, err := r.cfg.Queue.Dequeue(ctx, 5*time.Second)
			if err != nil || qj == nil {
				<-slots
				if errors.Is(err, queue.ErrQueueClosed) {
					return err
				}
				continue
			}
			if qj.Type != JobType {
				r.log.Warn("ignoring a job of another type", "type", qj.Type, "id", qj.ID)
				_ = r.cfg.Queue.Enqueue(ctx, qj)
				<-slots
				continue
			}
			var job Job
			if err := qj.UnmarshalPayload(&job); err != nil {
				r.log.Error("bad job payload", "id", qj.ID, "error", err.Error())
				<-slots
				continue
			}
			if job.ID == "" {
				job.ID = qj.ID
			}
			wg.Add(1)
			go func() {
				defer wg.Done()
				defer func() { <-slots }()
				r.Handle(ctx, &job)
			}()
		}
	}
}

// Reconcile destroys every managed sandbox this runner is not running, and
// every sandbox past its timeout.
func (r *Runner) Reconcile(ctx context.Context) ([]string, error) {
	r.mu.Lock()
	live := make([]string, 0, len(r.active))
	for sb := range r.active {
		live = append(live, sb)
	}
	r.mu.Unlock()
	return r.cfg.Provider.Reap(ctx, sandbox.ReapOptions{Orphans: true, Expired: true, Live: live,
		Labels: map[string]string{sandbox.LabelManaged: "true"}})
}

package sandbox

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/integrations/e2b"
	"github.com/nuulab/goflow/pkg/trace"
)

// E2BConfig configures an E2BProvider.
type E2BConfig struct {
	// Client is the E2B API client (pkg/integrations/e2b).
	Client *e2b.Client
	// Templates are the E2B templates a spec's image may name. Empty: none.
	Templates []string
	// AllowNetwork accepts specs whose network cannot be enforced: a hosted
	// sandbox always has outbound internet, so network "none" and the
	// egress-only networkMode are not honoured. Off by default.
	AllowNetwork bool
}

// E2BProvider runs sandboxes on E2B's hosted service behind the Provider
// interface. A hosted sandbox is outside the host's control: user,
// capabilities, limits, mounts and network are E2B's, not the caller's, and
// Verify can only confirm the sandbox exists with the right template. See
// Capabilities. Do not use a hosted provider for agent work; use this one
// for low-risk code execution only.
type E2BProvider struct {
	cfg E2BConfig

	mu    sync.Mutex
	boxes map[string]*e2bBox
	now   func() time.Time
}

type e2bBox struct {
	info Sandbox
	sb   *e2b.Sandbox
}

// NewE2BProvider returns a provider over cfg.Client.
func NewE2BProvider(cfg E2BConfig) (*E2BProvider, error) {
	if cfg.Client == nil {
		return nil, fmt.Errorf("sandbox: e2b provider needs a client")
	}
	return &E2BProvider{cfg: cfg, boxes: map[string]*e2bBox{}, now: time.Now}, nil
}

// Name implements Provider.
func (e *E2BProvider) Name() string { return ProviderE2B }

// Capabilities implements Provider.
func (e *E2BProvider) Capabilities() Capabilities {
	return Capabilities{
		Provider: ProviderE2B, Verify: VerifyLimited,
		Reap: true,
		Notes: []string{
			"hosted: user, capabilities, resource limits and read-only root are E2B's own, not set by a Spec",
			"no host mounts: a spec with a bind mount is refused",
			"network is not enforced: specs are refused unless AllowNetwork",
			"exec output is returned when the command ends, not streamed",
			"Logs is not supported; List and Reap see only sandboxes this process created",
		},
	}
}

func (e *E2BProvider) check(spec Spec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	var r []string
	if spec.Provider != ProviderE2B {
		r = append(r, fmt.Sprintf("provider %q: this is the e2b provider", spec.Provider))
	}
	if !slices.Contains(e.cfg.Templates, spec.Image) {
		r = append(r, fmt.Sprintf("image %q: not an allowed E2B template", spec.Image))
	}
	for i, m := range spec.Mounts {
		if m.Type == "bind" {
			r = append(r, fmt.Sprintf("mounts[%d]: a hosted sandbox cannot mount host paths", i))
		}
	}
	if !e.cfg.AllowNetwork {
		r = append(r, "network: a hosted sandbox always has internet; set AllowNetwork to accept that")
	}
	if spec.Runtime != "" {
		r = append(r, "runtime: not selectable on E2B")
	}
	if len(r) > 0 {
		return &RefusedError{Reasons: r}
	}
	return nil
}

// Create implements Provider.
func (e *E2BProvider) Create(ctx context.Context, spec Spec) (out *Sandbox, err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.create", ProviderE2B, spec.Sandbox, spec.Image, nil)
	defer func() { span.End(err) }()
	if err := e.check(spec); err != nil {
		return nil, err
	}
	e.mu.Lock()
	if b, ok := e.boxes[spec.Sandbox]; ok {
		e.mu.Unlock()
		if b.info.Key != spec.Key {
			return nil, fmt.Errorf("%w: %s", ErrExists, spec.Sandbox)
		}
		if err := e.Verify(ctx, spec.Sandbox, spec); err != nil {
			return nil, err
		}
		info := b.info
		return &info, nil
	}
	e.mu.Unlock()

	meta := maps.Clone(spec.Labels)
	meta[LabelManaged], meta[LabelKey], meta[LabelProvider] = "true", spec.Key, ProviderE2B
	sb, err := e.cfg.Client.CreateSandbox(ctx, e2b.CreateSandboxOptions{
		Template: spec.Image,
		Timeout:  time.Duration(spec.TimeoutMs) * time.Millisecond,
		Metadata: meta,
	})
	if err != nil {
		return nil, fmt.Errorf("sandbox: e2b create: %w", err)
	}
	now := e.now().UTC()
	b := &e2bBox{sb: sb, info: Sandbox{
		ID: spec.Sandbox, Key: spec.Key, Provider: ProviderE2B, ContainerID: sb.ID, Image: spec.Image,
		State: StateStarted, Labels: meta, CreatedAt: now,
		ExpiresAt: now.Add(time.Duration(spec.TimeoutMs) * time.Millisecond),
	}}
	e.mu.Lock()
	e.boxes[spec.Sandbox] = b
	e.mu.Unlock()
	if err := e.Verify(ctx, spec.Sandbox, spec); err != nil {
		_ = e.Destroy(context.WithoutCancel(ctx), spec.Sandbox)
		return nil, err
	}
	b.info.Verified = true
	info := b.info
	return &info, nil
}

func (e *E2BProvider) get(id string) (*e2bBox, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	b, ok := e.boxes[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return b, nil
}

// shellQuote quotes one argument for /bin/sh.
func shellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("-_./=:,@+", r))
	}) < 0 {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func shellCommand(cmd []string, env map[string]string, workdir string) string {
	var b strings.Builder
	if workdir != "" {
		b.WriteString("cd " + shellQuote(workdir) + " && ")
	}
	if len(env) > 0 {
		b.WriteString("env ")
		for _, k := range sortedKeys(env) {
			b.WriteString(shellQuote(k+"="+env[k]) + " ")
		}
	}
	for i, a := range cmd {
		if i > 0 {
			b.WriteByte(' ')
		}
		b.WriteString(shellQuote(a))
	}
	return b.String()
}

// Start implements Provider.
func (e *E2BProvider) Start(ctx context.Context, id string, cmd []string, opts StartOptions) (pid string, err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.start", ProviderE2B, id, "", cmd)
	defer func() { span.End(err) }()
	if err := checkExecInput(cmd, opts.Env, opts.WorkDir); err != nil {
		return "", err
	}
	b, err := e.get(id)
	if err != nil {
		return "", err
	}
	line := "nohup " + shellCommand(cmd, opts.Env, opts.WorkDir) + " >>/tmp/goflow-start.log 2>&1 & echo $!"
	res, err := b.sb.RunBash(ctx, line)
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(res.Stdout), nil
}

// Exec implements Provider. Output arrives when the command ends.
func (e *E2BProvider) Exec(ctx context.Context, id string, cmd []string, opts ExecOptions) (res *ExecResult, err error) {
	ctx, span := startSpan(ctx, trace.KindTool, "sandbox.exec", ProviderE2B, id, "", cmd)
	defer func() { span.End(err) }()
	if err := checkExecInput(cmd, opts.Env, opts.WorkDir); err != nil {
		return nil, err
	}
	if opts.Stdin != nil {
		return nil, fmt.Errorf("%w: stdin on e2b", ErrUnsupported)
	}
	b, err := e.get(id)
	if err != nil {
		return nil, err
	}
	timeout := opts.Timeout
	if timeout <= 0 {
		timeout = DefaultExecTimeout
	}
	limit := opts.MaxOutputBytes
	if limit <= 0 {
		limit = DefaultMaxOutputBytes
	}
	ectx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	start := time.Now()
	r, err := b.sb.RunBash(ectx, shellCommand(cmd, opts.Env, opts.WorkDir))
	if err != nil {
		if ectx.Err() != nil && ctx.Err() == nil {
			return &ExecResult{ExitCode: -1, TimedOut: true, Duration: time.Since(start)}, nil
		}
		return nil, err
	}
	stdout, stderr := &capBuffer{limit: limit}, &capBuffer{limit: limit}
	_, _ = teeWriter(stdout, opts.Stdout).Write([]byte(r.Stdout))
	_, _ = teeWriter(stderr, opts.Stderr).Write([]byte(r.Stderr))
	return &ExecResult{ExitCode: r.ExitCode, Stdout: stdout.Bytes(), Stderr: stderr.Bytes(),
		Truncated: stdout.truncated || stderr.truncated, Duration: time.Since(start)}, nil
}

// WriteFile implements Provider.
func (e *E2BProvider) WriteFile(ctx context.Context, id, p string, data []byte, _ fs.FileMode) error {
	if err := checkSandboxPath(p); err != nil {
		return err
	}
	if len(data) > MaxFileSize {
		return fmt.Errorf("sandbox: %s: file larger than %d bytes", p, MaxFileSize)
	}
	b, err := e.get(id)
	if err != nil {
		return err
	}
	return b.sb.WriteFile(ctx, p, data)
}

// ReadFile implements Provider.
func (e *E2BProvider) ReadFile(ctx context.Context, id, p string) ([]byte, error) {
	if err := checkSandboxPath(p); err != nil {
		return nil, err
	}
	b, err := e.get(id)
	if err != nil {
		return nil, err
	}
	data, err := b.sb.ReadFile(ctx, p)
	if err != nil {
		return nil, err
	}
	if len(data) > MaxFileSize {
		return nil, fmt.Errorf("sandbox: %s: file larger than %d bytes", p, MaxFileSize)
	}
	return data, nil
}

// Logs implements Provider: not supported.
func (e *E2BProvider) Logs(context.Context, string, LogOptions) (io.ReadCloser, error) {
	return nil, fmt.Errorf("%w: logs on e2b", ErrUnsupported)
}

// Inspect implements Provider.
func (e *E2BProvider) Inspect(_ context.Context, id string) (*Sandbox, error) {
	b, err := e.get(id)
	if err != nil {
		return nil, err
	}
	info := b.info
	return &info, nil
}

// Verify implements Provider at the limited level: a Spec passes the
// provider's checks, and E2B still knows the sandbox with that template.
func (e *E2BProvider) Verify(ctx context.Context, id string, spec Spec) (err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.verify", ProviderE2B, id, spec.Image, nil)
	defer func() { span.End(err) }()
	if err := e.check(spec); err != nil {
		return err
	}
	b, err := e.get(id)
	if err != nil {
		return err
	}
	var diffs []string
	if spec.Sandbox != id || b.info.Key != spec.Key {
		diffs = append(diffs, "sandbox or key differs")
	}
	remote, err := e.cfg.Client.GetSandbox(ctx, b.sb.ID)
	if err != nil {
		diffs = append(diffs, "e2b: "+err.Error())
	} else if remote.Template != "" && remote.Template != spec.Image {
		diffs = append(diffs, fmt.Sprintf("template: %q, want %q", remote.Template, spec.Image))
	}
	if len(diffs) > 0 {
		return &MismatchError{ID: id, Diffs: diffs}
	}
	return nil
}

// Destroy implements Provider.
func (e *E2BProvider) Destroy(ctx context.Context, id string) (err error) {
	ctx, span := startSpan(ctx, trace.KindInternal, "sandbox.destroy", ProviderE2B, id, "", nil)
	defer func() { span.End(err) }()
	b, err := e.get(id)
	if err != nil {
		return nil
	}
	if err := b.sb.Kill(ctx); err != nil {
		return fmt.Errorf("sandbox: e2b kill: %w", err)
	}
	e.mu.Lock()
	delete(e.boxes, id)
	e.mu.Unlock()
	return nil
}

// List implements Provider (sandboxes this provider created).
func (e *E2BProvider) List(_ context.Context, labels map[string]string) ([]*Sandbox, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	var out []*Sandbox
	for _, id := range sortedKeys(e.boxes) {
		if b := e.boxes[id]; hasLabels(b.info.Labels, labels) {
			info := b.info
			out = append(out, &info)
		}
	}
	return out, nil
}

// Reap implements Provider.
func (e *E2BProvider) Reap(ctx context.Context, opts ReapOptions) ([]string, error) {
	list, _ := e.List(ctx, opts.Labels)
	return reapList(ctx, e.now(), list, opts, e.Destroy)
}

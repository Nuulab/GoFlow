package sandbox

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

// ExecFunc runs a command in a MemoryProvider sandbox. It writes output to
// stdout and stderr and returns the exit code.
type ExecFunc func(ctx context.Context, sb *MemorySandbox, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error)

// MemoryProvider is an in-process fake: it checks specs exactly like a real
// provider (Validate and, when set, the Policy) but runs nothing. Files live
// in a map; commands go to Handler (a few builtins by default). Use it in tests
// and in the factory's simulated mode.
type MemoryProvider struct {
	// Policy, when set, is enforced on Create like the Docker provider does.
	Policy *Policy
	// Handler runs commands; nil uses the builtins: echo, true, false, cat
	// <file>, pwd, env, sleep <seconds>. Anything else exits 127.
	Handler ExecFunc

	mu        sync.Mutex
	sandboxes map[string]*MemorySandbox
	now       func() time.Time
}

// MemorySandbox is one fake sandbox. Its fields are safe to read in an
// ExecFunc; use the provider's methods to change files.
type MemorySandbox struct {
	Info  Sandbox
	Spec  Spec
	Files map[string][]byte
	Procs [][]string // commands passed to Start
	Logs  bytes.Buffer
	mu    sync.Mutex
}

// NewMemoryProvider returns an empty fake provider enforcing policy (nil:
// Validate only).
func NewMemoryProvider(policy *Policy) *MemoryProvider {
	return &MemoryProvider{Policy: policy, sandboxes: map[string]*MemorySandbox{}, now: time.Now}
}

// Name implements Provider.
func (m *MemoryProvider) Name() string { return ProviderMemory }

// Capabilities implements Provider.
func (m *MemoryProvider) Capabilities() Capabilities {
	return Capabilities{Provider: ProviderMemory, Verify: VerifySpec, StreamingExec: true, Logs: true, Reap: true,
		Notes: []string{"simulation only: nothing is isolated; specs are validated and stored"}}
}

func (m *MemoryProvider) init() {
	if m.sandboxes == nil {
		m.sandboxes = map[string]*MemorySandbox{}
	}
	if m.now == nil {
		m.now = time.Now
	}
}

func (m *MemoryProvider) check(spec Spec) (Spec, error) {
	if m.Policy != nil {
		return m.Policy.Resolve(spec)
	}
	if err := spec.Validate(); err != nil {
		return Spec{}, err
	}
	return spec.Clone(), nil
}

// Create implements Provider. Any provider value is accepted, so a docker
// spec can run simulated.
func (m *MemoryProvider) Create(ctx context.Context, spec Spec) (sb *Sandbox, err error) {
	_, span := startSpan(ctx, trace.KindInternal, "sandbox.create", ProviderMemory, spec.Sandbox, spec.Image, nil)
	defer func() { span.End(err) }()
	eff, err := m.check(spec)
	if err != nil {
		return nil, err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	if ex, ok := m.sandboxes[eff.Sandbox]; ok {
		if ex.Info.Key != eff.Key {
			return nil, fmt.Errorf("%w: %s is taken by another key", ErrExists, eff.Sandbox)
		}
		if !reflect.DeepEqual(ex.Spec, eff) {
			return nil, &MismatchError{ID: eff.Sandbox, Diffs: []string{"existing sandbox has a different spec"}}
		}
		info := ex.Info
		return &info, nil
	}
	now := m.now().UTC()
	labels := maps.Clone(eff.Labels)
	labels[LabelManaged], labels[LabelKey], labels[LabelProvider] = "true", eff.Key, ProviderMemory
	ms := &MemorySandbox{
		Info: Sandbox{ID: eff.Sandbox, Key: eff.Key, Provider: ProviderMemory, Image: eff.Image, State: StateStarted,
			Network: eff.NetworkMode, Labels: labels, CreatedAt: now,
			ExpiresAt: now.Add(time.Duration(eff.TimeoutMs) * time.Millisecond), Verified: true},
		Spec:  eff,
		Files: map[string][]byte{},
	}
	m.sandboxes[eff.Sandbox] = ms
	info := ms.Info
	return &info, nil
}

func (m *MemoryProvider) get(id string) (*MemorySandbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	sb, ok := m.sandboxes[id]
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrNotFound, id)
	}
	return sb, nil
}

// Sandbox returns the fake sandbox for inspection in tests.
func (m *MemoryProvider) Sandbox(id string) (*MemorySandbox, bool) {
	sb, err := m.get(id)
	return sb, err == nil
}

// Start implements Provider: it records the command.
func (m *MemoryProvider) Start(ctx context.Context, id string, cmd []string, opts StartOptions) (string, error) {
	_, span := startSpan(ctx, trace.KindInternal, "sandbox.start", ProviderMemory, id, "", cmd)
	if err := checkExecInput(cmd, opts.Env, opts.WorkDir); err != nil {
		span.End(err)
		return "", err
	}
	sb, err := m.get(id)
	if err != nil {
		span.End(err)
		return "", err
	}
	sb.mu.Lock()
	sb.Procs = append(sb.Procs, slices.Clone(cmd))
	n := len(sb.Procs)
	sb.mu.Unlock()
	span.End(nil)
	return fmt.Sprintf("mem-%s-%d", id, n), nil
}

// Exec implements Provider.
func (m *MemoryProvider) Exec(ctx context.Context, id string, cmd []string, opts ExecOptions) (res *ExecResult, err error) {
	ctx, span := startSpan(ctx, trace.KindTool, "sandbox.exec", ProviderMemory, id, "", cmd)
	defer func() { span.End(err) }()
	if err := checkExecInput(cmd, opts.Env, opts.WorkDir); err != nil {
		return nil, err
	}
	sb, err := m.get(id)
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
	stdout, stderr := &capBuffer{limit: limit}, &capBuffer{limit: limit}
	run := m.Handler
	if run == nil {
		run = memBuiltins
	}
	start := time.Now()
	stdin := opts.Stdin
	if stdin == nil {
		stdin = strings.NewReader("")
	}
	code, err := run(ectx, sb, cmd, stdin, teeWriter(stdout, opts.Stdout), teeWriter(stderr, opts.Stderr))
	res = &ExecResult{ExitCode: code, Stdout: stdout.Bytes(), Stderr: stderr.Bytes(),
		Truncated: stdout.truncated || stderr.truncated, Duration: time.Since(start)}
	if ectx.Err() != nil && ctx.Err() == nil {
		res.TimedOut, res.ExitCode = true, -1
		return res, nil
	}
	if err != nil {
		return nil, err
	}
	return res, ctx.Err()
}

func memBuiltins(ctx context.Context, sb *MemorySandbox, cmd []string, _ io.Reader, stdout, stderr io.Writer) (int, error) {
	switch cmd[0] {
	case "echo":
		fmt.Fprintln(stdout, strings.Join(cmd[1:], " "))
	case "true":
	case "false":
		return 1, nil
	case "pwd":
		fmt.Fprintln(stdout, "/work")
	case "env":
		for _, k := range sortedKeys(sb.Spec.Env) {
			fmt.Fprintf(stdout, "%s=%s\n", k, sb.Spec.Env[k])
		}
	case "cat":
		for _, p := range cmd[1:] {
			sb.mu.Lock()
			b, ok := sb.Files[p]
			sb.mu.Unlock()
			if !ok {
				fmt.Fprintf(stderr, "cat: %s: No such file or directory\n", p)
				return 1, nil
			}
			_, _ = stdout.Write(b)
		}
	case "sleep":
		var secs float64
		if len(cmd) > 1 {
			fmt.Sscan(cmd[1], &secs)
		}
		select {
		case <-ctx.Done():
			return -1, nil
		case <-time.After(time.Duration(secs * float64(time.Second))):
		}
	default:
		fmt.Fprintf(stderr, "%s: not found\n", cmd[0])
		return 127, nil
	}
	return 0, nil
}

// WriteFile implements Provider.
func (m *MemoryProvider) WriteFile(_ context.Context, id, p string, data []byte, _ fs.FileMode) error {
	if err := checkSandboxPath(p); err != nil {
		return err
	}
	if len(data) > MaxFileSize {
		return fmt.Errorf("sandbox: %s: file larger than %d bytes", p, MaxFileSize)
	}
	sb, err := m.get(id)
	if err != nil {
		return err
	}
	sb.mu.Lock()
	sb.Files[p] = bytes.Clone(data)
	sb.mu.Unlock()
	return nil
}

// ReadFile implements Provider.
func (m *MemoryProvider) ReadFile(_ context.Context, id, p string) ([]byte, error) {
	if err := checkSandboxPath(p); err != nil {
		return nil, err
	}
	sb, err := m.get(id)
	if err != nil {
		return nil, err
	}
	sb.mu.Lock()
	defer sb.mu.Unlock()
	b, ok := sb.Files[p]
	if !ok {
		return nil, fmt.Errorf("%w: %s", fs.ErrNotExist, p)
	}
	return bytes.Clone(b), nil
}

// Logs implements Provider (follow is ignored).
func (m *MemoryProvider) Logs(_ context.Context, id string, _ LogOptions) (io.ReadCloser, error) {
	sb, err := m.get(id)
	if err != nil {
		return nil, err
	}
	sb.mu.Lock()
	defer sb.mu.Unlock()
	return io.NopCloser(bytes.NewReader(bytes.Clone(sb.Logs.Bytes()))), nil
}

// Inspect implements Provider.
func (m *MemoryProvider) Inspect(_ context.Context, id string) (*Sandbox, error) {
	sb, err := m.get(id)
	if err != nil {
		return nil, err
	}
	info := sb.Info
	return &info, nil
}

// Verify implements Provider: the stored spec must equal spec after the same checks.
func (m *MemoryProvider) Verify(ctx context.Context, id string, spec Spec) (err error) {
	_, span := startSpan(ctx, trace.KindInternal, "sandbox.verify", ProviderMemory, id, spec.Image, nil)
	defer func() { span.End(err) }()
	sb, err := m.get(id)
	if err != nil {
		return err
	}
	eff, err := m.check(spec)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(sb.Spec, eff) {
		return &MismatchError{ID: id, Diffs: []string{"stored spec differs"}}
	}
	return nil
}

// Destroy implements Provider.
func (m *MemoryProvider) Destroy(ctx context.Context, id string) error {
	_, span := startSpan(ctx, trace.KindInternal, "sandbox.destroy", ProviderMemory, id, "", nil)
	m.mu.Lock()
	m.init()
	delete(m.sandboxes, id)
	m.mu.Unlock()
	span.End(nil)
	return nil
}

// List implements Provider.
func (m *MemoryProvider) List(_ context.Context, labels map[string]string) ([]*Sandbox, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.init()
	var out []*Sandbox
	for _, id := range sortedKeys(m.sandboxes) {
		sb := m.sandboxes[id]
		if hasLabels(sb.Info.Labels, labels) {
			info := sb.Info
			out = append(out, &info)
		}
	}
	return out, nil
}

// Reap implements Provider.
func (m *MemoryProvider) Reap(ctx context.Context, opts ReapOptions) ([]string, error) {
	list, _ := m.List(ctx, opts.Labels)
	m.mu.Lock()
	m.init()
	now := m.now()
	m.mu.Unlock()
	return reapList(ctx, now, list, opts, m.Destroy)
}

// SetClock replaces the provider's clock (tests).
func (m *MemoryProvider) SetClock(now func() time.Time) {
	m.mu.Lock()
	m.now = now
	m.mu.Unlock()
}

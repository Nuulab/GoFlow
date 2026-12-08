// Package preview runs preview stacks on the preview host: one docker
// compose stack per mission at the pull request's head, started only on
// demand, so a person can use the feature.
//
// A preview is unreviewed code with a browser attached, so it is treated
// like a sandbox:
//
//   - The compose file is rendered by this package from a Template that
//     comes from the release, never from the branch. Every service gets
//     cap_drop ALL, no-new-privileges, a read-only root with tmpfs scratch,
//     a non-root user, pids, memory and CPU limits, and only the stack's own
//     internal network; the template has no field for ports, privileged
//     mode, host namespaces, devices, volumes or the Docker socket. Only the
//     edge service also joins the proxy network, under an alias unique to
//     the stack.
//   - No secrets: an environment name that looks like a credential is
//     refused. Per-stack random values (a database password, the code view's
//     token) are generated for each stack and referenced as {{secret:name}}.
//   - No outbound network: the stack network is internal (the proxy network
//     must be internal too, and the host firewall drops the preview user's
//     outbound traffic).
//   - The code comes from git archive of the commit (tracked files only, no
//     .git), unpacked with path checks so nothing escapes the stack folder.
//   - Lifetime: a TTL (48 hours by default) renewed on every open, torn down
//     with volumes on merge, cancel, expiry or Stop; a new head replaces the
//     stack; a cap per host; Sweep removes stacks labelled goflow.preview=1
//     that the manager does not know.
//
// Compose drives "docker compose" through exec (ExecCompose); tests use a
// fake. Manager.Edge tells the preview proxy where a stack's edge listens and
// which per-stack credentials to inject.
package preview

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nuulab/goflow/pkg/factory/sandbox"
	"github.com/nuulab/goflow/pkg/trace"
)

// Labels every preview container carries.
const (
	LabelPreview = "goflow.preview"
	LabelMission = "goflow.preview.mission"
	LabelCommit  = "goflow.preview.commit"
)

// Service is one service of a preview template.
type Service struct {
	// Image (pinned by digest in a release) or Build from the export.
	Image string `json:"image,omitempty"`
	Build *Build `json:"build,omitempty"`
	// Command overrides the image's command.
	Command []string `json:"command,omitempty"`
	// Environment values may reference {{secret:<name>}} and {{stack}}.
	Environment map[string]string `json:"environment,omitempty"`
	// User is uid:gid ("10001:10001" when empty; never root).
	User string `json:"user,omitempty"`
	// Tmpfs paths besides /tmp (caches).
	Tmpfs []string `json:"tmpfs,omitempty"`
	// Limits (512 pids, "1g", 1 CPU when zero).
	PidsLimit int      `json:"pids_limit,omitempty"`
	Memory    string   `json:"memory,omitempty"`
	CPUs      float64  `json:"cpus,omitempty"`
	DependsOn []string `json:"depends_on,omitempty"`
	// Code mounts the exported tree read-only at /code.
	Code bool `json:"code,omitempty"`
	// Edge marks the one service the proxy reaches, on Port.
	Edge bool `json:"edge,omitempty"`
	Port int  `json:"port,omitempty"`
}

// Build builds an image from the exported tree.
type Build struct {
	Context    string `json:"context"` // relative to the export
	Dockerfile string `json:"dockerfile,omitempty"`
}

// Template is the release's preview stack.
type Template struct {
	Services map[string]Service `json:"services"`
	// Secrets are per-stack random values generated at start.
	Secrets []string `json:"secrets,omitempty"`
	// InjectHeaders are added by the proxy to every request to the edge
	// (e.g. the code view's token); values may reference {{secret:name}}.
	InjectHeaders map[string]string `json:"inject_headers,omitempty"`
}

var (
	reName   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,62}$`)
	reUser   = regexp.MustCompile(`^[0-9]{1,10}:[0-9]{1,10}$`)
	reSecret = regexp.MustCompile(`\{\{secret:([a-z0-9_]+)\}\}`)
	reCommit = regexp.MustCompile(`^[0-9a-f]{7,64}$`)
	reMemory = regexp.MustCompile(`^[0-9]+[kmg]$`)
)

// Validate checks the template.
func (t Template) Validate() error {
	var errs []string
	edges := 0
	for _, name := range sortedKeys(t.Services) {
		s := t.Services[name]
		if !reName.MatchString(name) {
			errs = append(errs, fmt.Sprintf("service %q: bad name", name))
		}
		if (s.Image == "") == (s.Build == nil) {
			errs = append(errs, fmt.Sprintf("service %s: exactly one of image and build", name))
		}
		if s.Build != nil && (filepath.IsAbs(s.Build.Context) || slices.Contains(strings.Split(filepath.ToSlash(s.Build.Context), "/"), "..")) {
			errs = append(errs, fmt.Sprintf("service %s: build context must stay inside the export", name))
		}
		if s.User != "" {
			if !reUser.MatchString(s.User) || strings.HasPrefix(s.User, "0:") || strings.HasSuffix(s.User, ":0") {
				errs = append(errs, fmt.Sprintf("service %s: user %q: want a non-root uid:gid", name, s.User))
			}
		}
		if s.Memory != "" && !reMemory.MatchString(s.Memory) {
			errs = append(errs, fmt.Sprintf("service %s: memory %q", name, s.Memory))
		}
		if s.PidsLimit < 0 || s.PidsLimit > 4096 || s.CPUs < 0 || s.CPUs > 8 {
			errs = append(errs, fmt.Sprintf("service %s: limits out of range", name))
		}
		for k, v := range s.Environment {
			if sandbox.LooksLikeCredential(k) && !reSecret.MatchString(v) {
				errs = append(errs, fmt.Sprintf("service %s: env %s looks like a credential; previews hold no secrets (use {{secret:...}} for a per-stack value)", name, k))
			}
			for _, m := range reSecret.FindAllStringSubmatch(v, -1) {
				if !slices.Contains(t.Secrets, m[1]) {
					errs = append(errs, fmt.Sprintf("service %s: env %s names unknown secret %q", name, k, m[1]))
				}
			}
		}
		for _, p := range s.Tmpfs {
			if !filepath.IsAbs(p) || p == "/" {
				errs = append(errs, fmt.Sprintf("service %s: tmpfs %q", name, p))
			}
		}
		for _, d := range s.DependsOn {
			if _, ok := t.Services[d]; !ok {
				errs = append(errs, fmt.Sprintf("service %s: depends on unknown %q", name, d))
			}
		}
		if s.Edge {
			edges++
			if s.Port < 1 || s.Port > 65535 {
				errs = append(errs, fmt.Sprintf("service %s: the edge needs a port", name))
			}
		}
	}
	if edges != 1 {
		errs = append(errs, fmt.Sprintf("exactly one edge service is required (found %d)", edges))
	}
	if len(errs) > 0 {
		return fmt.Errorf("preview template: %s", strings.Join(errs, "; "))
	}
	return nil
}

// Stack is one running preview.
type Stack struct {
	Mission   string            `json:"mission"`
	Commit    string            `json:"commit"`
	Project   string            `json:"project"` // compose project, "preview-<mission>"
	Dir       string            `json:"dir"`
	CreatedAt time.Time         `json:"created_at"`
	ExpiresAt time.Time         `json:"expires_at"`
	Secrets   map[string]string `json:"-"`
	Edge      string            `json:"edge"`
	Port      int               `json:"port"`
	Hold      bool              `json:"hold,omitempty"` // never expires while held (a pending review)
}

// Compose runs docker compose.
type Compose interface {
	Up(ctx context.Context, project, dir, file string) error
	Down(ctx context.Context, project, dir, file string) error
	// Projects lists the compose projects carrying LabelPreview.
	Projects(ctx context.Context) ([]string, error)
}

// Exporter writes the tracked files of commit into dst.
type Exporter interface {
	Export(ctx context.Context, mission, commit, dst string) error
}

// Manager runs the preview stacks of one host.
type Manager struct {
	Root     string
	Compose  Compose
	Exporter Exporter
	Template Template
	// ProxyNetwork is the external network the edge joins (internal).
	ProxyNetwork string
	TTL          time.Duration // 48h
	MaxStacks    int           // 8
	Now          func() time.Time
	// OnEvent is told about starts, renewals and stops (optional).
	OnEvent func(event string, st Stack)

	mu     sync.Mutex
	stacks map[string]*Stack // by mission
}

func (m *Manager) now() time.Time {
	if m.Now != nil {
		return m.Now().UTC()
	}
	return time.Now().UTC()
}

func (m *Manager) ttl() time.Duration {
	if m.TTL <= 0 {
		return 48 * time.Hour
	}
	return m.TTL
}

func (m *Manager) emit(ev string, st *Stack) {
	if m.OnEvent != nil && st != nil {
		m.OnEvent(ev, *st)
	}
}

// ProjectName is the compose project for a mission.
func ProjectName(mission string) string {
	return "preview-" + strings.Trim(regexp.MustCompile(`[^a-z0-9]+`).ReplaceAllString(strings.ToLower(mission), "-"), "-")
}

// Start starts (or renews) the preview of mission at commit. A different
// commit replaces the running stack.
func (m *Manager) Start(ctx context.Context, mission, commit string) (st *Stack, err error) {
	ctx, span := trace.Start(ctx, trace.KindInternal, "preview.start", trace.WithAttrs(map[string]any{"mission": mission, "commit": commit}))
	defer func() { span.End(err) }()
	if mission == "" || len(mission) > 64 || !reCommit.MatchString(commit) {
		return nil, fmt.Errorf("preview: bad mission %q or commit %q", mission, commit)
	}
	if err := m.Template.Validate(); err != nil {
		return nil, err
	}
	m.mu.Lock()
	if m.stacks == nil {
		m.stacks = map[string]*Stack{}
	}
	cur := m.stacks[mission]
	if cur != nil && cur.Commit == commit {
		cur.ExpiresAt = m.now().Add(m.ttl())
		c := *cur
		m.mu.Unlock()
		m.emit("renewed", &c)
		return &c, nil
	}
	maxStacks := m.MaxStacks
	if maxStacks <= 0 {
		maxStacks = 8
	}
	if cur == nil && len(m.stacks) >= maxStacks {
		m.mu.Unlock()
		return nil, fmt.Errorf("preview: the host already runs %d stacks", maxStacks)
	}
	m.mu.Unlock()
	if cur != nil {
		if err := m.Stop(ctx, mission, "replaced"); err != nil {
			return nil, err
		}
	}
	proj := ProjectName(mission)
	dir := filepath.Join(m.Root, proj)
	if err := os.RemoveAll(dir); err != nil {
		return nil, err
	}
	if err := os.MkdirAll(filepath.Join(dir, "src"), 0o755); err != nil {
		return nil, err
	}
	st = &Stack{Mission: mission, Commit: commit, Project: proj, Dir: dir, CreatedAt: m.now(),
		ExpiresAt: m.now().Add(m.ttl()), Secrets: map[string]string{}}
	for _, s := range m.Template.Secrets {
		st.Secrets[s] = randHex(24)
	}
	if err := m.Exporter.Export(ctx, mission, commit, filepath.Join(dir, "src")); err != nil {
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("preview: export: %w", err)
	}
	file, err := m.Render(st)
	if err != nil {
		_ = os.RemoveAll(dir)
		return nil, err
	}
	if err := os.WriteFile(filepath.Join(dir, "compose.json"), file, 0o600); err != nil {
		return nil, err
	}
	if err := m.Compose.Up(ctx, proj, dir, filepath.Join(dir, "compose.json")); err != nil {
		_ = m.Compose.Down(context.WithoutCancel(ctx), proj, dir, filepath.Join(dir, "compose.json"))
		_ = os.RemoveAll(dir)
		return nil, fmt.Errorf("preview: compose up: %w", err)
	}
	m.mu.Lock()
	m.stacks[mission] = st
	m.mu.Unlock()
	m.emit("started", st)
	c := *st
	return &c, nil
}

// Render renders the hardened compose file (JSON, which compose reads as
// YAML) for a stack.
func (m *Manager) Render(st *Stack) ([]byte, error) {
	subst := func(v string) string {
		v = strings.ReplaceAll(v, "{{stack}}", st.Project)
		return reSecret.ReplaceAllStringFunc(v, func(s string) string {
			return st.Secrets[reSecret.FindStringSubmatch(s)[1]]
		})
	}
	labels := map[string]string{LabelPreview: "1", LabelMission: st.Mission, LabelCommit: st.Commit}
	services := map[string]any{}
	for _, name := range sortedKeys(m.Template.Services) {
		s := m.Template.Services[name]
		user := s.User
		if user == "" {
			user = sandbox.DefaultUser
		}
		pids := s.PidsLimit
		if pids == 0 {
			pids = 512
		}
		mem := s.Memory
		if mem == "" {
			mem = "1g"
		}
		cpus := s.CPUs
		if cpus == 0 {
			cpus = 1
		}
		tmpfs := append([]string{"/tmp"}, s.Tmpfs...)
		svc := map[string]any{
			"user": user, "cap_drop": []string{"ALL"}, "security_opt": []string{"no-new-privileges:true"},
			"read_only": true, "tmpfs": tmpfs, "pids_limit": pids, "mem_limit": mem, "cpus": cpus,
			"labels": labels, "restart": "no", "init": true,
		}
		if s.Image != "" {
			svc["image"] = s.Image
		} else {
			b := map[string]any{"context": "./src/" + strings.TrimPrefix(filepath.ToSlash(filepath.Clean(s.Build.Context)), "./")}
			if s.Build.Dockerfile != "" {
				b["dockerfile"] = s.Build.Dockerfile
			}
			svc["build"] = b
		}
		if len(s.Command) > 0 {
			svc["command"] = s.Command
		}
		if len(s.Environment) > 0 {
			env := map[string]string{}
			for k, v := range s.Environment {
				env[k] = subst(v)
			}
			svc["environment"] = env
		}
		if len(s.DependsOn) > 0 {
			svc["depends_on"] = s.DependsOn
		}
		if s.Code {
			svc["volumes"] = []any{map[string]any{"type": "bind", "source": "./src", "target": "/code", "read_only": true}}
		}
		nets := map[string]any{"stack": map[string]any{}}
		if s.Edge {
			st.Edge, st.Port = st.Project+"-edge", s.Port
			nets["proxy"] = map[string]any{"aliases": []string{st.Edge}}
		}
		svc["networks"] = nets
		services[name] = svc
	}
	proxy := m.ProxyNetwork
	if proxy == "" {
		proxy = "goflow-preview-proxy"
	}
	doc := map[string]any{
		"name":     st.Project,
		"services": services,
		"networks": map[string]any{
			"stack": map[string]any{"internal": true, "labels": labels},
			"proxy": map[string]any{"external": true, "name": proxy},
		},
	}
	return json.MarshalIndent(doc, "", "  ")
}

// Stop tears a mission's stack down with its volumes. Stopping an unknown
// mission is not an error.
func (m *Manager) Stop(ctx context.Context, mission, reason string) error {
	m.mu.Lock()
	st := m.stacks[mission]
	m.mu.Unlock()
	if st == nil {
		return nil
	}
	if err := m.Compose.Down(ctx, st.Project, st.Dir, filepath.Join(st.Dir, "compose.json")); err != nil {
		return fmt.Errorf("preview: compose down: %w", err)
	}
	_ = os.RemoveAll(st.Dir)
	m.mu.Lock()
	if m.stacks[mission] == st {
		delete(m.stacks, mission)
	}
	m.mu.Unlock()
	m.emit("stopped:"+reason, st)
	return nil
}

// Event reacts to a mission event: "merged" and "cancelled" stop the stack.
func (m *Manager) Event(ctx context.Context, mission, event string) error {
	switch event {
	case "merged", "cancelled", "stop":
		return m.Stop(ctx, mission, event)
	}
	return nil
}

// Renew extends a stack's lifetime (every open renews).
func (m *Manager) Renew(mission string) (*Stack, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.stacks[mission]
	if st == nil {
		return nil, errors.New("preview: no stack for " + mission)
	}
	st.ExpiresAt = m.now().Add(m.ttl())
	c := *st
	return &c, nil
}

// SetHold keeps a stack from expiring (a pending review) or releases it.
func (m *Manager) SetHold(mission string, hold bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if st := m.stacks[mission]; st != nil {
		st.Hold = hold
		if !hold {
			st.ExpiresAt = m.now().Add(m.ttl())
		}
	}
}

// Expire stops every stack past its expiry and returns their missions.
func (m *Manager) Expire(ctx context.Context) ([]string, error) {
	m.mu.Lock()
	var due []string
	for k, st := range m.stacks {
		if !st.Hold && !m.now().Before(st.ExpiresAt) {
			due = append(due, k)
		}
	}
	m.mu.Unlock()
	slices.Sort(due)
	var errs []error
	for _, k := range due {
		errs = append(errs, m.Stop(ctx, k, "expired"))
	}
	return due, errors.Join(errs...)
}

// Sweep tears down labelled compose projects the manager does not know.
func (m *Manager) Sweep(ctx context.Context) ([]string, error) {
	projects, err := m.Compose.Projects(ctx)
	if err != nil {
		return nil, err
	}
	known := map[string]bool{}
	m.mu.Lock()
	for _, st := range m.stacks {
		known[st.Project] = true
	}
	m.mu.Unlock()
	var removed []string
	var errs []error
	for _, p := range projects {
		if known[p] || !strings.HasPrefix(p, "preview-") {
			continue
		}
		dir := filepath.Join(m.Root, p)
		if err := m.Compose.Down(ctx, p, dir, ""); err != nil {
			errs = append(errs, err)
			continue
		}
		_ = os.RemoveAll(dir)
		removed = append(removed, p)
	}
	return removed, errors.Join(errs...)
}

// Get returns a mission's stack.
func (m *Manager) Get(mission string) (*Stack, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	st := m.stacks[mission]
	if st == nil {
		return nil, false
	}
	c := *st
	c.Secrets = maps.Clone(st.Secrets)
	return &c, true
}

// Edge returns where the proxy reaches a stack (by project name) and the
// headers to inject, for previewproxy's Router.
func (m *Manager) Edge(project string) (*url.URL, map[string]string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, st := range m.stacks {
		if st.Project != project {
			continue
		}
		u := &url.URL{Scheme: "http", Host: fmt.Sprintf("%s:%d", st.Edge, st.Port)}
		h := map[string]string{}
		for k, v := range m.Template.InjectHeaders {
			h[k] = reSecret.ReplaceAllStringFunc(v, func(s string) string { return st.Secrets[reSecret.FindStringSubmatch(s)[1]] })
		}
		return u, h, nil
	}
	return nil, nil, fmt.Errorf("preview: no running stack %q", project)
}

func randHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

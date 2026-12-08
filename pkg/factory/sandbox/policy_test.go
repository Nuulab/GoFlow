package sandbox

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const testSandbox = "gf-h-dev2-00017-8f4a"

// fixture is a host layout under a temp root: per-sandbox work, out and run
// folders, a release folder, and a policy that allows exactly them.
type fixture struct {
	root, work, out, run, release string
	pol                           *Policy
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	root, err := os.MkdirTemp("", "gfsbroot")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(root) })
	f := &fixture{root: root}
	f.work = filepath.Join(root, "work", testSandbox)
	f.out = filepath.Join(root, "out", testSandbox)
	f.run = filepath.Join(root, "run", testSandbox, "ctx")
	f.release = filepath.Join(root, "release", "v1.0.0")
	for _, d := range []string{f.work, f.out, f.run, f.release, filepath.Join(root, "work", "other-sandbox")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	p := DefaultPolicy()
	p.ImageRegistries = []string{"registry.example.com/goflow/"}
	p.MountRoots = []string{root}
	p.PerSandboxRoots = []string{filepath.Join(root, "work"), filepath.Join(root, "out"), filepath.Join(root, "run")}
	f.pol = p
	return f
}

func (f *fixture) spec() Spec {
	s := NewSpec("H-dev2-00017", testSandbox, "registry.example.com/goflow/sandbox-go@"+testDigest, "job-1")
	s.Mounts = append(s.Mounts,
		Mount{Type: "bind", Source: f.work, Target: "/work"},
		Mount{Type: "bind", Source: f.out, Target: "/out"},
		Mount{Type: "bind", Source: f.run, Target: "/run/factory", ReadOnly: true},
		Mount{Type: "bind", Source: f.release, Target: "/opt/factory", ReadOnly: true},
	)
	s.Env = map[string]string{"GOFLOW_WORKDIR": "/work", "ANTHROPIC_BASE_URL": "http://gateway.internal", "GIT_AUTHOR_NAME": "agent"}
	return s
}

func TestPolicyAllowsFixtureSpec(t *testing.T) {
	f := newFixture(t)
	out, err := f.pol.Resolve(f.spec())
	if err != nil {
		t.Fatal(err)
	}
	// Sources come back symlink-resolved (on macOS /var is /private/var).
	real, _ := filepath.EvalSymlinks(f.work)
	if out.Mounts[2].Source != real {
		t.Fatalf("resolved source = %q, want %q", out.Mounts[2].Source, real)
	}
}

func TestZeroPolicyDeniesEverything(t *testing.T) {
	f := newFixture(t)
	err := (&Policy{}).Check(f.spec())
	var re *RefusedError
	if !errors.As(err, &re) {
		t.Fatalf("err = %v", err)
	}
	msg := err.Error()
	for _, want := range []string{"image", "no bind mounts", "env"} {
		if !strings.Contains(msg, want) {
			t.Errorf("zero policy refusal lacks %q: %v", want, msg)
		}
	}
	var nilPol *Policy
	if err := nilPol.Check(f.spec()); !errors.Is(err, ErrRefused) {
		t.Fatalf("nil policy: %v", err)
	}
}

func TestPolicyImages(t *testing.T) {
	f := newFixture(t)
	other := "sha256:" + strings.Repeat("b", 64)
	cases := []struct {
		name   string
		image  string
		mut    func(*Policy)
		refuse string
	}{
		{"allowed registry pinned", "registry.example.com/goflow/sandbox-go@" + testDigest, nil, ""},
		{"allowed registry tag only", "registry.example.com/goflow/sandbox-go:1.0", nil, "pinned by digest"},
		{"allowed registry unpinned allowed", "registry.example.com/goflow/sandbox-go:1.0", func(p *Policy) { p.AllowUnpinnedImages = true }, ""},
		{"other registry", "evil.example.com/goflow/sandbox-go@" + testDigest, nil, "not on the allow-list"},
		{"prefix trick", "registry.example.com/goflow-evil/x@" + testDigest, nil, "not on the allow-list"},
		{"approved digest any repo", "docker.io/library/alpine@" + other, func(p *Policy) { p.ImageDigests = []string{other} }, ""},
		{"unapproved digest", "docker.io/library/alpine@" + other, nil, "digest is not on the allow-list"},
		{"short name normalised", "alpine:3.20", func(p *Policy) { p.ImageRegistries = []string{"alpine"}; p.AllowUnpinnedImages = true }, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			p := *f.pol
			if c.mut != nil {
				c.mut(&p)
			}
			s := f.spec()
			s.Image = c.image
			err := p.Check(s)
			if c.refuse == "" {
				if err != nil {
					t.Fatalf("refused: %v", err)
				}
				return
			}
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.refuse) {
				t.Fatalf("err = %v, want refusal mentioning %q", err, c.refuse)
			}
		})
	}
}

func TestPolicyMountEscapes(t *testing.T) {
	f := newFixture(t)
	outside, err := os.MkdirTemp("", "gfsboutside")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(outside) })
	// A symlink inside the sandbox's own work folder pointing outside the roots.
	escape := filepath.Join(f.work, "escape")
	if err := os.Symlink(outside, escape); err != nil {
		t.Fatal(err)
	}
	// A symlink in the work root pointing at another sandbox's folder.
	sideways := filepath.Join(f.root, "work", testSandbox+"-link")
	if err := os.Symlink(filepath.Join(f.root, "work", "other-sandbox"), sideways); err != nil {
		t.Fatal(err)
	}
	// A symlink to the engine socket.
	sock := filepath.Join(f.out, "docker.sock")
	if err := os.WriteFile(sock, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	cases := map[string]struct {
		source string
		want   string
	}{
		"outside the roots":    {outside, "not under an allowed root"},
		"symlink escape":       {escape, "not under an allowed root"},
		"another sandbox":      {filepath.Join(f.root, "work", "other-sandbox"), "per-sandbox root"},
		"symlink to another":   {sideways, "per-sandbox root"},
		"the root itself":      {f.root, "not under an allowed root"},
		"the per-sandbox root": {filepath.Join(f.root, "work"), "per-sandbox root"},
		"missing path":         {filepath.Join(f.work, "nope"), "cannot be resolved"},
		"docker socket":        {sock, "engine socket"},
		"etc":                  {"/etc", "never mountable"},
		"dotdot (lexical)":     {f.work + "/../other-sandbox", ".."},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			s := f.spec()
			s.Mounts[2].Source = c.source
			err := f.pol.Check(s)
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want refusal mentioning %q", err, c.want)
			}
		})
	}
}

func TestPolicyResolveUsesRealPath(t *testing.T) {
	f := newFixture(t)
	// An allowed symlink (inside the sandbox's own folder) resolves to its
	// target, so a later swap of the link cannot redirect the mount.
	target := filepath.Join(f.work, "real")
	if err := os.Mkdir(target, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(f.work, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	s := f.spec()
	s.Mounts[2].Source = link
	out, err := f.pol.Resolve(s)
	if err != nil {
		t.Fatal(err)
	}
	real, _ := filepath.EvalSymlinks(target)
	if out.Mounts[2].Source != real {
		t.Fatalf("source = %q, want %q", out.Mounts[2].Source, real)
	}
	if s.Mounts[2].Source != link {
		t.Fatal("Resolve modified its input")
	}
}

func TestPolicyLimitsAndOptions(t *testing.T) {
	f := newFixture(t)
	cases := map[string]struct {
		pol  func(*Policy)
		spec func(*Spec)
		want string
	}{
		"cpu ceiling":       {func(p *Policy) { p.MaxCPU = 1 }, func(s *Spec) { s.Size = Size{CPU: 2, MemoryMb: 1024} }, "size.cpu"},
		"memory ceiling":    {func(p *Policy) { p.MaxMemoryMb = 1024 }, func(s *Spec) { s.Size = Size{Preset: "large"} }, "size.memoryMb"},
		"pids ceiling":      {func(p *Policy) { p.MaxPids = 100 }, func(s *Spec) { s.PidsLimit = 200 }, "pidsLimit"},
		"timeout ceiling":   {func(p *Policy) { p.MaxTimeoutMs = 60_000 }, func(s *Spec) { s.TimeoutMs = 120_000 }, "timeoutMs"},
		"other user":        {nil, func(s *Spec) { s.User = "1000:1000" }, "only 10001:10001"},
		"apparmor":          {nil, func(s *Spec) { s.SecurityOpt = append(s.SecurityOpt, "apparmor=docker-default") }, "allowAppArmor"},
		"seccomp profile":   {nil, func(s *Spec) { s.SeccompProfile = "agent" }, "not configured"},
		"runtime":           {func(p *Policy) { p.Runtimes = nil }, func(s *Spec) { s.Runtime = "runsc" }, "runtime"},
		"writable root":     {nil, func(s *Spec) { no := false; s.ReadOnlyRootfs = &no }, "readOnlyRootfs"},
		"network name":      {nil, func(s *Spec) { s.Network, s.NetworkMode = "", "goflow-net-other" }, "must be exactly"},
		"env not listed":    {nil, func(s *Spec) { s.Env["LD_PRELOAD"] = "/x.so" }, "LD_PRELOAD"},
		"ulimit not listed": {nil, func(s *Spec) { s.Ulimits = []Ulimit{{Name: "rtprio", Soft: 1, Hard: 1}} }, "rtprio"},
		"ulimit ceiling":    {nil, func(s *Spec) { s.Ulimits = []Ulimit{{Name: "nofile", Soft: 1, Hard: 1 << 20}} }, "ceiling"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			p := *f.pol
			if c.pol != nil {
				c.pol(&p)
			}
			s := f.spec()
			c.spec(&s)
			err := p.Check(s)
			if !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want refusal mentioning %q", err, c.want)
			}
		})
	}
	// And the allowed forms pass.
	p := *f.pol
	p.AllowAppArmor = true
	s := f.spec()
	s.SecurityOpt = append(s.SecurityOpt, "apparmor=docker-default")
	s.Runtime = "runsc"
	s.Network, s.NetworkMode = "", p.NetworkName(testSandbox)
	s.Ulimits = []Ulimit{{Name: "nofile", Soft: 4096, Hard: 4096}}
	if err := p.Check(s); err != nil {
		t.Fatal(err)
	}
}

func TestPolicyEnvPatterns(t *testing.T) {
	p := &Policy{EnvNames: []string{"GOFLOW_*", "*_BASE_URL", "TZ"}}
	for name, want := range map[string]bool{
		"GOFLOW_X": true, "GOFLOW_": false, "ANTHROPIC_BASE_URL": true, "_BASE_URL": false, "TZ": true,
		"TZX": false, "GOFLOW_API_KEY": false, "PATH": false,
	} {
		if got := p.envAllowed(name); got != want {
			t.Errorf("envAllowed(%q) = %v, want %v", name, got, want)
		}
	}
}

func TestParsePolicy(t *testing.T) {
	p, err := ParsePolicy([]byte(`{"imageDigests":["` + testDigest + `"],"mountRoots":["/srv/goflow"],"maxCpu":4}`))
	if err != nil || p.MaxCPU != 4 {
		t.Fatalf("p=%+v err=%v", p, err)
	}
	for _, bad := range []string{
		`{"imageDigests":["sha256:abc"]}`,
		`{"mountRoots":["relative"]}`,
		`{"mountRoots":["/srv/../etc"]}`,
		`{"user":"0:0"}`,
		`{"seccompProfiles":{"unconfined":"/x.json"}}`,
		`{"unknownField":true}`,
	} {
		if _, err := ParsePolicy([]byte(bad)); err == nil {
			t.Errorf("%s: want error", bad)
		}
	}
}

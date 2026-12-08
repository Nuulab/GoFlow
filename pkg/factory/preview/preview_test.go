package preview

import (
	"archive/tar"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type fakeCompose struct {
	mu       sync.Mutex
	calls    []string
	projects []string
	files    map[string][]byte
}

func (f *fakeCompose) Up(_ context.Context, project, dir, file string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	b, _ := os.ReadFile(file)
	if f.files == nil {
		f.files = map[string][]byte{}
	}
	f.files[project] = b
	f.calls = append(f.calls, "up:"+project)
	f.projects = append(f.projects, project)
	return nil
}

func (f *fakeCompose) Down(_ context.Context, project, dir, file string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "down:"+project)
	var keep []string
	for _, p := range f.projects {
		if p != project {
			keep = append(keep, p)
		}
	}
	f.projects = keep
	return nil
}

func (f *fakeCompose) Projects(context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.projects...), nil
}

type fakeExporter struct{}

func (fakeExporter) Export(_ context.Context, _, commit, dst string) error {
	return os.WriteFile(filepath.Join(dst, "COMMIT"), []byte(commit), 0o644)
}

func template() Template {
	return Template{
		Secrets: []string{"db_password", "code_token"},
		Services: map[string]Service{
			"db":  {Image: "postgres:16@sha256:" + strings.Repeat("a", 64), Environment: map[string]string{"POSTGRES_PASSWORD": "{{secret:db_password}}"}, Tmpfs: []string{"/var/lib/postgresql/data"}},
			"app": {Build: &Build{Context: "."}, Environment: map[string]string{"DATABASE_HOST": "db", "APP_NAME": "{{stack}}"}, DependsOn: []string{"db"}},
			"web": {Image: "nginx:1.27", Edge: true, Port: 8080, Code: true, DependsOn: []string{"app"}},
		},
		InjectHeaders: map[string]string{"X-Code-Token": "{{secret:code_token}}"},
	}
}

func manager(t *testing.T, now *time.Time) (*Manager, *fakeCompose) {
	fc := &fakeCompose{}
	return &Manager{Root: t.TempDir(), Compose: fc, Exporter: fakeExporter{}, Template: template(),
		TTL: time.Hour, MaxStacks: 2, Now: func() time.Time { return *now }}, fc
}

func TestStartRendersHardenedStack(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	m, fc := manager(t, &now)
	ctx := context.Background()
	st, err := m.Start(ctx, "GF-M7", "abc1234")
	if err != nil {
		t.Fatal(err)
	}
	if st.Project != "preview-gf-m7" || st.Edge != "preview-gf-m7-edge" || st.Port != 8080 || !st.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatalf("%+v", st)
	}
	var doc struct {
		Name     string                    `json:"name"`
		Services map[string]map[string]any `json:"services"`
		Networks map[string]map[string]any `json:"networks"`
	}
	raw := fc.files["preview-gf-m7"]
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	for name, s := range doc.Services {
		for _, k := range []string{"ports", "privileged", "network_mode", "pid", "ipc", "devices", "cap_add"} {
			if _, ok := s[k]; ok {
				t.Errorf("%s has %s", name, k)
			}
		}
		if s["read_only"] != true || s["user"] != "10001:10001" || s["cap_drop"].([]any)[0] != "ALL" ||
			s["security_opt"].([]any)[0] != "no-new-privileges:true" || s["labels"].(map[string]any)["goflow.preview.commit"] != "abc1234" {
			t.Errorf("%s not hardened: %v", name, s)
		}
		nets := s["networks"].(map[string]any)
		if _, ok := nets["proxy"]; ok != (name == "web") {
			t.Errorf("%s proxy network membership wrong: %v", name, nets)
		}
	}
	if doc.Networks["stack"]["internal"] != true || doc.Networks["proxy"]["external"] != true {
		t.Fatalf("networks %v", doc.Networks)
	}
	env := doc.Services["db"]["environment"].(map[string]any)
	if pw := env["POSTGRES_PASSWORD"].(string); len(pw) != 48 || strings.Contains(string(raw), "{{secret") {
		t.Fatalf("secret not substituted: %q", pw)
	}
	if doc.Services["app"]["environment"].(map[string]any)["APP_NAME"] != "preview-gf-m7" {
		t.Fatal("stack placeholder")
	}
	if b, _ := os.ReadFile(filepath.Join(st.Dir, "src", "COMMIT")); string(b) != "abc1234" {
		t.Fatal("export missing")
	}
	u, h, err := m.Edge("preview-gf-m7")
	if err != nil || u.String() != "http://preview-gf-m7-edge:8080" || len(h["X-Code-Token"]) != 48 {
		t.Fatalf("%v %v %v", u, h, err)
	}

	// Same commit renews; a new head replaces.
	now = now.Add(30 * time.Minute)
	if st2, _ := m.Start(ctx, "GF-M7", "abc1234"); !st2.ExpiresAt.Equal(now.Add(time.Hour)) {
		t.Fatal("not renewed")
	}
	if _, err := m.Start(ctx, "GF-M7", "def5678"); err != nil {
		t.Fatal(err)
	}
	if got := strings.Join(fc.calls, ","); got != "up:preview-gf-m7,down:preview-gf-m7,up:preview-gf-m7" {
		t.Fatalf("calls %s", got)
	}
}

func TestLifetimeAndSweep(t *testing.T) {
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	m, fc := manager(t, &now)
	ctx := context.Background()
	m.Start(ctx, "M1", "1111111")
	m.Start(ctx, "M2", "2222222")
	if _, err := m.Start(ctx, "M3", "3333333"); err == nil {
		t.Fatal("cap not enforced")
	}
	m.SetHold("M2", true)
	now = now.Add(2 * time.Hour)
	due, err := m.Expire(ctx)
	if err != nil || len(due) != 1 || due[0] != "M1" {
		t.Fatalf("%v %v", due, err)
	}
	if err := m.Event(ctx, "M2", "merged"); err != nil {
		t.Fatal(err)
	}
	if _, ok := m.Get("M2"); ok {
		t.Fatal("merged stack still running")
	}
	fc.projects = append(fc.projects, "preview-orphan", "unrelated")
	removed, err := m.Sweep(ctx)
	if err != nil || len(removed) != 1 || removed[0] != "preview-orphan" {
		t.Fatalf("%v %v", removed, err)
	}
	if err := m.Stop(ctx, "nope", "stop"); err != nil {
		t.Fatal(err)
	}
}

func TestTemplateValidation(t *testing.T) {
	bad := []Template{
		{Services: map[string]Service{"a": {Image: "x", Edge: true, Port: 80, Environment: map[string]string{"API_TOKEN": "real"}}}},
		{Services: map[string]Service{"a": {Image: "x", Edge: true, Port: 80}, "b": {Image: "y", Edge: true, Port: 81}}},
		{Services: map[string]Service{"a": {Image: "x", Edge: true, Port: 80, User: "0:0"}}},
		{Services: map[string]Service{"a": {Build: &Build{Context: "../.."}, Edge: true, Port: 80}}},
		{Services: map[string]Service{"a": {Image: "x"}}},
		{Services: map[string]Service{"a": {Image: "x", Edge: true, Port: 80, Environment: map[string]string{"X": "{{secret:nope}}"}}}},
	}
	for i, tpl := range bad {
		if tpl.Validate() == nil {
			t.Errorf("template %d accepted", i)
		}
	}
	if err := template().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestUntarRefusesEscapes(t *testing.T) {
	mk := func(entries ...*tar.Header) []byte {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		for _, h := range entries {
			if h.Typeflag == tar.TypeReg {
				h.Size = 2
			}
			tw.WriteHeader(h)
			if h.Typeflag == tar.TypeReg {
				tw.Write([]byte("hi"))
			}
		}
		tw.Close()
		return b.Bytes()
	}
	dst := t.TempDir()
	if err := Untar(bytes.NewReader(mk(&tar.Header{Name: "../evil", Typeflag: tar.TypeReg, Mode: 0o644})), dst, 1<<20); err == nil {
		t.Fatal("../ accepted")
	}
	if err := Untar(bytes.NewReader(mk(&tar.Header{Name: "/etc/x", Typeflag: tar.TypeReg})), dst, 1<<20); err == nil {
		t.Fatal("absolute accepted")
	}
	ok := mk(&tar.Header{Name: "a/", Typeflag: tar.TypeDir, Mode: 0o755},
		&tar.Header{Name: "link", Typeflag: tar.TypeSymlink, Linkname: "/etc/passwd"},
		&tar.Header{Name: "a/f.txt", Typeflag: tar.TypeReg, Mode: 0o644})
	if err := Untar(bytes.NewReader(ok), dst, 1<<20); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(filepath.Join(dst, "link")); !os.IsNotExist(err) {
		t.Fatal("symlink unpacked")
	}
	if b, _ := os.ReadFile(filepath.Join(dst, "a", "f.txt")); string(b) != "hi" {
		t.Fatal("file missing")
	}
	if err := Untar(bytes.NewReader(mk(&tar.Header{Name: "big", Typeflag: tar.TypeReg})), t.TempDir(), 1); err == nil {
		t.Fatal("size cap")
	}
}

func TestGitArchiveExporter(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	src := t.TempDir()
	run := func(dir string, args ...string) string {
		c := exec.Command("git", args...)
		c.Dir = dir
		c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := c.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	run(src, "init", "-q")
	os.WriteFile(filepath.Join(src, "main.go"), []byte("package main\n"), 0o644)
	os.WriteFile(filepath.Join(src, "untracked.txt"), []byte("x"), 0o644)
	run(src, "add", "main.go")
	run(src, "-c", "user.name=a", "-c", "user.email=a@b", "commit", "-q", "-m", "x")
	head := run(src, "rev-parse", "HEAD")
	mirror := filepath.Join(t.TempDir(), "m.git")
	run(src, "clone", "-q", "--bare", src, mirror)
	dst := t.TempDir()
	if err := (&GitArchiveExporter{Repo: mirror}).Export(context.Background(), "M1", head, dst); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dst, "main.go")); err != nil {
		t.Fatal("tracked file missing")
	}
	for _, n := range []string{"untracked.txt", ".git"} {
		if _, err := os.Stat(filepath.Join(dst, n)); err == nil {
			t.Fatalf("%s exported", n)
		}
	}
}

func TestExecComposeArgs(t *testing.T) {
	var got []string
	c := &ExecCompose{Run: func(_ context.Context, dir string, env []string, name string, args ...string) ([]byte, error) {
		got = append(got, name+" "+strings.Join(args, " "))
		for _, e := range env {
			if strings.Contains(e, "TOKEN") {
				t.Errorf("env leaked %s", e)
			}
		}
		if args[1] == "ls" {
			return []byte(`[{"Name":"preview-a","Status":"running(2)"}]`), nil
		}
		return nil, nil
	}}
	t.Setenv("GITHUB_TOKEN", "x")
	ctx := context.Background()
	_ = c.Up(ctx, "preview-a", t.TempDir(), "/s/compose.json")
	_ = c.Down(ctx, "preview-a", "/nonexistent", "/s/compose.json")
	p, err := c.Projects(ctx)
	if err != nil || len(p) != 1 || p[0] != "preview-a" {
		t.Fatal(p, err)
	}
	if !strings.Contains(got[0], "up -d --build --wait --remove-orphans") || !strings.Contains(got[1], "down -v --remove-orphans") {
		t.Fatalf("%v", got)
	}
}

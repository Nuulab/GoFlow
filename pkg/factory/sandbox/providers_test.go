package sandbox

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/integrations/e2b"
	"github.com/nuulab/goflow/pkg/trace"
)

/* ───────────────────────── memory ───────────────────────── */

func TestMemoryProvider(t *testing.T) {
	fx := newFixture(t)
	m := NewMemoryProvider(fx.pol)
	ctx := context.Background()
	if _, err := m.Create(ctx, Spec{}); !errors.Is(err, ErrRefused) {
		t.Fatalf("empty spec: %v", err)
	}
	bad := fx.spec()
	bad.Image = "evil/image:latest"
	if _, err := m.Create(ctx, bad); !errors.Is(err, ErrRefused) {
		t.Fatalf("policy not enforced: %v", err)
	}
	sb, err := m.Create(ctx, fx.spec())
	if err != nil || !sb.Verified || sb.State != StateStarted {
		t.Fatalf("create = %+v, %v", sb, err)
	}
	if _, err := m.Create(ctx, fx.spec()); err != nil {
		t.Fatalf("same key again: %v", err)
	}
	other := fx.spec()
	other.Key = "other"
	if _, err := m.Create(ctx, other); !errors.Is(err, ErrExists) {
		t.Fatalf("other key: %v", err)
	}
	if err := m.Verify(ctx, testSandbox, fx.spec()); err != nil {
		t.Fatal(err)
	}
	changed := fx.spec()
	changed.PidsLimit = 512
	if err := m.Verify(ctx, testSandbox, changed); !errors.Is(err, ErrMismatch) {
		t.Fatalf("verify changed spec: %v", err)
	}
	if err := m.WriteFile(ctx, testSandbox, "/work/a.txt", []byte("A"), 0); err != nil {
		t.Fatal(err)
	}
	res, err := m.Exec(ctx, testSandbox, []string{"cat", "/work/a.txt"}, ExecOptions{})
	if err != nil || string(res.Stdout) != "A" {
		t.Fatalf("cat = %+v, %v", res, err)
	}
	res, _ = m.Exec(ctx, testSandbox, []string{"nope"}, ExecOptions{})
	if res.ExitCode != 127 {
		t.Fatalf("unknown command exit = %d", res.ExitCode)
	}
	res, err = m.Exec(ctx, testSandbox, []string{"sleep", "5"}, ExecOptions{Timeout: 20 * time.Millisecond})
	if err != nil || !res.TimedOut {
		t.Fatalf("timeout = %+v, %v", res, err)
	}
	m.Handler = func(ctx context.Context, sb *MemorySandbox, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
		b, _ := io.ReadAll(stdin)
		io.WriteString(stdout, strings.ToUpper(string(b)))
		return 0, nil
	}
	res, _ = m.Exec(ctx, testSandbox, []string{"upper"}, ExecOptions{Stdin: strings.NewReader("abc")})
	if string(res.Stdout) != "ABC" {
		t.Fatalf("handler = %q", res.Stdout)
	}
	if _, err := m.Start(ctx, testSandbox, []string{"agent-host"}, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	if ms, _ := m.Sandbox(testSandbox); len(ms.Procs) != 1 {
		t.Fatal("start not recorded")
	}
	if _, err := m.ReadFile(ctx, testSandbox, "/nope"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	m.SetClock(func() time.Time { return time.Now().Add(2 * time.Hour) })
	ids, err := m.Reap(ctx, ReapOptions{Expired: true})
	if err != nil || !slices.Equal(ids, []string{testSandbox}) {
		t.Fatalf("reap = %v, %v", ids, err)
	}
	if _, err := m.Inspect(ctx, testSandbox); !errors.Is(err, ErrNotFound) {
		t.Fatalf("after reap: %v", err)
	}
}

/* ───────────────────────── driver daemon ───────────────────────── */

func startDaemon(t *testing.T, p Provider) (*Client, string, *bytes.Buffer) {
	t.Helper()
	dir, err := os.MkdirTemp("", "gfsbd")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "sandbox.sock")
	var logBuf bytes.Buffer
	var logMu sync.Mutex
	logger := slog.New(slog.NewTextHandler(writerFunc(func(b []byte) (int, error) {
		logMu.Lock()
		defer logMu.Unlock()
		return logBuf.Write(b)
	}), nil))
	srv, err := NewServer(ServerConfig{Socket: sock, Provider: p, Logger: logger})
	if err != nil {
		t.Fatal(err)
	}
	if err := srv.Listen(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- srv.Serve(ctx) }()
	t.Cleanup(func() {
		cancel()
		if err := <-done; err != nil {
			t.Errorf("serve: %v", err)
		}
	})
	return NewClient(sock), sock, &logBuf
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

func TestDaemonOverDocker(t *testing.T) {
	p, fd, fx := newTestDocker(t, nil)
	c, sock, logs := startDaemon(t, p)
	ctx := context.Background()

	fi, err := os.Stat(sock)
	if err != nil || fi.Mode().Perm() != 0o660 || fi.Mode().Type() != fs.ModeSocket {
		t.Fatalf("socket mode = %v, %v", fi.Mode(), err)
	}
	if caps := c.Capabilities(); caps.Provider != ProviderDocker || caps.Verify != VerifyFull {
		t.Fatalf("caps = %+v", caps)
	}

	// A refusal crosses the wire with every reason and is logged.
	bad := fx.spec()
	bad.Env["SLACK_TOKEN"] = "x"
	bad.User = "0:0"
	_, err = c.Create(ctx, bad)
	var re *RefusedError
	if !errors.As(err, &re) || len(re.Reasons) < 2 {
		t.Fatalf("refusal = %v", err)
	}
	// The server re-validates what a client sends (bypassing local checks).
	resp, err := c.request(ctx, http.MethodPost, "/v1/sandboxes", nil,
		strings.NewReader(`{"schema_version":"1","provider":"docker","privileged":true}`), "application/json")
	if err == nil {
		resp.Body.Close()
		t.Fatal("raw bad spec accepted")
	} else if !errors.Is(err, ErrRefused) {
		t.Fatalf("raw bad spec: %v", err)
	}

	sb, err := c.Create(ctx, fx.spec())
	if err != nil || !sb.Verified {
		t.Fatalf("create = %+v, %v", sb, err)
	}
	var streamed bytes.Buffer
	res, err := c.Exec(ctx, testSandbox, []string{"echo", "hello"}, ExecOptions{Stdout: &streamed})
	if err != nil || string(res.Stdout) != "hello\n" || streamed.String() != "hello\n" {
		t.Fatalf("exec = %+v (streamed %q), %v", res, streamed.String(), err)
	}
	res, err = c.Exec(ctx, testSandbox, []string{"fail"}, ExecOptions{})
	if err != nil || res.ExitCode != 3 || string(res.Stderr) != "boom\n" {
		t.Fatalf("fail = %+v, %v", res, err)
	}
	if err := c.WriteFile(ctx, testSandbox, "/out/r.json", []byte(`{"ok":true}`), 0o640); err != nil {
		t.Fatal(err)
	}
	got, err := c.ReadFile(ctx, testSandbox, "/out/r.json")
	if err != nil || string(got) != `{"ok":true}` {
		t.Fatalf("read = %q, %v", got, err)
	}
	if _, err := c.ReadFile(ctx, testSandbox, "/out/none"); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing: %v", err)
	}
	if _, err := c.Start(ctx, testSandbox, []string{"agent-host"}, StartOptions{}); err != nil {
		t.Fatal(err)
	}
	rc, err := c.Logs(ctx, testSandbox, LogOptions{Tail: 10})
	if err != nil {
		t.Fatal(err)
	}
	lb, _ := io.ReadAll(rc)
	rc.Close()
	if !strings.Contains(string(lb), "started: agent-host") {
		t.Fatalf("logs = %q", lb)
	}
	if err := c.Verify(ctx, testSandbox, fx.spec()); err != nil {
		t.Fatal(err)
	}
	fd.setTamper(func(c *dkContainerJSON) { c.HostConfig.CapAdd = []string{"NET_ADMIN"} })
	err = c.Verify(ctx, testSandbox, fx.spec())
	var me *MismatchError
	if !errors.As(err, &me) || me.ID != testSandbox || !strings.Contains(strings.Join(me.Diffs, ";"), "capAdd") {
		t.Fatalf("verify over the wire = %v", err)
	}
	fd.setTamper(nil)
	if _, err := c.Inspect(ctx, "missing-one"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("inspect missing: %v", err)
	}
	list, err := c.List(ctx, map[string]string{LabelJob: "job-1"})
	if err != nil || len(list) != 1 {
		t.Fatalf("list = %v, %v", list, err)
	}
	if ids, err := c.Reap(ctx, ReapOptions{Orphans: true}); err != nil || len(ids) != 1 {
		t.Fatalf("reap = %v, %v", ids, err)
	}
	if err := c.Destroy(ctx, testSandbox); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(logs.String(), "sandbox.refused") || !strings.Contains(logs.String(), "sandbox.verify_failed") {
		t.Fatalf("audit log lacks refusal/verify lines:\n%s", logs.String())
	}
}

func TestDaemonExecTimeoutAndErrors(t *testing.T) {
	m := NewMemoryProvider(nil)
	c, _, _ := startDaemon(t, m)
	ctx := context.Background()
	s := NewSpec("k1", "sb-one", "alpine@"+testDigest, "job")
	s.Provider = ProviderMemory
	if _, err := c.Create(ctx, s); err != nil {
		t.Fatal(err)
	}
	res, err := c.Exec(ctx, "sb-one", []string{"sleep", "10"}, ExecOptions{Timeout: 30 * time.Millisecond})
	if err != nil || !res.TimedOut {
		t.Fatalf("timeout = %+v, %v", res, err)
	}
	if _, err := c.Exec(ctx, "sb-one", []string{"echo"}, ExecOptions{Env: map[string]string{"AWS_SECRET_ACCESS_KEY": "x"}}); !errors.Is(err, ErrRefused) {
		t.Fatalf("credential env over the wire: %v", err)
	}
	if _, err := c.Exec(ctx, "nope", []string{"echo"}, ExecOptions{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing sandbox: %v", err)
	}
	res, err = c.Exec(ctx, "sb-one", []string{"echo", "x"}, ExecOptions{Stdin: strings.NewReader("in")})
	if err != nil || string(res.Stdout) != "x\n" {
		t.Fatalf("stdin exec = %+v, %v", res, err)
	}
}

func TestServerConfig(t *testing.T) {
	m := NewMemoryProvider(nil)
	if _, err := NewServer(ServerConfig{Provider: m}); err == nil {
		t.Error("no socket accepted")
	}
	if _, err := NewServer(ServerConfig{Socket: "/x.sock"}); err == nil {
		t.Error("no provider accepted")
	}
	if _, err := NewServer(ServerConfig{Socket: "/x.sock", Provider: m, SocketMode: 0o666}); err == nil {
		t.Error("world-writable socket accepted")
	}
	_, err := NewServer(ServerConfig{Socket: "/x.sock", Provider: m, AllowedUIDs: []int{1000}})
	if peerCredSupported != (err == nil) {
		t.Errorf("AllowedUIDs on this platform: %v", err)
	}
	// A regular file at the socket path is never removed.
	dir, _ := os.MkdirTemp("", "gfsbs")
	t.Cleanup(func() { os.RemoveAll(dir) })
	path := filepath.Join(dir, "s.sock")
	os.WriteFile(path, []byte("keep"), 0o600)
	srv, _ := NewServer(ServerConfig{Socket: path, Provider: m})
	if err := srv.Listen(); err == nil {
		t.Fatal("listened over a regular file")
	}
	if b, _ := os.ReadFile(path); string(b) != "keep" {
		t.Fatal("regular file was replaced")
	}
}

/* ───────────────────────── e2b ───────────────────────── */

type fakeE2B struct {
	mu    sync.Mutex
	boxes map[string]string // id → template
	files map[string]string
	runs  []string
}

func (f *fakeE2B) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	switch {
	case r.Method == "POST" && r.URL.Path == "/sandboxes":
		var body struct{ Template string }
		json.NewDecoder(r.Body).Decode(&body)
		id := "e2b-" + body.Template
		f.boxes[id] = body.Template
		json.NewEncoder(w).Encode(map[string]string{"sandboxId": id, "template": body.Template})
	case r.Method == "GET" && len(parts) == 2:
		tpl, ok := f.boxes[parts[1]]
		if !ok {
			http.Error(w, "gone", 404)
			return
		}
		json.NewEncoder(w).Encode(map[string]string{"sandboxId": parts[1], "template": tpl})
	case r.Method == "DELETE" && len(parts) == 2:
		delete(f.boxes, parts[1])
	case len(parts) == 4 && parts[2] == "code":
		var body struct{ Code string }
		json.NewDecoder(r.Body).Decode(&body)
		f.runs = append(f.runs, body.Code)
		json.NewEncoder(w).Encode(map[string]any{"stdout": "ran\n", "exitCode": 0})
	case len(parts) == 3 && parts[2] == "files" && r.Method == "POST":
		var body struct{ Path, Content string }
		json.NewDecoder(r.Body).Decode(&body)
		f.files[body.Path] = body.Content
	case len(parts) == 3 && parts[2] == "files":
		json.NewEncoder(w).Encode(map[string]string{"content": f.files[r.URL.Query().Get("path")]})
	default:
		http.Error(w, "unhandled", 404)
	}
}

func TestE2BProvider(t *testing.T) {
	fe := &fakeE2B{boxes: map[string]string{}, files: map[string]string{}}
	hs := httptest.NewServer(fe)
	t.Cleanup(hs.Close)
	client := e2b.New("test-key").WithBaseURL(hs.URL)
	ctx := context.Background()

	strict, _ := NewE2BProvider(E2BConfig{Client: client, Templates: []string{"base"}})
	s := NewSpec("k1", "sb-e2b", "base", "job")
	s.Provider = ProviderE2B
	if _, err := strict.Create(ctx, s); !errors.Is(err, ErrRefused) || !strings.Contains(err.Error(), "AllowNetwork") {
		t.Fatalf("network not refused: %v", err)
	}

	p, _ := NewE2BProvider(E2BConfig{Client: client, Templates: []string{"base"}, AllowNetwork: true})
	withBind := s.Clone()
	withBind.Mounts = append(withBind.Mounts, Mount{Type: "bind", Source: "/srv/x", Target: "/work"})
	if _, err := p.Create(ctx, withBind); !errors.Is(err, ErrRefused) {
		t.Fatalf("bind mount on e2b: %v", err)
	}
	wrongTpl := s.Clone()
	wrongTpl.Image = "other"
	if _, err := p.Create(ctx, wrongTpl); !errors.Is(err, ErrRefused) {
		t.Fatalf("template allow-list: %v", err)
	}

	sb, err := p.Create(ctx, s)
	if err != nil || !sb.Verified || sb.ContainerID != "e2b-base" {
		t.Fatalf("create = %+v, %v", sb, err)
	}
	res, err := p.Exec(ctx, "sb-e2b", []string{"echo", "it's here"}, ExecOptions{Env: map[string]string{"A": "b c"}, WorkDir: "/tmp"})
	if err != nil || string(res.Stdout) != "ran\n" {
		t.Fatalf("exec = %+v, %v", res, err)
	}
	if got := fe.runs[len(fe.runs)-1]; got != `cd /tmp && env 'A=b c' echo 'it'\''s here'` {
		t.Fatalf("shell line = %s", got)
	}
	if err := p.WriteFile(ctx, "sb-e2b", "/tmp/a", []byte("A"), 0); err != nil {
		t.Fatal(err)
	}
	if b, err := p.ReadFile(ctx, "sb-e2b", "/tmp/a"); err != nil || string(b) != "A" {
		t.Fatalf("read = %q, %v", b, err)
	}
	if _, err := p.Logs(ctx, "sb-e2b", LogOptions{}); !errors.Is(err, ErrUnsupported) {
		t.Fatalf("logs: %v", err)
	}
	if caps := p.Capabilities(); caps.Verify != VerifyLimited || caps.EnforcesNetwork || caps.HostMounts {
		t.Fatalf("caps = %+v", caps)
	}
	// E2B forgets the sandbox: Verify notices.
	fe.mu.Lock()
	delete(fe.boxes, "e2b-base")
	fe.mu.Unlock()
	if err := p.Verify(ctx, "sb-e2b", s); !errors.Is(err, ErrMismatch) {
		t.Fatalf("verify gone: %v", err)
	}
	if err := p.Destroy(ctx, "sb-e2b"); err != nil {
		t.Fatal(err)
	}
	if list, _ := p.List(ctx, nil); len(list) != 0 {
		t.Fatalf("list after destroy = %v", list)
	}
}

/* ───────────────────────── tracing ───────────────────────── */

type spanRec struct {
	mu    sync.Mutex
	spans []trace.SpanData
}

func (r *spanRec) OnStart(trace.SpanData) {}
func (r *spanRec) OnEnd(s trace.SpanData) {
	r.mu.Lock()
	r.spans = append(r.spans, s)
	r.mu.Unlock()
}

func TestTracing(t *testing.T) {
	p, _, fx := newTestDocker(t, nil)
	rec := &spanRec{}
	ctx := trace.WithRecorder(context.Background(), rec)
	if _, err := p.Create(ctx, fx.spec()); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Exec(ctx, testSandbox, []string{"echo", "hi"}, ExecOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := p.Destroy(ctx, testSandbox); err != nil {
		t.Fatal(err)
	}
	bad := fx.spec()
	bad.User = "0:0"
	_, _ = p.Create(ctx, bad)

	byName := map[string][]trace.SpanData{}
	for _, s := range rec.spans {
		byName[s.Name] = append(byName[s.Name], s)
	}
	create := byName["sandbox.create"]
	if len(create) != 2 || create[0].Kind != trace.KindInternal || create[0].Attrs[AttrSandboxID] != testSandbox ||
		create[0].Attrs[AttrImage] != fx.spec().Image || create[0].Status != trace.StatusOK {
		t.Fatalf("create spans = %+v", create)
	}
	if create[1].Status != trace.StatusError {
		t.Fatalf("refused create span status = %s", create[1].Status)
	}
	exec := byName["sandbox.exec"]
	if len(exec) != 1 || exec[0].Kind != trace.KindTool || exec[0].Attrs[AttrCommand] != "echo hi" || exec[0].Attrs["exit_code"] != 0 {
		t.Fatalf("exec spans = %+v", exec)
	}
	if d := byName["sandbox.destroy"]; len(d) != 1 || d[0].Attrs[AttrSandboxID] != testSandbox {
		t.Fatalf("destroy spans = %+v", d)
	}
	// The create span is the parent of the verify span inside it.
	if v := byName["sandbox.verify"]; len(v) != 0 {
		t.Fatalf("internal verify should not open its own span: %+v", v)
	}
}

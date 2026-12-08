package gate

import (
	"bytes"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/sandbox"
)

// hostBox is a MemoryProvider whose commands and files go to a real
// directory on the host, mapped at /work: the sandbox API with a real Go
// module behind it.
type hostBox struct {
	*sandbox.MemoryProvider
	dir string
}

func (h *hostBox) host(p string) (string, error) {
	rel, ok := strings.CutPrefix(p, "/work/")
	if !ok {
		return "", errors.New("outside /work: " + p)
	}
	return filepath.Join(h.dir, filepath.FromSlash(rel)), nil
}

func (h *hostBox) ReadFile(_ context.Context, _ string, p string) ([]byte, error) {
	hp, err := h.host(p)
	if err != nil {
		return nil, err
	}
	return os.ReadFile(hp)
}

func (h *hostBox) WriteFile(_ context.Context, _ string, p string, data []byte, mode fs.FileMode) error {
	hp, err := h.host(p)
	if err != nil {
		return err
	}
	return os.WriteFile(hp, data, mode)
}

func newHostBox(t *testing.T, dir string) (*Box, *hostBox) {
	t.Helper()
	mp := sandbox.NewMemoryProvider(nil)
	mp.Handler = func(ctx context.Context, _ *sandbox.MemorySandbox, cmd []string, stdin io.Reader, stdout, stderr io.Writer) (int, error) {
		c := exec.CommandContext(ctx, cmd[0], cmd[1:]...)
		c.Dir, c.Stdin, c.Stdout, c.Stderr = dir, stdin, stdout, stderr
		c.Env = append(os.Environ(), "GOFLAGS=-mod=mod", "GOTOOLCHAIN=local")
		err := c.Run()
		var ee *exec.ExitError
		if errors.As(err, &ee) {
			return ee.ExitCode(), nil
		}
		if err != nil {
			return 127, nil
		}
		return 0, nil
	}
	hb := &hostBox{MemoryProvider: mp, dir: dir}
	spec := sandbox.NewSpec("gate-test", "gate-test", "registry.example.com/gate:1", "job-1")
	spec.Provider = sandbox.ProviderMemory
	if _, err := mp.Create(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	return &Box{Provider: hb, ID: "gate-test"}, hb
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = dir
	out, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

const calcSrc = `package calc

// Max returns the larger of a and b.
func Max(a, b int) int {
	if a > b {
		return a
	}
	return b
}

// IsPositive reports whether n is above zero.
func IsPositive(n int) bool {
	return n > 0
}
`

const calcTest = `package calc

import "testing"

func TestMax(t *testing.T) {
	if Max(1, 2) != 2 || Max(3, 1) != 3 {
		t.Fatal("max")
	}
}
`

const positiveTest = `package calc

import "testing"

func TestIsPositive(t *testing.T) {
	if !IsPositive(1) || IsPositive(0) || IsPositive(-1) {
		t.Fatal("positive")
	}
}
`

func goModule(t *testing.T) (dir, base, head string) {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH")
	}
	dir = t.TempDir()
	must := func(err error) {
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module example.com/m\n\ngo 1.22\n"), 0o644))
	must(os.MkdirAll(filepath.Join(dir, "calc"), 0o755))
	must(os.WriteFile(filepath.Join(dir, "calc", "doc.go"), []byte("// Package calc does sums.\npackage calc\n"), 0o644))
	git(t, dir, "init", "-q", "-b", "main")
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "base")
	base = git(t, dir, "rev-parse", "HEAD")
	must(os.WriteFile(filepath.Join(dir, "calc", "calc.go"), []byte(calcSrc), 0o644))
	must(os.WriteFile(filepath.Join(dir, "calc", "calc_test.go"), []byte(calcTest), 0o644))
	git(t, dir, "add", ".")
	git(t, dir, "commit", "-q", "-m", "add calc")
	head = git(t, dir, "rev-parse", "HEAD")
	return dir, base, head
}

func TestGateOnRealGoModule(t *testing.T) {
	dir, base, head := goModule(t)
	box, _ := newHostBox(t, dir)
	ctx := context.Background()
	cs, err := LoadChangeSet(ctx, box, base, head)
	if err != nil {
		t.Fatal(err)
	}
	if cs.HeadSHA != head || cs.TreeSHA == "" || len(cs.Files) != 2 {
		t.Fatalf("change set %+v", cs)
	}
	prof := GoProfile()
	prof.Bites = &BitesStep{MutantTimeout: 2 * time.Minute}
	r := &Runner{Profile: prof.Name, Steps: prof.Steps(nil), RulesHash: prof.RulesHash()}
	res := r.Run(ctx, cs, box)
	for _, s := range res.Stages {
		t.Logf("%s %s %s", s.Stage, s.Outcome, s.Detail)
	}
	if res.Stage("static").Outcome != Pass || res.Stage("unit").Outcome != Pass || res.Stage("e2e").Outcome != Skipped {
		t.Fatalf("stages %+v", res.Stages)
	}
	bites := res.Stage("bites")
	rep, _ := bites.Data.(BitesReport)
	if bites.Outcome != Fail || res.Result != Fail || len(rep.SurvivingLines) != 1 || rep.SurvivingLines[0] != "calc/calc.go:13" || rep.Killed == 0 {
		t.Fatalf("bites %+v %+v", bites, rep)
	}
	// The file is restored after mutation.
	if b, _ := os.ReadFile(filepath.Join(dir, "calc", "calc.go")); string(b) != calcSrc {
		t.Fatal("calc.go was not restored")
	}
	for _, s := range res.Stages {
		if !strings.HasPrefix(s.InputDigest, "sha256:") || s.RulesHash != prof.RulesHash() {
			t.Fatalf("stage %s digest %q rules %q", s.Stage, s.InputDigest, s.RulesHash)
		}
	}
	if d := InputDigest(&CommandStep{StepID: "unit", Commands: prof.Unit}, cs, prof.RulesHash()); d != res.Stage("unit").InputDigest {
		t.Fatal("input digest is not stable")
	}

	// Sign and verify; a tampered result fails.
	pub, priv, _ := ed25519.GenerateKey(rand.Reader)
	sr, err := Sign(res, Ed25519Signer{ID: "runner-1", Key: priv})
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(sr, pub); err != nil {
		t.Fatal(err)
	}
	res.Result = Pass
	if err := Verify(sr, pub); err == nil {
		t.Fatal("tampered result verified")
	}

	// A test for IsPositive kills the surviving mutant.
	if err := os.WriteFile(filepath.Join(dir, "calc", "positive_test.go"), []byte(positiveTest), 0o644); err != nil {
		t.Fatal(err)
	}
	out := (&BitesStep{}).Run(ctx, cs, box)
	if out.Outcome != Pass {
		t.Fatalf("bites with the new test: %+v", out)
	}

	// Report mode never fails the result.
	os.Remove(filepath.Join(dir, "calc", "positive_test.go"))
	r2 := &Runner{Steps: []GateStep{&BitesStep{StepMode: Report}}}
	if res2 := r2.Run(ctx, cs, box); res2.Result != Pass || res2.Stages[0].Outcome != Fail || res2.Stages[0].Counts {
		t.Fatalf("report mode: %+v", res2)
	}
}

func TestStaticFailsOnUnformattedCode(t *testing.T) {
	dir, base, _ := goModule(t)
	if err := os.WriteFile(filepath.Join(dir, "calc", "ugly.go"), []byte("package calc\nfunc   Ugly( ) {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	box, _ := newHostBox(t, dir)
	out := (&CommandStep{StepID: "static", Commands: GoProfile().Static}).Run(context.Background(), ChangeSet{BaseSHA: base}, box)
	if out.Outcome != Fail || !strings.Contains(out.Checks[0].Detail, "ugly.go") || out.Reproduce != "gofmt -l ." {
		t.Fatalf("%+v", out)
	}
}

type panicStep struct{}

func (panicStep) ID() string                                       { return "boom" }
func (panicStep) Mode() Mode                                       { return Enforce }
func (panicStep) Run(context.Context, ChangeSet, *Box) StepOutcome { panic("kaboom") }

type slowStep struct{ cleaned *bool }

func (slowStep) ID() string { return "slow" }
func (slowStep) Mode() Mode { return Enforce }
func (s slowStep) Run(ctx context.Context, _ ChangeSet, _ *Box) StepOutcome {
	<-ctx.Done()
	time.Sleep(10 * time.Millisecond)
	return StepOutcome{Outcome: Pass}
}
func (s slowStep) Cleanup(context.Context, *Box) { *s.cleaned = true }

func TestRunnerErrorsAreNotPasses(t *testing.T) {
	mp := sandbox.NewMemoryProvider(nil)
	spec := sandbox.NewSpec("k1", "gate-mem", "registry.example.com/gate:1", "job")
	if _, err := mp.Create(context.Background(), spec); err != nil {
		t.Fatal(err)
	}
	box := &Box{Provider: mp, ID: "gate-mem"}
	cleaned := false
	r := &Runner{StepTimeout: 50 * time.Millisecond, Steps: []GateStep{
		&CommandStep{StepID: "static", Commands: []Command{{Name: "ok", Argv: []string{"true"}}}},
		panicStep{},
		slowStep{cleaned: &cleaned},
		&CommandStep{StepID: "unit", StepMode: Report, Commands: []Command{{Name: "t", Argv: []string{"false"}}}},
	}}
	res := r.Run(context.Background(), ChangeSet{HeadSHA: "abc"}, box)
	if res.Result != Error || !strings.Contains(res.Cause, "boom") || !strings.Contains(res.Cause, "slow") {
		t.Fatalf("%+v", res)
	}
	if res.Stage("boom").Outcome != Error || res.Stage("slow").Outcome != Error || !cleaned {
		t.Fatalf("%+v cleaned=%v", res.Stages, cleaned)
	}
	if u := res.Stage("unit"); u.Outcome != Fail || u.Counts {
		t.Fatalf("%+v", u)
	}
	// A missing command (exit 127) fails; it does not pass.
	out := (&CommandStep{StepID: "x", Commands: []Command{{Name: "missing", Argv: []string{"nope"}}}}).Run(context.Background(), ChangeSet{}, box)
	if out.Outcome != Fail {
		t.Fatalf("%+v", out)
	}
	if (&E2EStep{}).Run(context.Background(), ChangeSet{}, box).Outcome != Skipped {
		t.Fatal("e2e without a replayer must skip")
	}
}

func TestParseUnifiedDiff(t *testing.T) {
	diff := `diff --git a/a.go b/a.go
index 1..2 100644
--- a/a.go
+++ b/a.go
@@ -3 +3,2 @@ func x() {
-	old
+	new1
+	new2
@@ -10,2 +11,0 @@
-	gone
-	gone
diff --git a/new.go b/new.go
new file mode 100644
--- /dev/null
+++ b/new.go
@@ -0,0 +1,3 @@
+package x
+
+var y = 1
diff --git a/old.go b/old.go
deleted file mode 100644
--- a/old.go
+++ /dev/null
@@ -1 +0,0 @@
-package x
`
	files := ParseUnifiedDiff(diff)
	if len(files) != 3 {
		t.Fatalf("%+v", files)
	}
	if f := files[0]; f.Path != "a.go" || f.Status != "M" || len(f.Added) != 2 || f.Added[0] != 3 || f.Added[1] != 4 {
		t.Fatalf("%+v", f)
	}
	if f := files[1]; f.Path != "new.go" || f.Status != "A" || len(f.Added) != 3 {
		t.Fatalf("%+v", f)
	}
	if f := files[2]; f.Path != "old.go" || f.Status != "D" || len(f.Added) != 0 {
		t.Fatalf("%+v", f)
	}
}

func TestCanonicalAndRulesHash(t *testing.T) {
	a, _ := Canonical(map[string]any{"b": 1, "a": []int{2}})
	b, _ := Canonical(struct {
		B int   `json:"b"`
		A []int `json:"a"`
	}{1, []int{2}})
	if !bytes.Equal(a, b) || string(a) != `{"a":[2],"b":1}` {
		t.Fatalf("%s %s", a, b)
	}
	if GoProfile().RulesHash() == NodeProfile().RulesHash() {
		t.Fatal("different rules, same hash")
	}
}

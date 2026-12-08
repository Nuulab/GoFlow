package runner

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/factory/agenthost"
	"github.com/nuulab/goflow/pkg/factory/gate"
	"github.com/nuulab/goflow/pkg/factory/sandbox"
)

// TestRunnerRealDocker runs one job against a real Docker daemon: a hardened
// sandbox is created and verified, the run folder is mounted read-only with
// the tokens in it, a stand-in agent (sh) writes the event stream to
// /out/events.jsonl and an evidence file, and everything is destroyed. It
// runs only with GOFLOW_TEST_DOCKER=1 and pulls alpine:3.20 (override with
// GOFLOW_TEST_DOCKER_IMAGE).
func TestRunnerRealDocker(t *testing.T) {
	if os.Getenv("GOFLOW_TEST_DOCKER") != "1" {
		t.Skip("set GOFLOW_TEST_DOCKER=1 to run against a real Docker daemon")
	}
	image := os.Getenv("GOFLOW_TEST_DOCKER_IMAGE")
	if image == "" {
		image = "alpine:3.20"
	}
	ref, err := sandbox.ParseImageRef(image)
	if err != nil {
		t.Fatal(err)
	}
	root, err := os.MkdirTemp("", "gfrd")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(root)
	pol := sandbox.DefaultPolicy()
	pol.ImageRegistries = []string{ref.Repository}
	pol.AllowUnpinnedImages = !ref.Pinned()
	pol.MountRoots = []string{root}
	pol.PerSandboxRoots = []string{filepath.Join(root, "work"), filepath.Join(root, "out"), filepath.Join(root, "run")}
	prov, err := sandbox.NewDockerProvider(sandbox.DockerConfig{Policy: pol})
	if err != nil {
		t.Fatal(err)
	}
	job := &Job{ID: "docker-it-1", RunID: "run-docker-it-1", Kind: "build", Role: "dev", Toolchain: "shell", Prompt: "x",
		Route: &agenthost.Route{ID: "r", Adapter: "anthropic", ModelID: "m"}, Budget: agenthost.Budget{WallClockMinutes: 2}}
	sb := SandboxName(job.ID)
	work := filepath.Join(root, "work", sb)
	if err := os.MkdirAll(work, 0o777); err != nil {
		t.Fatal(err)
	}
	_ = os.Chmod(work, 0o777)
	results := make(chan *Result, 1)
	r, err := New(Config{
		Provider: prov, Tokens: &LocalControlPlane{}, Results: sinkResults{results},
		Evidence:   DirEvidence{Root: filepath.Join(root, "evidence")},
		Roots:      Roots{Work: filepath.Join(root, "work"), Out: filepath.Join(root, "out"), Run: filepath.Join(root, "run")},
		Images:     map[string]string{"shell": image},
		Profiles:   map[string]gate.ToolchainProfile{"shell": {Name: "shell"}},
		GatewayURL: "http://gateway.factory.internal",
		EventsFile: true,
		SandboxUID: -1,
		AgentCommand: []string{"sh", "-c", `test -f /run/factory/token/run.jwt && test -f /run/factory/context.json && ` +
			`echo evidence > /out/report.txt && ` +
			`printf '{"kind":"session_end","data":{"exit_code":0,"end_reason":"completed"}}\n' >> /out/events.jsonl`},
		StartTimeout: time.Minute,
	})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	res := r.Handle(ctx, job)
	if res.Status != StatusSucceeded || !res.Verified || res.Events != 1 {
		t.Fatalf("result %+v", res)
	}
	if b, _ := os.ReadFile(filepath.Join(root, "evidence", sb, "report.txt")); string(b) != "evidence\n" {
		t.Fatalf("evidence %q", b)
	}
	if list, _ := prov.List(ctx, map[string]string{sandbox.LabelSandbox: sb}); len(list) != 0 {
		t.Fatalf("sandbox left behind: %+v", list)
	}
}

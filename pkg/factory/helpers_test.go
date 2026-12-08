package factory

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// newTestRepo creates a git repository with one commit on main.
func newTestRepo(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
			"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com", "GIT_CONFIG_GLOBAL="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	run("init", "-q", "-b", "main")
	writeFile(t, filepath.Join(dir, "README.md"), "# Demo\n")
	run("add", "-A")
	run("commit", "-q", "-m", "initial")
	return dir
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func gitOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(context.Background(), dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

func newTestFactory(t *testing.T, mutate ...func(*Config)) *Factory {
	t.Helper()
	tmp := t.TempDir()
	cfg := Config{
		Store:         NewMemoryStore(),
		WorkspaceRoot: filepath.Join(tmp, "ws"),
		KeyPath:       filepath.Join(tmp, "keys", "receipt.ed25519"),
		StageAttempts: 1,
		GitHubToken:   "-", // never read from the environment in tests
	}
	for _, m := range mutate {
		m(&cfg)
	}
	f, err := New(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.Close() })
	return f
}

var passingChecks = []Check{
	{Name: "readme", Command: "test -f README.md", TimeoutSeconds: 30},
	{Name: "work-order-doc", Command: "ls factory/*.md", TimeoutSeconds: 30},
}

func newLocalProject(t *testing.T, f *Factory, key string, checks []Check) (*Project, string) {
	t.Helper()
	repo := newTestRepo(t)
	p, err := f.CreateProject(context.Background(), ProjectInput{
		Key: key, Name: "Demo " + key,
		Repo:     Repo{Provider: ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &ProjectSettings{Checks: checks, Simulated: true},
	})
	if err != nil {
		t.Fatal(err)
	}
	return p, repo
}

func newWorkOrder(t *testing.T, f *Factory, projectID string, tier RiskTier, labels ...string) *WorkOrder {
	t.Helper()
	wo, err := f.CreateWorkOrder(context.Background(), projectID, WorkOrderInput{
		Title:              "Add a status page",
		Description:        "Show the build status on a page.",
		AcceptanceCriteria: []string{"The page shows the build status", "The page links to the README"},
		RiskTier:           tier,
		Labels:             labels,
		CreatedBy:          "pat",
	})
	if err != nil {
		t.Fatal(err)
	}
	return wo
}

// waitStatus polls until the mission reaches one of statuses.
func waitStatus(t *testing.T, f *Factory, missionID string, statuses ...MissionStatus) *Mission {
	t.Helper()
	deadline := time.Now().Add(60 * time.Second)
	var m *Mission
	for time.Now().Before(deadline) {
		var err error
		m, err = f.GetMission(context.Background(), missionID)
		if err != nil {
			t.Fatal(err)
		}
		if slices.Contains(statuses, m.Status) {
			return m
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("mission %s stayed %s (reason %q), want one of %v; stages: %s", m.Key, m.Status, m.BlockedReason, statuses, stageSummary(m))
	return nil
}

func stageSummary(m *Mission) string {
	var b strings.Builder
	for _, s := range m.Stages {
		b.WriteString("\n  " + s.Name + "=" + string(s.Status) + " " + s.Summary + " " + s.Error)
	}
	return b.String()
}

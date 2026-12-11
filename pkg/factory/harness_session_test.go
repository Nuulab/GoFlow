package factory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFactory_UseCodingHarnessEndToEnd(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	repo := newTestRepo(t)
	sessionsDir := t.TempDir()
	extDir := t.TempDir()

	jsExt := `
		harness.on("before_tool", function(ev) {
			return undefined;
		});
		harness.registerCommand("factory_ping", "ping from factory ext", function(a) {
			return "ok:" + a;
		});
	`
	if err := os.WriteFile(filepath.Join(extDir, "factory_hook.js"), []byte(jsExt), 0o644); err != nil {
		t.Fatal(err)
	}

	f := newTestFactory(t)
	proj, err := f.CreateProject(ctx, ProjectInput{
		Key:  "CH",
		Name: "Coding Harness Project",
		Repo: Repo{
			Provider:      ProviderLocal,
			Path:          repo,
			DefaultBranch: "main",
		},
		Settings: &ProjectSettings{
			Checks:         passingChecks,
			Simulated:      true,
			AutoMergeTiers: DefaultAutoMergeTiers,
			Harness: &HarnessConfig{
				UseCodingHarness:        true,
				CodingHarnessProfile:    "safe",
				CodingHarnessExtensions: []string{extDir},
				CodingHarnessSessionDir: sessionsDir,
			},
		},
	})
	if err != nil {
		t.Fatalf("CreateProject: %v", err)
	}

	wo := newWorkOrder(t, f, proj.ID, TierT1)
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatalf("StartWorkOrder: %v", err)
	}

	final := waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if final.Status != MissionMerged {
		t.Fatalf("expected MissionMerged, got %s (%s)%s", final.Status, final.BlockedReason, stageSummary(final))
	}

	// Verify per-stage JSONL tree session logs were persisted outside the git repo.
	entries, err := os.ReadDir(sessionsDir)
	if err != nil {
		t.Fatalf("ReadDir(sessionsDir): %v", err)
	}
	jsonlCount := 0
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".jsonl") {
			jsonlCount++
		}
	}
	if jsonlCount < 3 {
		t.Fatalf("expected >= 3 per-stage JSONL transcripts (sa/dev/acceptance/critic), got %d", jsonlCount)
	}

	// Also verify NewCodingSession helper creates a live harness session with extensions loaded.
	sess, err := f.NewCodingSession(proj, repo, CodingSessionOptions{})
	if err != nil {
		t.Fatalf("NewCodingSession: %v", err)
	}
	out, err := sess.RunCommand(ctx, "/factory_ping test")
	if err != nil || out != "ok:test" {
		t.Fatalf("extension command on NewCodingSession: out=%q err=%v", out, err)
	}
}

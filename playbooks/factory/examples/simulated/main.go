// Command simulated is adoption path 2 in miniature: the factory core
// (pkg/factory) runs whole missions in-process against a temporary git
// repository, with every agent on the scripted model, so no API key is
// needed. The QA gate is never simulated: the project's checks really run.
//
//	go run ./playbooks/factory/examples/simulated
//
// It runs two work orders:
//   - a t1 one, which merges on its passing, signed receipt with no person;
//   - a t3 one, which waits at awaiting_review until a person approves it.
//
// Requires git on PATH.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/factory"
)

func main() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	if err := run(ctx, os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, "simulated:", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, w io.Writer) error {
	tmp, err := os.MkdirTemp("", "goflow-factory-sim-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)

	repo, err := newRepo(filepath.Join(tmp, "repo"))
	if err != nil {
		return err
	}
	fmt.Fprintln(w, "repo     ", repo)

	f, err := factory.New(factory.Config{
		Store:         factory.NewMemoryStore(),
		WorkspaceRoot: filepath.Join(tmp, "workspaces"),
		KeyPath:       filepath.Join(tmp, "receipt.ed25519"),
		GitHubToken:   "-", // local repository only; never read $GITHUB_TOKEN
	})
	if err != nil {
		return err
	}
	if err := f.Start(ctx); err != nil {
		return err
	}
	defer f.Close()

	p, err := f.CreateProject(ctx, factory.ProjectInput{
		Key:  "SIM",
		Name: "Simulated demo",
		Repo: factory.Repo{Provider: factory.ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &factory.ProjectSettings{
			Simulated: true,
			Checks: []factory.Check{
				{Name: "readme", Command: "test -f README.md", TimeoutSeconds: 30},
				{Name: "work-order-doc", Command: "ls factory/*.md", TimeoutSeconds: 30},
			},
		},
	})
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "project   %s (%s), receipt key %s\n", p.Key, p.ID, f.PublicKey().KeyID)

	// ── A t1 work order: merges by itself on a passing receipt ─────────
	m, err := startWorkOrder(ctx, f, p.ID, factory.TierT1, "Add a status page")
	if err != nil {
		return err
	}
	if m, err = waitFor(ctx, f, m.ID, factory.MissionMerged, factory.MissionBlocked); err != nil {
		return err
	}
	report(w, m)
	if m.Status != factory.MissionMerged {
		return fmt.Errorf("%s ended %s (%s)", m.Key, m.Status, m.BlockedReason)
	}
	if err := verify(ctx, w, f, m); err != nil {
		return err
	}

	// ── A t3 work order: waits for exactly one person ───────────────────
	m3, err := startWorkOrder(ctx, f, p.ID, factory.TierT3, "Rotate the signing key")
	if err != nil {
		return err
	}
	if m3, err = waitFor(ctx, f, m3.ID, factory.MissionAwaitingReview, factory.MissionBlocked); err != nil {
		return err
	}
	report(w, m3)
	pending, err := f.ListApprovals(ctx, string(factory.ApprovalPending))
	if err != nil || len(pending) == 0 {
		return fmt.Errorf("no pending approval for %s (%v)", m3.Key, err)
	}
	a := pending[0]
	if _, err := f.ApproveApproval(ctx, a.ID, factory.ApprovalDecision{DecidedBy: "agent:critic"}); err == nil {
		return fmt.Errorf("an agent's approval was accepted")
	} else {
		fmt.Fprintf(w, "refused   approval by agent:critic: %v\n", err)
	}
	if _, err := f.ApproveApproval(ctx, a.ID, factory.ApprovalDecision{DecidedBy: "alice", Comment: "receipt and diff reviewed"}); err != nil {
		return err
	}
	fmt.Fprintln(w, "approved  by alice")
	if m3, err = waitFor(ctx, f, m3.ID, factory.MissionMerged, factory.MissionBlocked); err != nil {
		return err
	}
	report(w, m3)
	if m3.Status != factory.MissionMerged {
		return fmt.Errorf("%s ended %s (%s)", m3.Key, m3.Status, m3.BlockedReason)
	}

	log, err := gitOut(repo, "log", "--oneline", "-5", "main")
	if err != nil {
		return err
	}
	fmt.Fprintf(w, "main:\n%s", indent(log))
	return nil
}

func startWorkOrder(ctx context.Context, f *factory.Factory, projectID string, tier factory.RiskTier, title string) (*factory.Mission, error) {
	wo, err := f.CreateWorkOrder(ctx, projectID, factory.WorkOrderInput{
		Title:              title,
		Description:        "A demo work order for the simulated factory.",
		AcceptanceCriteria: []string{"The change is documented", "The README still exists"},
		RiskTier:           tier,
		CreatedBy:          "pat",
	})
	if err != nil {
		return nil, err
	}
	return f.StartWorkOrder(ctx, wo.ID)
}

// waitFor polls until the mission reaches one of statuses.
func waitFor(ctx context.Context, f *factory.Factory, id string, statuses ...factory.MissionStatus) (*factory.Mission, error) {
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	for {
		m, err := f.GetMission(ctx, id)
		if err != nil {
			return nil, err
		}
		for _, s := range statuses {
			if m.Status == s {
				return m, nil
			}
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("mission %s still %s: %w", m.Key, m.Status, ctx.Err())
		case <-tick.C:
		}
	}
}

func report(w io.Writer, m *factory.Mission) {
	var stages []string
	for _, s := range m.Stages {
		stages = append(stages, s.Name+":"+string(s.Status))
	}
	fmt.Fprintf(w, "mission   %s %s tier %s  [%s]\n", m.Key, m.Status, m.RiskTier, strings.Join(stages, " "))
	if m.MergeDecision != nil {
		fmt.Fprintf(w, "decision  %s: %s\n", m.MergeDecision.Decision, m.MergeDecision.Reason)
	}
}

func verify(ctx context.Context, w io.Writer, f *factory.Factory, m *factory.Mission) error {
	r, err := f.GetReceipt(ctx, m.ReceiptID)
	if err != nil {
		return err
	}
	for _, c := range r.Checks {
		fmt.Fprintf(w, "check     %-15s %s (%d ms)\n", c.Name, c.Status, c.DurationMs)
	}
	if err := factory.VerifyReceipt(r, f.Signer().PublicKey()); err != nil {
		return fmt.Errorf("receipt %s: %w", r.ID, err)
	}
	res := f.VerifyReceipt(ctx, r, r.HeadSHA)
	fmt.Fprintf(w, "receipt   %s verdict %s; %s\n", r.ID, r.Verdict, res.Reason)
	return nil
}

func newRepo(dir string) (string, error) {
	if _, err := exec.LookPath("git"); err != nil {
		return "", fmt.Errorf("git is required: %w", err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(dir, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		return "", err
	}
	for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"}, {"commit", "-q", "-m", "initial"}} {
		if _, err := gitOut(dir, args...); err != nil {
			return "", err
		}
	}
	return dir, nil
}

func gitOut(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_AUTHOR_NAME=Factory Demo", "GIT_AUTHOR_EMAIL=demo@example.com",
		"GIT_COMMITTER_NAME=Factory Demo", "GIT_COMMITTER_EMAIL=demo@example.com",
		"GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return string(out), nil
}

func indent(s string) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	for i := range lines {
		lines[i] = "          " + lines[i]
	}
	return strings.Join(lines, "\n") + "\n"
}

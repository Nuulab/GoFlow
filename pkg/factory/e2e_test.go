package factory

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
)

// TestE2EAutoMergeT1 runs the whole loop in simulated mode against a local
// repository: plan → implement → validate → critic → qa → merge, and a t1
// work order merges into main on its signed receipt with no person.
func TestE2EAutoMergeT1(t *testing.T) {
	spans := trace.NewMemoryStore(100)
	trace.SetRecorder(spans)
	t.Cleanup(func() { trace.SetRecorder(nil) })

	f := newTestFactory(t)
	ctx := context.Background()
	p, repo := newLocalProject(t, f, "GF", passingChecks)
	events, cancel := f.Subscribe(EventFilter{ProjectID: p.ID})
	defer cancel()

	wo := newWorkOrder(t, f, p.ID, TierT1)
	if wo.Key != "GF-1" || wo.Status != WOApproved {
		t.Fatalf("work order %s %s", wo.Key, wo.Status)
	}
	mainBefore := gitOut(t, repo, "rev-parse", "main")

	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Branch != "factory/GF-1-1" || m.Key != "GF-M1" {
		t.Fatalf("mission %s on %s", m.Key, m.Branch)
	}
	m = waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("mission %s: %s (%s)%s", m.Key, m.Status, m.BlockedReason, stageSummary(m))
	}
	if err := f.Wait(ctx, m.ID); err != nil {
		t.Fatal(err)
	}

	for _, s := range m.Stages {
		if s.Status != StagePassed {
			t.Errorf("stage %s = %s (%s %s)", s.Name, s.Status, s.Summary, s.Error)
		}
		if s.Attempts != 1 {
			t.Errorf("stage %s attempts = %d", s.Name, s.Attempts)
		}
	}
	if m.MergeDecision == nil || m.MergeDecision.Decision != DecisionAutoMerge || m.MergeDecision.Tier != TierT1 {
		t.Fatalf("merge decision %+v", m.MergeDecision)
	}
	if m.Usage.TokensIn == 0 || m.Usage.TokensOut == 0 {
		t.Errorf("usage not counted: %+v", m.Usage)
	}
	if m.Plan == nil || m.Plan.Summary == "" {
		t.Errorf("no plan recorded")
	}

	// The receipt: pass, signed, for exactly the mission head.
	r, err := f.GetReceipt(ctx, m.ReceiptID)
	if err != nil {
		t.Fatal(err)
	}
	if r.Verdict != VerdictPass || r.HeadSHA != m.HeadSHA || r.Branch != m.Branch || len(r.Checks) != 2 {
		t.Fatalf("receipt %+v", r)
	}
	if v := f.VerifyReceipt(ctx, r, ""); !v.Valid {
		t.Fatalf("receipt does not verify: %s", v.Reason)
	}

	// main moved by a merge commit whose second parent is the receipt's head.
	mainAfter := gitOut(t, repo, "rev-parse", "main")
	if mainAfter == mainBefore || mainAfter != m.MergeSHA {
		t.Fatalf("main %s → %s, merge sha %s", mainBefore, mainAfter, m.MergeSHA)
	}
	if parents := gitOut(t, repo, "rev-list", "--parents", "-n1", "main"); !strings.Contains(parents, m.HeadSHA) {
		t.Fatalf("merge commit parents %q do not include head %s", parents, m.HeadSHA)
	}
	doc, err := os.ReadFile(filepath.Join(repo, "factory", "GF-1.md"))
	if err != nil {
		t.Fatalf("the change is not on main's checkout: %v", err)
	}
	if !strings.Contains(string(doc), "The page shows the build status") {
		t.Fatalf("unexpected content: %s", doc)
	}
	if log := gitOut(t, repo, "log", "-1", "--format=%B", m.HeadSHA); !strings.Contains(log, "Factory-Work-Order: GF-1") {
		t.Fatalf("the build commit has no trailer: %s", log)
	}
	if _, err := os.Stat(m.Workspace); !os.IsNotExist(err) {
		t.Errorf("workspace %s not cleaned up (%v)", m.Workspace, err)
	}

	wo, _ = f.GetWorkOrder(ctx, wo.ID)
	if wo.Status != WODone || len(wo.MissionIDs) != 1 {
		t.Fatalf("work order %s %v", wo.Status, wo.MissionIDs)
	}

	// Events: the mission's status changes were published.
	seen := map[MissionStatus]bool{}
	types := map[string]bool{}
	drain := time.After(2 * time.Second)
loop:
	for {
		select {
		case e := <-events:
			types[e.Type] = true
			if mm, ok := e.Data.(*Mission); ok {
				seen[mm.Status] = true
			}
		case <-drain:
			break loop
		default:
			if seen[MissionMerged] {
				break loop
			}
			time.Sleep(10 * time.Millisecond)
		}
	}
	for _, st := range []MissionStatus{MissionDraft, MissionPlanning, MissionInProgress, MissionMergeQueued, MissionMerged} {
		if !seen[st] {
			t.Errorf("no event for mission status %s (saw %v)", st, seen)
		}
	}
	for _, typ := range []string{EventMissionCreated, EventReceiptIssued, EventMergeDecided, EventWorkOrderUpdated} {
		if !types[typ] {
			t.Errorf("no %s event", typ)
		}
	}

	// Tracing: one mission span; stage spans in the same trace.
	if m.TraceID == "" {
		t.Fatal("mission has no trace id")
	}
	tr, ok := spans.Trace(m.TraceID)
	if !ok {
		t.Fatal("trace not recorded")
	}
	byID := map[string]trace.SpanData{}
	var root trace.SpanData
	stages := map[string]bool{}
	for _, s := range tr {
		byID[s.SpanID] = s
		if s.Kind == trace.KindMission {
			root = s
		}
	}
	if root.SpanID == "" || root.Status != trace.StatusOK {
		t.Fatalf("mission span %+v", root)
	}
	for _, s := range tr {
		if s.Kind != trace.KindStage {
			continue
		}
		stages[s.Name] = true
		// Walk up to the mission span.
		cur, hops := s, 0
		for cur.ParentID != "" && hops < 20 {
			cur, hops = byID[cur.ParentID], hops+1
		}
		if cur.SpanID != root.SpanID {
			t.Errorf("stage span %s is not under the mission span", s.Name)
		}
	}
	for _, name := range StageNames {
		if !stages[name] {
			t.Errorf("no stage span %q", name)
		}
	}
	if st := m.Stage(StageQA); st.TraceID != m.TraceID || st.SpanID == "" {
		t.Errorf("qa stage trace ids %q/%q", st.TraceID, st.SpanID)
	}
}

// TestE2ET3WaitsForApproval: a t3 mission stops at awaiting_review with a
// pending merge_t3 approval; main does not move until one person approves.
func TestE2ET3WaitsForApproval(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	p, repo := newLocalProject(t, f, "SEC", passingChecks)
	wo := newWorkOrder(t, f, p.ID, TierT3)
	mainBefore := gitOut(t, repo, "rev-parse", "main")

	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionAwaitingReview, MissionBlocked, MissionMerged)
	if m.Status != MissionAwaitingReview {
		t.Fatalf("mission %s (%s)%s", m.Status, m.BlockedReason, stageSummary(m))
	}
	if m.MergeDecision.Decision != DecisionNeedsApproval {
		t.Fatalf("decision %+v", m.MergeDecision)
	}
	if st := m.Stage(StageMerge); st.Status != StageWaiting {
		t.Fatalf("merge stage %s", st.Status)
	}
	if got := gitOut(t, repo, "rev-parse", "main"); got != mainBefore {
		t.Fatal("main moved before the approval")
	}
	wo, _ = f.GetWorkOrder(ctx, wo.ID)
	if wo.Status != WOInReview {
		t.Fatalf("work order %s", wo.Status)
	}

	pending, _ := f.ListApprovals(ctx, "pending")
	if len(pending) != 1 {
		t.Fatalf("%d pending approvals", len(pending))
	}
	a := pending[0]
	if a.Kind != ApprovalKindMergeT3 || a.ReceiptID != m.ReceiptID || a.HeadSHA != m.HeadSHA {
		t.Fatalf("approval %+v", a)
	}

	// Only a person approves.
	if _, err := f.ApproveApproval(ctx, a.ID, ApprovalDecision{DecidedBy: "agent:critic"}); !errors.Is(err, ErrForbidden) {
		t.Fatalf("an agent approved: %v", err)
	}
	if _, err := f.ApproveApproval(ctx, a.ID, ApprovalDecision{}); !errors.Is(err, ErrValidation) {
		t.Fatalf("an anonymous approval: %v", err)
	}

	got, err := f.ApproveApproval(ctx, a.ID, ApprovalDecision{DecidedBy: "alice", Comment: "receipt and diff look right"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != ApprovalApproved || got.DecidedAt == nil {
		t.Fatalf("approval %+v", got)
	}
	m = waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("mission %s (%s)", m.Status, m.BlockedReason)
	}
	if !strings.Contains(m.MergeDecision.Reason, "approved by alice") {
		t.Fatalf("decision reason %q", m.MergeDecision.Reason)
	}
	if got := gitOut(t, repo, "rev-parse", "main"); got == mainBefore {
		t.Fatal("main did not move after the approval")
	}
	// A decided approval cannot be decided again.
	if _, err := f.RejectApproval(ctx, a.ID, ApprovalDecision{DecidedBy: "bob"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("second decision: %v", err)
	}
	wo, _ = f.GetWorkOrder(ctx, wo.ID)
	if wo.Status != WODone {
		t.Fatalf("work order %s", wo.Status)
	}
}

// TestE2ET3RejectThenRetry: a rejected t3 review never merges; a retry goes
// back to the builder with the comment and asks for a new review.
func TestE2ET3RejectThenRetry(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	p, repo := newLocalProject(t, f, "REJ", passingChecks)
	wo := newWorkOrder(t, f, p.ID, TierT3)
	mainBefore := gitOut(t, repo, "rev-parse", "main")
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionAwaitingReview, MissionBlocked)
	pending, _ := f.ListApprovals(ctx, "pending")
	if _, err := f.RejectApproval(ctx, pending[0].ID, ApprovalDecision{DecidedBy: "alice", Comment: "split the migration out"}); err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionChangesRequested)
	if err := f.Wait(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	if m.MergeDecision.Decision != DecisionBlocked || !strings.Contains(m.MergeDecision.Reason, "split the migration out") {
		t.Fatalf("decision %+v", m.MergeDecision)
	}
	if got := gitOut(t, repo, "rev-parse", "main"); got != mainBefore {
		t.Fatal("a rejected mission merged")
	}
	wo, _ = f.GetWorkOrder(ctx, wo.ID)
	if wo.Status != WOInMission {
		t.Fatalf("work order %s", wo.Status)
	}

	// Retry: back to the builder (no re-plan), then a fresh review.
	if _, err := f.RetryMission(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionAwaitingReview, MissionBlocked)
	if m.Status != MissionAwaitingReview || m.Attempt != 2 {
		t.Fatalf("mission %s attempt %d (%s)%s", m.Status, m.Attempt, m.BlockedReason, stageSummary(m))
	}
	if st := m.Stage(StagePlan); st.Attempts != 1 {
		t.Fatalf("the plan ran again on a changes-requested retry: %d", st.Attempts)
	}
	pending, _ = f.ListApprovals(ctx, "pending")
	if len(pending) != 1 || pending[0].ReceiptID != m.ReceiptID {
		t.Fatalf("pending approvals %+v", pending)
	}

	// Cancel while waiting: the pending approval is closed, never approved.
	if _, err := f.CancelMission(ctx, m.ID, "superseded"); err != nil {
		t.Fatal(err)
	}
	if err := f.Wait(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	a, _ := f.GetApproval(ctx, pending[0].ID)
	if a.Status != ApprovalCancelled || a.DecidedBy != "" {
		t.Fatalf("approval after cancel %+v", a)
	}
	wo, _ = f.GetWorkOrder(ctx, wo.ID)
	if wo.Status != WOReady {
		t.Fatalf("work order after cancel %s", wo.Status)
	}
	m, _ = f.GetMission(ctx, m.ID)
	if m.Status != MissionCancelled {
		t.Fatalf("mission %s", m.Status)
	}
}

// TestE2EFailingCheckBlocks: a check that fails at every head makes every
// receipt fail; after RetryLimit counted failures the mission is blocked
// with qa_retries_exhausted and nothing merges. Fixing the check and
// retrying merges.
func TestE2EFailingCheckBlocks(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	checks := append([]Check{}, passingChecks...)
	checks = append(checks, Check{Name: "lint", Command: "echo 'lint: 1 problem'; exit 3"})
	p, repo := newLocalProject(t, f, "FAIL", checks)
	wo := newWorkOrder(t, f, p.ID, TierT0)
	mainBefore := gitOut(t, repo, "rev-parse", "main")

	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionBlocked, MissionMerged)
	if m.Status != MissionBlocked || !strings.HasPrefix(m.BlockedReason, "qa_retries_exhausted") {
		t.Fatalf("mission %s (%s)", m.Status, m.BlockedReason)
	}
	if m.QAFailures != 3 {
		t.Fatalf("qa failures %d", m.QAFailures)
	}
	if st := m.Stage(StageQA); st.Status != StageFailed || st.Attempts != 3 {
		t.Fatalf("qa stage %s attempts %d", st.Status, st.Attempts)
	}
	if st := m.Stage(StageImplement); st.Role != RoleFixer {
		t.Fatalf("the later attempts were not a fixer's: %s", st.Role)
	}
	if st := m.Stage(StageMerge); st.Status != StagePending {
		t.Fatalf("merge stage %s", st.Status)
	}
	r, _ := f.GetReceipt(ctx, m.ReceiptID)
	if r.Verdict != VerdictFail {
		t.Fatalf("receipt verdict %s", r.Verdict)
	}
	var lint CheckResult
	for _, c := range r.Checks {
		if c.Name == "lint" {
			lint = c
		}
	}
	if lint.Status != CheckFail || !strings.Contains(lint.OutputTail, "lint: 1 problem") {
		t.Fatalf("lint check %+v", lint)
	}
	if got := gitOut(t, repo, "rev-parse", "main"); got != mainBefore {
		t.Fatal("a failing receipt merged")
	}
	wo, _ = f.GetWorkOrder(ctx, wo.ID)
	if wo.Status != WOBlocked || wo.BlockedFromStatus != WOInMission {
		t.Fatalf("work order %s from %s", wo.Status, wo.BlockedFromStatus)
	}
	if err := f.Wait(ctx, m.ID); err != nil {
		t.Fatal(err)
	}

	// A person fixes the project's check and retries: the mission re-plans
	// on the same branch and merges.
	fixed := passingChecks
	if _, err := f.UpdateProject(ctx, p.ID, ProjectPatch{Settings: &SettingsPatch{Checks: &fixed}}); err != nil {
		t.Fatal(err)
	}
	m, err = f.RetryMission(ctx, m.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.Attempt != 2 || m.QAFailures != 0 {
		t.Fatalf("retry: attempt %d failures %d", m.Attempt, m.QAFailures)
	}
	m = waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("after retry: %s (%s)%s", m.Status, m.BlockedReason, stageSummary(m))
	}
	wo, _ = f.GetWorkOrder(ctx, wo.ID)
	if wo.Status != WODone {
		t.Fatalf("work order %s", wo.Status)
	}
}

// TestE2ECriticBlocksFirstAttempt: a blocking critic finding goes back to a
// fixer; the second attempt passes and merges.
func TestE2ECriticBlocksFirstAttempt(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	p, _ := newLocalProject(t, f, "CRT", passingChecks)
	wo := newWorkOrder(t, f, p.ID, TierT2, "sim:critic-blocking")
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("mission %s (%s)%s", m.Status, m.BlockedReason, stageSummary(m))
	}
	if m.QAFailures != 1 {
		t.Fatalf("qa failures %d", m.QAFailures)
	}
	if st := m.Stage(StageCritic); st.Attempts != 2 || st.Status != StagePassed {
		t.Fatalf("critic attempts %d status %s", st.Attempts, st.Status)
	}
	if st := m.Stage(StageQA); st.Attempts != 1 {
		t.Fatalf("qa ran %d times; it should be skipped after the critic failed", st.Attempts)
	}
	if st := m.Stage(StageImplement); st.Role != RoleFixer || st.Attempts != 2 {
		t.Fatalf("implement %s ×%d", st.Role, st.Attempts)
	}
}

// TestE2ENoChangeIsAFailedAttempt: a builder that changes nothing produces no
// new commit, which is a failed attempt; three of them block the mission.
func TestE2ENoChangeIsAFailedAttempt(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	p, _ := newLocalProject(t, f, "NOC", passingChecks)
	wo := newWorkOrder(t, f, p.ID, TierT2, "sim:no-change")
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionBlocked, MissionMerged)
	if m.Status != MissionBlocked || !strings.Contains(m.BlockedReason, "no_new_commit") {
		t.Fatalf("mission %s (%s)", m.Status, m.BlockedReason)
	}
	if m.ReceiptID != "" {
		t.Fatal("a receipt was issued for a head with no change")
	}
}

// TestE2ENotAssignedToFactory: work assigned to a person cannot be started.
func TestE2ENotAssignedToFactory(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	p, _ := newLocalProject(t, f, "PER", passingChecks)
	wo, err := f.CreateWorkOrder(ctx, p.ID, WorkOrderInput{Title: "Manual", Assignee: &Assignee{Type: AssigneePerson, ID: "sam"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.StartWorkOrder(ctx, wo.ID); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "not_assigned_to_factory") {
		t.Fatalf("start: %v", err)
	}
	// A new work order is not ready to plan.
	wo2, _ := f.CreateWorkOrder(ctx, p.ID, WorkOrderInput{Title: "Idea", Status: WONew})
	if _, err := f.StartWorkOrder(ctx, wo2.ID); !errors.Is(err, ErrInvalidTransition) {
		t.Fatalf("start of a new work order: %v", err)
	}
}

// TestE2ERestartBlocksInterruptedMission: a mission left mid-loop by a
// stopped process is blocked with worker_restarted when a factory starts on
// the same store; a mission awaiting review keeps waiting and its approval
// merges it through the merge-only workflow.
func TestE2ERestartAwaitingReviewMerges(t *testing.T) {
	store := NewMemoryStore()
	tmp := t.TempDir()
	cfg := func(c *Config) {
		c.Store = store
		c.KeyPath = filepath.Join(tmp, "receipt.ed25519")
		c.WorkspaceRoot = filepath.Join(tmp, "ws")
	}
	f1 := newTestFactory(t, cfg)
	ctx := context.Background()
	p, repo := newLocalProject(t, f1, "RST", passingChecks)
	wo := newWorkOrder(t, f1, p.ID, TierT3)
	m, err := f1.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f1, m.ID, MissionAwaitingReview)
	// A second, interrupted mission record (as if the process died mid-build).
	stuck := *m
	stuck.ID, stuck.Key, stuck.Status = newID(), "RST-M99", MissionInProgress
	if err := store.PutMission(ctx, &stuck); err != nil {
		t.Fatal(err)
	}
	if err := f1.Close(); err != nil {
		t.Fatal(err)
	}
	if got, _ := f1.GetMission(ctx, m.ID); got.Status != MissionAwaitingReview {
		t.Fatalf("closing changed an awaiting mission to %s", got.Status)
	}

	f2 := newTestFactory(t, cfg)
	if got, _ := f2.GetMission(ctx, stuck.ID); got.Status != MissionBlocked || !strings.HasPrefix(got.BlockedReason, "worker_restarted") {
		t.Fatalf("interrupted mission: %s (%s)", got.Status, got.BlockedReason)
	}
	pending, _ := f2.ListApprovals(ctx, "pending")
	if len(pending) != 1 {
		t.Fatalf("%d pending", len(pending))
	}
	if _, err := f2.ApproveApproval(ctx, pending[0].ID, ApprovalDecision{DecidedBy: "alice"}); err != nil {
		t.Fatal(err)
	}
	got := waitStatus(t, f2, m.ID, MissionMerged, MissionBlocked)
	if got.Status != MissionMerged {
		t.Fatalf("after restart and approval: %s (%s)", got.Status, got.BlockedReason)
	}
	if _, err := os.Stat(filepath.Join(repo, "factory", wo.Key+".md")); err != nil {
		t.Fatal("the change is not on main")
	}
}

// TestE2EStageErrorBlocks: a stage that cannot produce a result is an error
// ("not tested"), never a pass: it is re-run StageAttempts times, then the
// mission is blocked with stage_error.
func TestE2EStageErrorBlocks(t *testing.T) {
	f := newTestFactory(t, func(c *Config) { c.StageAttempts = 2 })
	ctx := context.Background()
	p, repo := newLocalProject(t, f, "ERR", passingChecks)
	wo := newWorkOrder(t, f, p.ID, TierT0, "sim:bad-output")
	mainBefore := gitOut(t, repo, "rev-parse", "main")
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionBlocked, MissionMerged)
	if err := f.Wait(ctx, m.ID); err != nil {
		t.Fatal(err)
	}
	m, _ = f.GetMission(ctx, m.ID)
	if m.Status != MissionBlocked || !strings.HasPrefix(m.BlockedReason, "stage_error: critic") {
		t.Fatalf("%s (%s)%s", m.Status, m.BlockedReason, stageSummary(m))
	}
	if st := m.Stage(StageCritic); st.Status != StageError || st.Attempts != 2 {
		t.Fatalf("critic %s ×%d", st.Status, st.Attempts)
	}
	if m.QAFailures != 0 || m.ReceiptID != "" {
		t.Fatalf("an error was counted or tested: failures %d receipt %q", m.QAFailures, m.ReceiptID)
	}
	if gitOut(t, repo, "rev-parse", "main") != mainBefore {
		t.Fatal("merged after a stage error")
	}
}

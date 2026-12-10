package factory

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nuulab/goflow/pkg/factory/integrations/github"
	"github.com/nuulab/goflow/pkg/factory/sentinel"
)

// TestE2E_AgenticLoopAndHarness verifies single-thread Agentic Loop ("Ralph loop")
// execution inside a deterministic Agent Harness with back-pressure checks and denied paths.
func TestE2E_AgenticLoopAndHarness(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	repo := newTestRepo(t)

	p, err := f.CreateProject(ctx, ProjectInput{
		Key:  "LP",
		Name: "Loop Project",
		Repo: Repo{Provider: ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &ProjectSettings{
			Checks:        passingChecks,
			Simulated:     true,
			ExecutionMode: ModeLoop,
			Loop: &LoopConfig{
				MaxIterations:    5,
				StallWindow:      2,
				SkipReviewStages: true,
			},
			Harness: &HarnessConfig{
				RequireChecks: true,
				DeniedPaths:   []string{"secrets/**"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	wo := newWorkOrder(t, f, p.ID, TierT1)
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	if m.ExecutionMode != ModeLoop {
		t.Fatalf("expected execution_mode=loop, got %q", m.ExecutionMode)
	}
	m = waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("loop mission %s ended %s (%s)", m.Key, m.Status, m.BlockedReason)
	}
	if m.HarnessReport == nil || !m.HarnessReport.Passed || m.HarnessReport.Iterations != 1 {
		t.Fatalf("unexpected harness report: %+v", m.HarnessReport)
	}
	if m.DiffStats == nil || m.DiffStats.FilesChanged == 0 {
		t.Fatalf("expected diff stats recorded, got %+v", m.DiffStats)
	}
	if _, err := os.Stat(filepath.Join(repo, "factory", wo.Key+".md")); err != nil {
		t.Fatalf("expected committed file on main: %v", err)
	}
}

// TestE2E_AgentSwarm verifies decentralized peer-to-peer Agent Swarm execution:
// shared SwarmBoard, dynamic peer spawning, proposal voting, consensus, and QA receipt merge.
func TestE2E_AgentSwarm(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	repo := newTestRepo(t)

	p, err := f.CreateProject(ctx, ProjectInput{
		Key:  "SW",
		Name: "Swarm Project",
		Repo: Repo{Provider: ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &ProjectSettings{
			Checks:        passingChecks,
			Simulated:     true,
			ExecutionMode: ModeSwarm,
			Swarm: &SwarmConfig{
				InitialRoles:       []string{"explorer", "architect", "implementer"},
				MaxPeers:           6,
				MaxRounds:          3,
				ConsensusThreshold: 0.5,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	wo, err := f.CreateWorkOrder(ctx, p.ID, WorkOrderInput{
		Title:              "Investigate and fix flaky status page",
		Description:        "Exploratory swarm mission.",
		AcceptanceCriteria: []string{"The page shows the build status"},
		RiskTier:           TierT1,
		Labels:             []string{"sim:swarm-spawn"},
	})
	if err != nil {
		t.Fatal(err)
	}

	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("swarm mission %s ended %s (%s)", m.Key, m.Status, m.BlockedReason)
	}
	if m.SwarmSummary == nil || !m.SwarmSummary.Converged {
		t.Fatalf("expected converged swarm summary, got %+v", m.SwarmSummary)
	}
	if len(m.SwarmSummary.Peers) < 4 {
		t.Fatalf("expected dynamically spawned peer (>=4 peers), got %d: %+v", len(m.SwarmSummary.Peers), m.SwarmSummary.Peers)
	}
	if len(m.SwarmSummary.Proposals) == 0 || m.SwarmSummary.WinningProposal == "" {
		t.Fatalf("expected swarm proposal & winning consensus, got %+v", m.SwarmSummary)
	}
}

// TestE2E_ForemanPipeline verifies hierarchical Foreman orchestration:
// Tech Lead decomposes spec into specialist subtasks with handoffs and re-dispatches
// a fixer when Security flags a blocking issue.
func TestE2E_ForemanPipeline(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	repo := newTestRepo(t)

	p, err := f.CreateProject(ctx, ProjectInput{
		Key:  "FM",
		Name: "Foreman Project",
		Repo: Repo{Provider: ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &ProjectSettings{
			Checks:        passingChecks,
			Simulated:     true,
			ExecutionMode: ModeForeman,
			Foreman: &ForemanConfig{
				MaxSubtasks:      6,
				MaxReassignments: 2,
				ParallelReadOnly: true,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	wo, err := f.CreateWorkOrder(ctx, p.ID, WorkOrderInput{
		Title:              "Build authenticated webhook endpoint",
		Description:        "Requires triage, dev, qa_engineer, and security.",
		AcceptanceCriteria: []string{"Endpoint verifies signature"},
		RiskTier:           TierT2,
		Labels:             []string{"sim:security-blocking"},
	})
	if err != nil {
		t.Fatal(err)
	}

	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	m = waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("foreman mission %s ended %s (%s)", m.Key, m.Status, m.BlockedReason)
	}
	if m.ForemanSummary == nil || !m.ForemanSummary.Passed {
		t.Fatalf("expected passed foreman summary, got %+v", m.ForemanSummary)
	}
	if len(m.ForemanSummary.Handoffs) < 5 || m.ForemanSummary.Reassignments != 1 {
		t.Fatalf("expected 4 specialist handoffs + 1 fixer reassignment, got handoffs=%d reassignments=%d",
			len(m.ForemanSummary.Handoffs), m.ForemanSummary.Reassignments)
	}
}

// TestE2E_SelfHealingCITriggers verifies event-driven self-healing CI loops:
// CI failure ingestion, deduplication within cooldown, GitHub webhook conversion, and SentinelHealer.
func TestE2E_SelfHealingCITriggers(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	p, _ := newLocalProject(t, f, "SH", passingChecks)

	rule, err := f.CreateTriggerRule(ctx, p.ID, TriggerRuleInput{
		Name:            "auto-heal-ci",
		Kind:            TriggerCIFailure,
		ExecutionMode:   ModeLoop,
		RiskTier:        TierT1,
		CooldownSeconds: 300,
	})
	if err != nil {
		t.Fatal(err)
	}

	ev := SystemEvent{
		Kind:        TriggerCIFailure,
		Source:      "github_actions",
		Fingerprint: "ci-unit-fail-main",
		Title:       "go test failed on main",
		Branch:      "main",
		Logs:        "FAIL TestAuth (0.01s)",
	}
	res, err := f.IngestEvent(ctx, p.ID, ev)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Matched || res.Mission == nil || res.WorkOrder == nil || res.RuleID != rule.ID {
		t.Fatalf("expected self-healing mission started, got %+v", res)
	}
	if res.Mission.ExecutionMode != ModeLoop || res.Mission.TriggerID != rule.ID {
		t.Fatalf("unexpected mission fields: mode=%s trigger=%s", res.Mission.ExecutionMode, res.Mission.TriggerID)
	}
	m := waitStatus(t, f, res.Mission.ID, MissionMerged, MissionBlocked)
	if m.Status != MissionMerged {
		t.Fatalf("self-healing mission %s ended %s (%s)", m.Key, m.Status, m.BlockedReason)
	}

	// Duplicate within cooldown must be deduplicated.
	dup, err := f.IngestEvent(ctx, p.ID, ev)
	if err != nil {
		t.Fatal(err)
	}
	if !dup.Deduplicated || dup.Mission != nil {
		t.Fatalf("expected duplicate event deduplicated, got %+v", dup)
	}

	// Verify GitHub webhook parser.
	ghEv, ok := ParseGitHubDeliveryToSystemEvent(&github.Delivery{
		Event:      "workflow_run",
		Repository: "nuulab/goflow",
		Body:       []byte(`{"action":"completed","workflow_run":{"id":99,"name":"CI","conclusion":"failure","head_branch":"main","head_sha":"abc123"}}`),
	})
	if !ok || ghEv.Kind != TriggerCIFailure || ghEv.Branch != "main" {
		t.Fatalf("unexpected parsed GitHub event: ok=%v %+v", ok, ghEv)
	}

	// Verify SentinelHealer adapter triggers a mission on Firing pages.
	_, err = f.CreateTriggerRule(ctx, p.ID, TriggerRuleInput{
		Name:          "sentinel-healer",
		Kind:          TriggerSentinelAlert,
		ExecutionMode: ModeLoop,
		RiskTier:      TierT1,
	})
	if err != nil {
		t.Fatal(err)
	}
	healer := &SentinelHealer{Factory: f, ProjectID: p.ID}
	if err := healer.Notify(ctx, sentinel.Page{
		Kind:  sentinel.Firing,
		Alert: sentinel.Alert{Key: "no_progress", Rule: sentinel.RuleNoProgress, Severity: sentinel.Critical, Summary: "factory stalled"},
	}); err != nil {
		t.Fatal(err)
	}
	wos, _ := f.ListWorkOrders(ctx, p.ID, WorkOrderFilter{})
	if len(wos) < 2 {
		t.Fatalf("expected sentinel healer to create a work order, got %d", len(wos))
	}
}

// TestE2E_DeliveryModes_PR_Fleet_Dark verifies PR Factory, Fleet Factory, and Dark Factory policies.
func TestE2E_DeliveryModes_PR_Fleet_Dark(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()

	// 1. PR Factory: even t0/t1 must await human approval before merging.
	prRepo := newTestRepo(t)
	prProj, err := f.CreateProject(ctx, ProjectInput{
		Key:  "PR",
		Name: "PR Factory",
		Repo: Repo{Provider: ProviderLocal, Path: prRepo, DefaultBranch: "main"},
		Settings: &ProjectSettings{
			Checks:       passingChecks,
			Simulated:    true,
			DeliveryMode: DeliveryPR,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	prWO := newWorkOrder(t, f, prProj.ID, TierT0)
	prM, err := f.StartWorkOrder(ctx, prWO.ID)
	if err != nil {
		t.Fatal(err)
	}
	prM = waitStatus(t, f, prM.ID, MissionAwaitingReview, MissionMerged, MissionBlocked)
	if prM.Status != MissionAwaitingReview {
		t.Fatalf("PR Factory must require review even for t0, got %s (%s)", prM.Status, prM.BlockedReason)
	}
	as, _ := f.ListApprovals(ctx, string(ApprovalPending))
	var prApproval *Approval
	for _, a := range as {
		if a.MissionID == prM.ID {
			prApproval = a
			break
		}
	}
	if prApproval == nil {
		t.Fatalf("expected 1 pending PR Factory approval for %s, got %d", prM.ID, len(as))
	}
	if _, err := f.ApproveApproval(ctx, prApproval.ID, ApprovalDecision{DecidedBy: "reviewer@acme", Comment: "LGTM"}); err != nil {
		t.Fatal(err)
	}
	prM = waitStatus(t, f, prM.ID, MissionMerged, MissionBlocked)
	if prM.Status != MissionMerged {
		t.Fatalf("PR Factory mission failed to merge after approval: %s", prM.Status)
	}

	// 2. Fleet Factory: narrow label ("dependency-upgrade") auto-merges; unlabeled feature defers to human.
	flRepo := newTestRepo(t)
	flProj, err := f.CreateProject(ctx, ProjectInput{
		Key:  "FL",
		Name: "Fleet Factory",
		Repo: Repo{Provider: ProviderLocal, Path: flRepo, DefaultBranch: "main"},
		Settings: &ProjectSettings{
			Checks:       passingChecks,
			Simulated:    true,
			DeliveryMode: DeliveryFleet,
			Fleet: &FleetPolicy{
				AllowedLabels:   []string{"dependency-upgrade", "refactor"},
				MaxFilesChanged: 5,
				MaxLinesChanged: 200,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	flAutoWO, _ := f.CreateWorkOrder(ctx, flProj.ID, WorkOrderInput{
		Title:              "Bump deps",
		AcceptanceCriteria: []string{"Updated dependency notes"},
		RiskTier:           TierT2,
		Labels:             []string{"dependency-upgrade"},
	})
	flAutoM, _ := f.StartWorkOrder(ctx, flAutoWO.ID)
	flAutoM = waitStatus(t, f, flAutoM.ID, MissionMerged, MissionAwaitingReview, MissionBlocked)
	if flAutoM.Status != MissionMerged {
		t.Fatalf("Fleet Factory in-scope task should auto-merge, got %s (%s)", flAutoM.Status, flAutoM.BlockedReason)
	}

	flDeferWO, _ := f.CreateWorkOrder(ctx, flProj.ID, WorkOrderInput{
		Title:              "New billing feature",
		AcceptanceCriteria: []string{"Add billing spec"},
		RiskTier:           TierT1,
		Labels:             []string{"feature"},
	})
	flDeferM, _ := f.StartWorkOrder(ctx, flDeferWO.ID)
	flDeferM = waitStatus(t, f, flDeferM.ID, MissionAwaitingReview, MissionMerged, MissionBlocked)
	if flDeferM.Status != MissionAwaitingReview {
		t.Fatalf("Fleet Factory out-of-scope task must defer to human, got %s", flDeferM.Status)
	}

	// 3. Dark Factory: t3 ships autonomously with AcknowledgeRisk + AllowT3AutoMerge, tracking comprehension debt.
	dkRepo := newTestRepo(t)
	dkProj, err := f.CreateProject(ctx, ProjectInput{
		Key:  "DK",
		Name: "Dark Factory",
		Repo: Repo{Provider: ProviderLocal, Path: dkRepo, DefaultBranch: "main"},
		Settings: &ProjectSettings{
			Checks:       passingChecks,
			Simulated:    true,
			DeliveryMode: DeliveryDark,
			Dark: &DarkPolicy{
				AcknowledgeRisk:      true,
				AllowT3AutoMerge:     true,
				MaxDebtLines:         1, // trigger warning on first unreviewed merge
				PauseOnDebtThreshold: true,
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	dkWO1 := newWorkOrder(t, f, dkProj.ID, TierT3)
	dkM1, _ := f.StartWorkOrder(ctx, dkWO1.ID)
	dkM1 = waitStatus(t, f, dkM1.ID, MissionMerged, MissionAwaitingReview, MissionBlocked)
	if dkM1.Status != MissionMerged {
		t.Fatalf("Dark Factory t3 mission should auto-ship when opted in, got %s (%s)", dkM1.Status, dkM1.BlockedReason)
	}
	debt, err := f.GetComprehensionDebt(ctx, dkProj.ID)
	if err != nil || debt.UnreviewedMerges != 1 || debt.UnreviewedT3 != 1 || !debt.WarningActive {
		t.Fatalf("unexpected comprehension debt after dark merge: %+v (err=%v)", debt, err)
	}

	// Second dark merge pauses because debt exceeded MaxDebtLines and PauseOnDebtThreshold=true.
	dkWO2 := newWorkOrder(t, f, dkProj.ID, TierT1)
	dkM2, _ := f.StartWorkOrder(ctx, dkWO2.ID)
	dkM2 = waitStatus(t, f, dkM2.ID, MissionAwaitingReview, MissionMerged, MissionBlocked)
	if dkM2.Status != MissionAwaitingReview {
		t.Fatalf("Dark Factory should pause once debt threshold exceeded, got %s", dkM2.Status)
	}

	// Resetting debt after human audit clears warning.
	cleared, err := f.AcknowledgeComprehensionDebt(ctx, dkProj.ID)
	if err != nil || cleared.UnreviewedMerges != 0 || cleared.WarningActive {
		t.Fatalf("expected debt reset, got %+v", cleared)
	}
}

// TestE2E_ReleaseFactory verifies batching multiple work orders onto a staging branch,
// running batch checks with a signed release receipt, and promoting to main on one approval.
func TestE2E_ReleaseFactory(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	repo := newTestRepo(t)

	p, err := f.CreateProject(ctx, ProjectInput{
		Key:  "RL",
		Name: "Release Project",
		Repo: Repo{Provider: ProviderLocal, Path: repo, DefaultBranch: "main"},
		Settings: &ProjectSettings{
			Checks:       passingChecks,
			Simulated:    true,
			DeliveryMode: DeliveryRelease,
		},
	})
	if err != nil {
		t.Fatal(err)
	}

	wo1 := newWorkOrder(t, f, p.ID, TierT2)
	wo2 := newWorkOrder(t, f, p.ID, TierT3) // even t3 assembles onto staging for batch review

	rel, err := f.CreateRelease(ctx, p.ID, ReleaseInput{
		Name:         "v1.0 Batch Release",
		StagingURL:   "https://staging.example.test",
		WorkOrderIDs: []string{wo1.ID, wo2.ID},
		CreatedBy:    "pm@acme",
	})
	if err != nil {
		t.Fatal(err)
	}

	mainBefore := gitOut(t, repo, "rev-parse", "main")
	rel, err = f.StartRelease(ctx, rel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(rel.MissionIDs) != 2 {
		t.Fatalf("expected 2 release missions, got %d", len(rel.MissionIDs))
	}

	for _, mid := range rel.MissionIDs {
		m := waitStatus(t, f, mid, MissionMerged, MissionBlocked, MissionAwaitingReview)
		if m.Status != MissionMerged {
			t.Fatalf("release mission %s ended %s (%s)", m.Key, m.Status, m.BlockedReason)
		}
	}

	// main must NOT have moved yet — everything landed on release/RL-R1!
	if curMain := gitOut(t, repo, "rev-parse", "main"); curMain != mainBefore {
		t.Fatalf("main moved before release approval: %s != %s", curMain, mainBefore)
	}

	// Assemble release: runs batch checks on staging branch & signs release receipt.
	rel, err = f.AssembleRelease(ctx, rel.ID)
	if err != nil {
		t.Fatal(err)
	}
	if rel.Status != ReleaseAwaitingApproval || rel.ReceiptID == "" {
		t.Fatalf("unexpected assembled release: %+v", rel)
	}

	// One human approval promotes the whole batch to main.
	rel, err = f.ApproveRelease(ctx, rel.ID, "release-mgr@acme", "Staging verified")
	if err != nil {
		t.Fatal(err)
	}
	if rel.Status != ReleasePromoted || rel.MergeSHA == "" {
		t.Fatalf("expected promoted release, got %+v", rel)
	}
	for _, key := range []string{wo1.Key, wo2.Key} {
		if _, err := os.Stat(filepath.Join(repo, "factory", key+".md")); err != nil {
			t.Fatalf("expected %s file promoted to main: %v", key, err)
		}
	}
}

// TestE2E_SelfImprovingFactoryAndHTTP verifies telemetry analysis, meta-agent
// optimization proposal, apply/rollback of project settings, and all new REST endpoints.
func TestE2E_SelfImprovingFactoryAndHTTP(t *testing.T) {
	f := newTestFactory(t)
	ctx := context.Background()
	p, _ := newLocalProject(t, f, "SI", passingChecks)

	// Run one mission so telemetry has real data.
	wo := newWorkOrder(t, f, p.ID, TierT1)
	m, err := f.StartWorkOrder(ctx, wo.ID)
	if err != nil {
		t.Fatal(err)
	}
	waitStatus(t, f, m.ID, MissionMerged, MissionBlocked)

	srv := httptest.NewServer(Handler(f))
	defer srv.Close()

	// 1. GET telemetry via HTTP
	resp, err := http.Get(srv.URL + "/api/factory/v1/projects/" + p.ID + "/telemetry")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("GET telemetry failed: err=%v status=%v", err, resp.StatusCode)
	}
	var rep TelemetryReport
	_ = json.NewDecoder(resp.Body).Decode(&rep)
	resp.Body.Close()
	if rep.TotalMissions != 1 || rep.MergedMissions != 1 {
		t.Fatalf("unexpected telemetry: %+v", rep)
	}

	// 2. POST optimizations via HTTP (runs RoleMeta)
	resp, err = http.Post(srv.URL+"/api/factory/v1/projects/"+p.ID+"/optimizations", "application/json", bytes.NewReader([]byte(`{}`)))
	if err != nil || resp.StatusCode != http.StatusCreated {
		t.Fatalf("POST optimizations failed: err=%v status=%v", err, resp.StatusCode)
	}
	var propBody struct {
		Optimizations []OptimizationProposal `json:"optimizations"`
	}
	_ = json.NewDecoder(resp.Body).Decode(&propBody)
	resp.Body.Close()
	if len(propBody.Optimizations) == 0 {
		t.Fatalf("expected >=1 optimization proposal from meta-agent")
	}
	optID := propBody.Optimizations[0].ID

	// 3. Apply optimization and verify RolePromptOverrides updated on project.
	resp, err = http.Post(srv.URL+"/api/factory/v1/optimizations/"+optID+"/apply", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST apply optimization failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	updatedProj, _ := f.GetProject(ctx, p.ID)
	if !strings.Contains(updatedProj.Settings.RolePromptOverrides[RoleDev], "acceptance criterion") {
		t.Fatalf("expected dev prompt override applied, got %+v", updatedProj.Settings.RolePromptOverrides)
	}

	// 4. Rollback optimization and verify RolePromptOverrides reverted.
	resp, err = http.Post(srv.URL+"/api/factory/v1/optimizations/"+optID+"/rollback", "application/json", nil)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("POST rollback optimization failed: err=%v status=%v", err, resp.StatusCode)
	}
	resp.Body.Close()

	revertedProj, _ := f.GetProject(ctx, p.ID)
	if len(revertedProj.Settings.RolePromptOverrides) != 0 {
		t.Fatalf("expected prompt overrides rolled back, got %+v", revertedProj.Settings.RolePromptOverrides)
	}

	// 5. Trigger + Ingest via HTTP
	trResp, err := http.Post(srv.URL+"/api/factory/v1/projects/"+p.ID+"/triggers", "application/json",
		strings.NewReader(`{"name":"err-watch","kind":"error_log","execution_mode":"loop","auto_start":false}`))
	if err != nil || trResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST triggers failed: err=%v status=%v", err, trResp.StatusCode)
	}
	trResp.Body.Close()

	ingResp, err := http.Post(srv.URL+"/api/factory/v1/projects/"+p.ID+"/events/ingest", "application/json",
		strings.NewReader(`{"kind":"error_log","title":"panic in handler","logs":"nil pointer"}`))
	if err != nil || ingResp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST ingest failed: err=%v status=%v", err, ingResp.StatusCode)
	}
	ingResp.Body.Close()
}

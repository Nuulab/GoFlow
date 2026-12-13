package factory

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/trace"
	"github.com/nuulab/goflow/pkg/workflow"
)

// Workflow names and the run-scoped signal a t3 review sends.
const (
	wfMission    = "factory.mission"
	wfMerge      = "factory.mission.merge"
	signalReview = "t3_review"
)

// Workflow state keys.
const (
	kMissionID     = "mission_id"
	kSkipPlan      = "skip_plan"
	kFeedback      = "feedback"
	kAttemptFailed = "attempt_failed"
	kPassed        = "passed"
	kHalted        = "halted"
	kAwaiting      = "awaiting_review"
)

func boolOf(s *workflow.State, key string) bool {
	v, _ := s.Get(key)
	b, _ := v.(bool)
	return b
}

func stringOf(s *workflow.State, key string) string {
	v, _ := s.Get(key)
	str, _ := v.(string)
	return str
}

func notHalted(s *workflow.State) bool { return !boolOf(s, kHalted) }

// registerWorkflows registers the mission workflow:
//
//	prepare → plan → build loop (implement → validate → critic → qa) up to
//	RetryLimit attempts → escalate (blocked when every attempt failed) →
//	decide (the merge decision) → await the t3 review (run-scoped signal) →
//	merge
//
// and the merge-only workflow used when a t3 approval arrives after the
// original run ended (for example after a restart).
func (f *Factory) registerWorkflows() {
	retry := func() *workflow.RetryPolicy {
		return workflow.NewRetryPolicy().Attempts(f.cfg.StageAttempts).Exponential(250*time.Millisecond, 2*time.Second)
	}
	stage := func(name string, fn stageFunc) *workflow.ActionStep {
		return workflow.Action(name, f.stageAction(name, fn)).Retry(retry()).Timeout(f.cfg.StageTimeout)
	}
	mission := workflow.New(wfMission).Version("1").
		Add(
			workflow.Action("prepare", f.actPrepare).Retry(retry()),
			workflow.If("plan_needed", func(s *workflow.State) bool { return notHalted(s) && !boolOf(s, kSkipPlan) }).
				Then(stage(StagePlan, f.stagePlan)),
			workflow.Action("start_build", f.actStartBuild),
			workflow.Loop("build").
				While(notHalted).
				MaxIterations(f.cfg.RetryLimit).
				BreakWhen(func(s *workflow.State) bool { return boolOf(s, kPassed) || boolOf(s, kHalted) }).
				Do(
					workflow.Action("begin_attempt", f.actBeginAttempt),
					stage(StageImplement, f.stageImplement),
					stage(StageValidate, f.stageValidate),
					stage(StageCritic, f.stageCritic),
					stage(StageQA, f.stageQA),
					workflow.Action("end_attempt", f.actEndAttempt),
				),
			workflow.Action("escalate", f.actEscalate),
			workflow.If("decide_needed", notHalted).Then(workflow.Action("decide", f.actDecide).Retry(retry())),
			workflow.If("review_needed", func(s *workflow.State) bool { return notHalted(s) && boolOf(s, kAwaiting) }).
				Then(workflow.AwaitSignal("await_review", signalReview)),
			workflow.If("merge_needed", notHalted).Then(workflow.Action("merge", f.actMerge)),
		).Build()
	merge := workflow.New(wfMerge).Version("1").
		Add(workflow.Action("merge", f.actMerge)).Build()
	f.engine.Register(mission)
	f.engine.Register(merge)
}

/* ───────────────────────── runs ───────────────────────── */

func (f *Factory) liveRun(missionID string) *missionRun {
	f.runsMu.Lock()
	defer f.runsMu.Unlock()
	return f.runs[missionID]
}

func (f *Factory) liveRunID(missionID string) string {
	f.runsMu.Lock()
	defer f.runsMu.Unlock()
	if r := f.runs[missionID]; r != nil {
		return r.runID
	}
	return ""
}

// launch starts a workflow run for a mission under a mission span.
func (f *Factory) launch(missionID, wfName string, input map[string]any) error {
	if f.isClosed() {
		return errors.New("factory: closed")
	}
	m, err := f.store.GetMission(context.Background(), missionID)
	if err != nil {
		return err
	}
	f.runsMu.Lock()
	if _, busy := f.runs[missionID]; busy {
		f.runsMu.Unlock()
		return errorf(ErrConflict, "mission %s is already running", m.Key)
	}
	ctx, cancel := context.WithCancel(f.baseCtx)
	run := &missionRun{cancel: cancel, done: make(chan struct{})}
	f.runs[missionID] = run
	f.runsMu.Unlock()

	ctx, span := trace.Start(ctx, trace.KindMission, "mission "+m.Key, trace.WithAttrs(map[string]any{
		"mission.id": m.ID, "mission.key": m.Key, "project.id": m.ProjectID, "work_order.id": m.WorkOrderID,
		"mission.attempt": m.Attempt, "mission.tier": string(m.RiskTier), "workflow": wfName,
	}))
	h, err := f.engine.StartRun(ctx, wfName, input)
	if err != nil {
		span.End(err)
		cancel()
		f.runsMu.Lock()
		delete(f.runs, missionID)
		f.runsMu.Unlock()
		close(run.done)
		return err
	}
	f.runsMu.Lock()
	run.runID = h.ID
	f.runsMu.Unlock()
	traceID, _ := span.IDs()
	_ = f.updateMission(context.Background(), missionID, func(m *Mission) error {
		m.RunID = h.ID
		if traceID != "" {
			m.TraceID = traceID
		}
		return nil
	})

	f.wg.Add(1)
	go func() {
		defer f.wg.Done()
		snap, _ := h.Wait(context.Background())
		final := f.finalize(missionID, snap, ctx.Err() != nil)
		switch {
		case final == nil:
			span.End(nil)
		case final.Status == MissionMerged || final.Status == MissionAwaitingReview:
			span.SetAttr("mission.status", string(final.Status))
			span.End(nil)
		case final.Status == MissionCancelled:
			span.SetAttr("mission.status", string(final.Status))
			span.End(context.Canceled)
		default:
			span.SetAttr("mission.status", string(final.Status))
			span.EndStatus(trace.StatusError, final.BlockedReason)
		}
		cancel()
		f.runsMu.Lock()
		if f.runs[missionID] == run {
			delete(f.runs, missionID)
		}
		f.runsMu.Unlock()
		close(run.done)
	}()
	return nil
}

// finalize settles a mission whose run ended: one that is still mid-loop
// (the run failed on a stage error, or was stopped) is blocked with the reason.
func (f *Factory) finalize(missionID string, snap *workflow.StateSnapshot, stopped bool) *Mission {
	ctx := context.Background()
	m, err := f.store.GetMission(ctx, missionID)
	if err != nil {
		return nil
	}
	switch m.Status {
	case MissionDraft, MissionPlanning, MissionInProgress, MissionMergeQueued:
	default:
		return m
	}
	reason := "stage_error"
	for _, st := range m.Stages {
		if st.Status == StageError || st.Status == StageRunning {
			reason = fmt.Sprintf("stage_error: %s: %s", st.Name, firstNonEmpty(st.Error, "did not finish"))
			break
		}
	}
	if reason == "stage_error" && snap != nil && len(snap.Errors) > 0 {
		reason = "stage_error: " + snap.Errors[len(snap.Errors)-1]
	}
	if stopped && f.isClosed() {
		reason = "worker_stopped: the factory shut down while this mission ran; retry it"
	}
	if out, err := f.blockMission(ctx, missionID, reason); err == nil {
		return out
	}
	return m
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

/* ───────────────────────── record helpers ───────────────────────── */

func (f *Factory) saveMissionLocked(ctx context.Context, m *Mission) error {
	m.UpdatedAt = f.now()
	if err := f.store.PutMission(ctx, m); err != nil {
		return err
	}
	f.emit(EventMissionUpdated, m.ProjectID, m.WorkOrderID, m.ID, m)
	return nil
}

// updateMission loads a mission, applies fn and saves it, under f.mu.
func (f *Factory) updateMission(ctx context.Context, id string, fn func(m *Mission) error) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.store.GetMission(ctx, id)
	if err != nil {
		return err
	}
	if err := fn(m); err != nil {
		return err
	}
	return f.saveMissionLocked(ctx, m)
}

// syncWorkOrderLocked moves the mission's work order to the status the
// mission implies.
func (f *Factory) syncWorkOrderLocked(ctx context.Context, m *Mission) {
	wo, err := f.store.GetWorkOrder(ctx, m.WorkOrderID)
	if err != nil {
		return
	}
	to := workOrderStatusFor(m.Status)
	if to == "" || to == wo.Status && to != WOBlocked {
		return
	}
	reason := ""
	if to == WOBlocked {
		reason = fmt.Sprintf("mission %s: %s", m.Key, m.BlockedReason)
		if wo.Status == WOBlocked && wo.BlockedReason == reason {
			return
		}
	}
	if err := moveWorkOrder(wo, to, ActorSystem, reason); err != nil {
		f.log.Warn("factory: work order not moved", "work_order", wo.Key, "to", to, "err", err)
		return
	}
	wo.UpdatedAt = f.now()
	if err := f.store.PutWorkOrder(ctx, wo); err == nil {
		f.emit(EventWorkOrderUpdated, wo.ProjectID, wo.ID, m.ID, wo)
	}
}

// moveMissionTo transitions a mission (system actor) and its work order.
func (f *Factory) moveMissionTo(ctx context.Context, id string, to MissionStatus, reason string, also func(m *Mission)) (*Mission, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	m, err := f.store.GetMission(ctx, id)
	if err != nil {
		return nil, err
	}
	if err := moveMission(m, to, ActorSystem, reason); err != nil {
		return nil, err
	}
	if also != nil {
		also(m)
	}
	if to == MissionMerged || to == MissionCancelled {
		now := f.now()
		m.FinishedAt = &now
	}
	if err := f.saveMissionLocked(ctx, m); err != nil {
		return nil, err
	}
	f.syncWorkOrderLocked(ctx, m)
	return m, nil
}

// blockMission blocks a mission (and its work order) with a reason.
func (f *Factory) blockMission(ctx context.Context, id, reason string) (*Mission, error) {
	return f.moveMissionTo(ctx, id, MissionBlocked, reason, func(m *Mission) {
		now := f.now()
		for i := range m.Stages {
			if m.Stages[i].Status == StageRunning || m.Stages[i].Status == StageWaiting {
				m.Stages[i].Status = StageError
				m.Stages[i].FinishedAt = &now
			}
		}
	})
}

func (f *Factory) cleanupWorkspace(m *Mission) {
	p, err := f.store.GetProject(context.Background(), m.ProjectID)
	repo := ""
	if err == nil && p.Repo.Provider == ProviderLocal {
		repo = p.Repo.Path
	}
	removeWorktree(context.Background(), repo, m.Workspace)
}

/* ───────────────────────── run context ───────────────────────── */

// runCtx is what a stage works with.
type runCtx struct {
	state   *workflow.State
	mission *Mission
	project *Project
	wo      *WorkOrder
}

// load reads the run's mission, project and work order. It reports false
// (and marks the run halted) when the mission is no longer one this run may
// advance: cancelled, blocked, merged or with changes requested.
func (f *Factory) load(ctx context.Context, st *workflow.State) (*runCtx, bool, error) {
	id := stringOf(st, kMissionID)
	m, err := f.store.GetMission(ctx, id)
	if err != nil {
		return nil, false, workflow.WrapFatal(err)
	}
	switch m.Status {
	case MissionCancelled, MissionBlocked, MissionMerged, MissionChangesRequested:
		st.Set(kHalted, true)
		return nil, false, nil
	}
	p, err := f.store.GetProject(ctx, m.ProjectID)
	if err != nil {
		return nil, false, workflow.WrapFatal(err)
	}
	wo, err := f.store.GetWorkOrder(ctx, m.WorkOrderID)
	if err != nil {
		return nil, false, workflow.WrapFatal(err)
	}
	return &runCtx{state: st, mission: m, project: p, wo: wo}, true, nil
}

func (f *Factory) addUsage(ctx context.Context, missionID string, in, out int) {
	if in == 0 && out == 0 {
		return
	}
	_ = f.updateMission(ctx, missionID, func(m *Mission) error {
		m.Usage.TokensIn += in
		m.Usage.TokensOut += out
		return nil
	})
}

func (f *Factory) setStage(ctx context.Context, missionID, name string, fn func(s *Stage)) {
	_ = f.updateMission(ctx, missionID, func(m *Mission) error {
		if m.Status.Terminal() {
			return errors.New("mission finished")
		}
		if s := m.Stage(name); s != nil {
			fn(s)
		}
		return nil
	})
}

/* ───────────────────────── actions ───────────────────────── */

// actPrepare creates (or reuses) the mission's workspace on its branch.
func (f *Factory) actPrepare(ctx context.Context, st *workflow.State) (any, error) {
	rc, ok, err := f.load(ctx, st)
	if !ok {
		return nil, err
	}
	m, p := rc.mission, rc.project
	baseBranch := firstNonEmpty(m.TargetBranch, p.Repo.DefaultBranch)
	var base string
	switch p.Repo.Provider {
	case ProviderLocal:
		base, err = addWorktree(ctx, p.Repo.Path, m.Workspace, m.Branch, baseBranch)
	case ProviderGitHub:
		token, terr := f.githubToken(ctx)
		if terr != nil {
			return nil, terr
		}
		cloneURL := strings.TrimRight(f.cfg.GitHubGitURL, "/") + "/" + p.Repo.Owner + "/" + p.Repo.Name + ".git"
		base, err = cloneWorkspace(ctx, cloneURL, f.cfg.GitHubGitURL, token, m.Workspace, m.Branch, baseBranch)
	}
	if err != nil {
		return nil, fmt.Errorf("workspace: %w", err)
	}
	head, _ := revParse(ctx, m.Workspace, "HEAD")
	_, err = f.moveMissionTo(ctx, m.ID, planningOr(m.Status, boolOf(st, kSkipPlan)), "", func(mm *Mission) {
		if mm.BaseSHA == "" {
			mm.BaseSHA = base
		}
		mm.HeadSHA = head
	})
	if err != nil && !errors.Is(err, ErrInvalidTransition) {
		return nil, err
	}
	return map[string]string{"workspace": m.Workspace, "base_sha": base}, nil
}

func planningOr(cur MissionStatus, skipPlan bool) MissionStatus {
	if skipPlan {
		return MissionInProgress
	}
	if cur == MissionDraft {
		return MissionPlanning
	}
	return cur
}

// actStartBuild moves a planned mission to in_progress.
func (f *Factory) actStartBuild(ctx context.Context, st *workflow.State) (any, error) {
	rc, ok, err := f.load(ctx, st)
	if !ok {
		return nil, err
	}
	if rc.mission.Status == MissionPlanning || rc.mission.Status == MissionDraft {
		if _, err := f.moveMissionTo(ctx, rc.mission.ID, MissionInProgress, "", nil); err != nil {
			return nil, err
		}
	}
	return nil, nil
}

func (f *Factory) actBeginAttempt(ctx context.Context, st *workflow.State) (any, error) {
	st.Set(kAttemptFailed, false)
	return nil, nil
}

// actEndAttempt counts a failed attempt (qa_failures).
func (f *Factory) actEndAttempt(ctx context.Context, st *workflow.State) (any, error) {
	rc, ok, err := f.load(ctx, st)
	if !ok {
		return nil, err
	}
	if !boolOf(st, kAttemptFailed) {
		st.Set(kPassed, true)
		return nil, nil
	}
	st.Set(kPassed, false)
	return nil, f.updateMission(ctx, rc.mission.ID, func(m *Mission) error {
		m.QAFailures++
		return nil
	})
}

// actEscalate blocks the mission when every attempt failed.
func (f *Factory) actEscalate(ctx context.Context, st *workflow.State) (any, error) {
	rc, ok, err := f.load(ctx, st)
	if !ok || boolOf(st, kPassed) {
		return nil, err
	}
	fb := stringOf(st, kFeedback)
	reason := fmt.Sprintf("qa_retries_exhausted: %d counted failures (limit %d)", rc.mission.QAFailures, f.cfg.RetryLimit)
	if fb != "" {
		reason += "; last: " + firstLine(fb)
	}
	st.Set(kHalted, true)
	_, err = f.blockMission(ctx, rc.mission.ID, reason)
	return nil, err
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if len(s) > 300 {
		s = s[:300] + "…"
	}
	return s
}

// evaluateLocked runs the merge decision for m with its current receipt and delivery mode.
func (f *Factory) evaluateLocked(ctx context.Context, m *Mission, approval *Approval) MergeVerdict {
	p, _ := f.store.GetProject(ctx, m.ProjectID)
	wo, _ := f.store.GetWorkOrder(ctx, m.WorkOrderID)
	in := MergeInput{Tier: m.RiskTier, HeadSHA: m.HeadSHA, Approval: approval}
	if p != nil {
		in.AutoMergeTiers = p.Settings.AutoMergeTiers
	}
	if m.ReceiptID != "" {
		if r, err := f.store.GetReceipt(ctx, m.ReceiptID); err == nil {
			in.Receipt = r
			in.ReceiptErr = f.signer.Verify(r)
		}
	}
	dIn := DeliveryMergeInput{
		MergeInput:    in,
		DeliveryMode:  m.DeliveryMode,
		DiffStats:     m.DiffStats,
		StagingBranch: m.TargetBranch,
	}
	if wo != nil {
		dIn.Labels = wo.Labels
	}
	if p != nil {
		if dIn.DeliveryMode == "" {
			dIn.DeliveryMode = p.Settings.DeliveryMode
		}
		dIn.Fleet = p.Settings.Fleet
		dIn.Dark = p.Settings.Dark
		if dIn.DeliveryMode == DeliveryDark {
			dIn.Debt, _ = f.ext.GetComprehensionDebt(ctx, p.ID)
		}
	}
	return DecideDeliveryMerge(dIn)
}

// actDecide is the merge decision after a passing attempt.
func (f *Factory) actDecide(ctx context.Context, st *workflow.State) (any, error) {
	rc, ok, err := f.load(ctx, st)
	if !ok {
		return nil, err
	}
	sctx, span := trace.Start(ctx, trace.KindStage, "merge_decision", trace.WithAttrs(map[string]any{"mission.key": rc.mission.Key, "tier": string(rc.mission.RiskTier)}))
	_ = sctx
	f.mu.Lock()
	m, err := f.store.GetMission(ctx, rc.mission.ID)
	if err != nil {
		f.mu.Unlock()
		span.End(err)
		return nil, err
	}
	v := f.evaluateLocked(ctx, m, nil)
	now := f.now()
	m.MergeDecision = &MergeDecision{Tier: m.RiskTier, Decision: v.Decision, Reason: v.Reason, Mismatches: v.Mismatches, DecidedAt: now}
	merge := m.Stage(StageMerge)
	tid, sid := span.IDs()
	merge.TraceID, merge.SpanID = tid, sid
	var approval *Approval
	switch v.Decision {
	case DecisionAutoMerge:
		err = moveMission(m, MissionMergeQueued, ActorSystem, "")
		merge.Status, merge.Summary = StagePending, "auto_merge: "+v.Reason
	case DecisionNeedsApproval:
		err = moveMission(m, MissionAwaitingReview, ActorSystem, "")
		merge.Status, merge.Summary, merge.StartedAt = StageWaiting, "needs_approval: "+v.Reason, &now
		approval = &Approval{ID: newID(), MissionID: m.ID, ProjectID: m.ProjectID, WorkOrderID: m.WorkOrderID,
			Kind: ApprovalKindMergeT3, Status: ApprovalPending, RequestedAt: now, ReceiptID: m.ReceiptID, HeadSHA: m.HeadSHA}
	default:
		err = moveMission(m, MissionBlocked, ActorSystem, "merge_denied: "+v.Reason)
		merge.Status, merge.Summary, merge.FinishedAt = StageFailed, "blocked: "+v.Reason, &now
	}
	if err != nil {
		f.mu.Unlock()
		span.End(err)
		return nil, err
	}
	if approval != nil {
		if err := f.store.PutApproval(ctx, approval); err != nil {
			f.mu.Unlock()
			span.End(err)
			return nil, err
		}
	}
	if err := f.saveMissionLocked(ctx, m); err != nil {
		f.mu.Unlock()
		span.End(err)
		return nil, err
	}
	f.emit(EventMergeDecided, m.ProjectID, m.WorkOrderID, m.ID, m.MergeDecision)
	if approval != nil {
		f.emit(EventApprovalRequested, m.ProjectID, m.WorkOrderID, m.ID, approval)
	}
	f.syncWorkOrderLocked(ctx, m)
	f.mu.Unlock()

	span.SetAttrs(map[string]any{"decision": string(v.Decision), "reason": v.Reason})
	switch v.Decision {
	case DecisionBlocked:
		st.Set(kHalted, true)
		span.EndStatus(trace.StatusError, v.Reason)
	case DecisionNeedsApproval:
		st.Set(kAwaiting, true)
		span.End(nil)
	default:
		span.End(nil)
	}
	f.reportDecision(ctx, rc.project, m, v)
	return string(v.Decision), nil
}

// reportDecision writes the decision to GitHub as the qa-gate status: success
// for auto_merge, pending for needs_approval, failure for blocked.
func (f *Factory) reportDecision(ctx context.Context, p *Project, m *Mission, v MergeVerdict) {
	if p.Repo.Provider != ProviderGitHub || m.HeadSHA == "" {
		return
	}
	state := map[Decision]string{DecisionAutoMerge: "success", DecisionNeedsApproval: "pending", DecisionBlocked: "failure"}[v.Decision]
	desc := string(v.Decision) + ": " + v.Reason
	if v.Permit && v.Decision == DecisionNeedsApproval {
		state = "success"
	}
	if err := f.gh.SetStatus(ctx, p.Repo.Owner, p.Repo.Name, m.HeadSHA, state, desc, prURL(m)); err != nil {
		f.log.Warn("factory: posting the qa-gate status failed", "mission", m.Key, "err", err)
	}
}

func prURL(m *Mission) string {
	if m.PR != nil {
		return m.PR.URL
	}
	return ""
}

// actMerge merges a mission the merge decision permits. A mission awaiting
// its t3 review merges only once the approval in the store (never the
// signal's payload) approves this exact receipt and head.
func (f *Factory) actMerge(ctx context.Context, st *workflow.State) (any, error) {
	rc, ok, err := f.load(ctx, st)
	if !ok {
		return nil, err
	}
	m := rc.mission
	if m.Status == MissionAwaitingReview {
		f.mu.Lock()
		m, err = f.store.GetMission(ctx, m.ID)
		if err != nil {
			f.mu.Unlock()
			return nil, err
		}
		a := f.latestApprovalLocked(ctx, m.ID)
		if a == nil || a.Status != ApprovalApproved {
			f.mu.Unlock()
			return nil, nil // still pending, or rejected (handled by the reject)
		}
		v := f.evaluateLocked(ctx, m, a)
		now := f.now()
		m.MergeDecision = &MergeDecision{Tier: m.RiskTier, Decision: v.Decision, Reason: v.Reason, Mismatches: v.Mismatches, DecidedAt: now}
		if v.Permit {
			err = moveMission(m, MissionMergeQueued, ActorSystem, "")
		} else {
			err = moveMission(m, MissionBlocked, ActorSystem, "merge_denied: "+v.Reason)
		}
		if err == nil {
			err = f.saveMissionLocked(ctx, m)
			f.emit(EventMergeDecided, m.ProjectID, m.WorkOrderID, m.ID, m.MergeDecision)
			f.syncWorkOrderLocked(ctx, m)
		}
		f.mu.Unlock()
		if err != nil {
			return nil, err
		}
		f.reportDecision(ctx, rc.project, m, v)
		if !v.Permit {
			return nil, nil
		}
	}
	if m.Status != MissionMergeQueued {
		return nil, nil
	}
	sctx, span := trace.Start(ctx, trace.KindStage, StageMerge, trace.WithAttrs(map[string]any{"mission.key": m.Key, "head_sha": m.HeadSHA}))
	tid, sid := span.IDs()
	start := f.now()
	f.setStage(ctx, m.ID, StageMerge, func(s *Stage) {
		s.Status, s.Attempts, s.StartedAt, s.FinishedAt, s.Error = StageRunning, s.Attempts+1, &start, nil, ""
		s.TraceID, s.SpanID = tid, sid
	})
	mergeSHA, merr := f.doMerge(sctx, rc.project, rc.wo, m)
	end := f.now()
	if merr != nil {
		span.End(merr)
		f.setStage(ctx, m.ID, StageMerge, func(s *Stage) {
			s.Status, s.Error, s.FinishedAt = StageFailed, merr.Error(), &end
		})
		reason := "merge_failed: " + merr.Error()
		if errors.Is(merr, ErrMergeConflict) {
			reason = "main_conflict: " + merr.Error()
		}
		st.Set(kHalted, true)
		_, err := f.blockMission(ctx, m.ID, reason)
		return nil, err
	}
	span.SetAttr("merge_sha", mergeSHA)
	span.End(nil)
	// Clean up the workspace and record comprehension debt before publishing
	// MissionMerged so observers waiting on the terminal status see final state.
	f.cleanupWorkspace(m)
	f.recordDarkMerge(ctx, rc.project, m)
	targetBranch := firstNonEmpty(m.TargetBranch, rc.project.Repo.DefaultBranch)
	_, err = f.moveMissionTo(ctx, m.ID, MissionMerged, "", func(mm *Mission) {
		mm.MergeSHA = mergeSHA
		if s := mm.Stage(StageMerge); s != nil {
			s.Status, s.FinishedAt = StagePassed, &end
			s.Summary = strings.TrimSpace(fmt.Sprintf("merged %s into %s as %s. %s", short(mm.HeadSHA), targetBranch, short(mergeSHA), mergeNote(mm)))
		}
	})
	if err != nil {
		return nil, err
	}
	return mergeSHA, nil
}

func mergeNote(m *Mission) string {
	if m.MergeDecision != nil {
		return "Decision: " + string(m.MergeDecision.Decision) + " (" + m.MergeDecision.Reason + ")"
	}
	return ""
}

func (f *Factory) doMerge(ctx context.Context, p *Project, wo *WorkOrder, m *Mission) (string, error) {
	f.mergeMu.Lock()
	defer f.mergeMu.Unlock()
	title := fmt.Sprintf("%s: %s", wo.Key, wo.Title)
	msg := fmt.Sprintf("Merge %s (%s) via GoFlow Factory\n\nFactory-Work-Order: %s\nFactory-Mission: %s\nFactory-Receipt: %s\nFactory-Tier: %s",
		m.Branch, title, wo.Key, m.Key, m.ReceiptID, m.RiskTier)
	targetBranch := firstNonEmpty(m.TargetBranch, p.Repo.DefaultBranch)
	switch p.Repo.Provider {
	case ProviderLocal:
		return mergeLocal(ctx, p.Repo.Path, targetBranch, m.Branch, m.HeadSHA, title+"\n\n"+msg)
	case ProviderGitHub:
		if m.PR == nil {
			return "", errors.New("no pull request to merge")
		}
		return f.gh.Merge(ctx, p.Repo.Owner, p.Repo.Name, m.PR.Number, m.HeadSHA, title, msg)
	}
	return "", fmt.Errorf("unknown repo provider %q", p.Repo.Provider)
}

/* ───────────────────────── stages ───────────────────────── */

type stageOutcome struct {
	passed   bool
	summary  string
	feedback string // given to the fixer when the stage failed
}

type stageFunc func(ctx context.Context, rc *runCtx) (stageOutcome, error)

// stageAction wraps a stage: it records status, attempts, timing and a
// trace span (kind "stage"), skips the rest of an attempt after a failed
// stage, and turns a failure into fixer feedback.
func (f *Factory) stageAction(name string, fn stageFunc) workflow.ActionHandler {
	return func(ctx context.Context, st *workflow.State) (any, error) {
		rc, ok, err := f.load(ctx, st)
		if !ok {
			return nil, err
		}
		if name != StagePlan && boolOf(st, kAttemptFailed) {
			f.setStage(ctx, rc.mission.ID, name, func(s *Stage) {
				s.Status, s.Summary = StageSkipped, "skipped: an earlier stage of this attempt failed"
			})
			return nil, nil
		}
		role := stageRole(name, rc.mission)
		sctx, span := trace.Start(ctx, trace.KindStage, name, trace.WithAttrs(map[string]any{
			"mission.id": rc.mission.ID, "mission.key": rc.mission.Key, "stage": name, "role": string(role),
			"build_attempt": rc.mission.QAFailures + 1,
		}))
		tid, sid := span.IDs()
		start := f.now()
		f.setStage(ctx, rc.mission.ID, name, func(s *Stage) {
			s.Status, s.Role, s.Attempts = StageRunning, role, s.Attempts+1
			s.StartedAt, s.FinishedAt, s.Error, s.Summary = &start, nil, "", ""
			s.TraceID, s.SpanID = tid, sid
		})
		out, err := fn(sctx, rc)
		end := f.now()
		if err != nil {
			if errors.Is(ctx.Err(), context.Canceled) {
				span.End(ctx.Err())
				f.setStage(context.Background(), rc.mission.ID, name, func(s *Stage) { s.Status, s.FinishedAt = StageCancelled, &end })
				return nil, ctx.Err()
			}
			if errors.Is(ctx.Err(), context.DeadlineExceeded) {
				err = fmt.Errorf("timed out after %s: %w", f.cfg.StageTimeout, err)
			}
			span.End(err)
			f.setStage(context.Background(), rc.mission.ID, name, func(s *Stage) { s.Status, s.Error, s.FinishedAt = StageError, err.Error(), &end })
			return nil, err
		}
		span.SetOutput(out.summary)
		if out.passed {
			span.End(nil)
		} else {
			span.EndStatus(trace.StatusError, firstLine(out.summary))
			st.Set(kAttemptFailed, true)
			st.Set(kFeedback, fmt.Sprintf("The %s stage failed: %s\n%s", name, out.summary, out.feedback))
		}
		status := StagePassed
		if !out.passed {
			status = StageFailed
		}
		f.setStage(ctx, rc.mission.ID, name, func(s *Stage) { s.Status, s.Summary, s.FinishedAt = status, out.summary, &end })
		return out.summary, nil
	}
}

func stageRole(name string, m *Mission) Role {
	switch name {
	case StagePlan:
		return RoleSA
	case StageImplement:
		switch m.ExecutionMode {
		case ModeLoop:
			return RoleLoop
		case ModeSwarm:
			return RoleSwarmPeer
		case ModeForeman:
			return RoleForeman
		}
		if m.QAFailures > 0 {
			return RoleFixer
		}
		return RoleDev
	case StageValidate:
		return RoleAcceptance
	case StageCritic:
		return RoleCritic
	case StageQA:
		return RoleGate
	}
	return RoleSystem
}

func decodeOutput[T any](res *agentResult) (T, error) {
	var v T
	if err := json.Unmarshal(res.JSON, &v); err != nil {
		return v, fmt.Errorf("the agent's result is not the expected JSON: %w", err)
	}
	return v, nil
}

// stagePlan: the SA agent plans the mission (read-only tools).
func (f *Factory) stagePlan(ctx context.Context, rc *runCtx) (stageOutcome, error) {
	prompt := missionHeader(rc.project, rc.mission, rc.mission.Workspace) + "\n" + workOrderBlock(rc.wo) +
		"\nRead the repository and write the plan."
	res, err := f.runAgent(ctx, rc.project, rc.mission.Workspace, agentTask{Role: RoleSA, Prompt: prompt})
	if res != nil {
		f.addUsage(ctx, rc.mission.ID, res.Usage.InputTokens, res.Usage.OutputTokens)
	}
	if err != nil {
		return stageOutcome{}, err
	}
	plan, err := decodeOutput[PlanOutput](res)
	if err != nil {
		return stageOutcome{}, err
	}
	if strings.TrimSpace(plan.Summary) == "" {
		return stageOutcome{}, errors.New("the plan has no summary")
	}
	_ = f.updateMission(ctx, rc.mission.ID, func(m *Mission) error {
		m.Plan = &Plan{Summary: plan.Summary, Steps: plan.Steps, Files: plan.Files}
		return nil
	})
	return stageOutcome{passed: true, summary: plan.Summary}, nil
}

// stageImplement: the dev agent (or a fixer after a failure) changes the
// workspace; the factory commits the result. A fix with no new commit is a
// failed attempt.
func (f *Factory) stageImplement(ctx context.Context, rc *runCtx) (stageOutcome, error) {
	m := rc.mission
	switch m.ExecutionMode {
	case ModeLoop:
		return f.stageAgenticLoop(ctx, rc)
	case ModeSwarm:
		return f.stageSwarm(ctx, rc)
	case ModeForeman:
		return f.stageForeman(ctx, rc)
	}
	role := stageRole(StageImplement, m)
	var b strings.Builder
	b.WriteString(missionHeader(rc.project, m, m.Workspace))
	b.WriteString("\n" + workOrderBlock(rc.wo))
	b.WriteString("\nThe plan:\n" + planText(m) + "\n")
	if len(rc.project.Settings.Checks) > 0 {
		b.WriteString("\nThe QA gate will run these checks at your head commit:\n")
		for _, c := range rc.project.Settings.Checks {
			fmt.Fprintf(&b, "- %s: %s\n", c.Name, c.Command)
		}
	}
	if fb := stringOf(rc.state, kFeedback); fb != "" {
		b.WriteString("\nFindings to fix from the previous attempt:\n" + fb + "\n")
	}
	res, err := f.runAgent(ctx, rc.project, m.Workspace, agentTask{Role: role, Prompt: b.String(), Write: true})
	if res != nil {
		f.addUsage(ctx, m.ID, res.Usage.InputTokens, res.Usage.OutputTokens)
	}
	if err != nil {
		return stageOutcome{}, err
	}
	out, err := decodeOutput[BuildOutput](res)
	if err != nil {
		return stageOutcome{}, err
	}
	msg := fmt.Sprintf("%s: %s\n\n%s\n\nFactory-Work-Order: %s\nFactory-Mission: %s\nFactory-Role: %s\nFactory-Build-Attempt: %d",
		rc.wo.Key, rc.wo.Title, strings.TrimSpace(out.Summary), rc.wo.Key, m.Key, role, m.QAFailures+1)
	head, changed, err := commitAll(ctx, m.Workspace, msg)
	if err != nil {
		return stageOutcome{}, fmt.Errorf("commit: %w", err)
	}
	diff := diffStatsFrom(ctx, m.Workspace, m.BaseSHA, false)
	if err := f.updateMission(ctx, m.ID, func(mm *Mission) error {
		mm.HeadSHA = head
		mm.DiffStats = &diff
		return nil
	}); err != nil {
		return stageOutcome{}, err
	}
	if !changed {
		ahead := head != "" && m.BaseSHA != "" && head != m.BaseSHA
		if m.QAFailures == 0 && ahead {
			return stageOutcome{passed: true, summary: "no new changes; the branch already carries this mission's earlier commits (" + short(head) + "). " + out.Summary}, nil
		}
		return stageOutcome{summary: "no_new_commit: the " + string(role) + " agent changed nothing", feedback: "Make a change that addresses the work order and the findings."}, nil
	}
	return stageOutcome{passed: true, summary: fmt.Sprintf("committed %s: %s", short(head), out.Summary)}, nil
}

// stageValidate: the independent validator checks every acceptance
// criterion against the workspace (read-only tools).
func (f *Factory) stageValidate(ctx context.Context, rc *runCtx) (stageOutcome, error) {
	m := rc.mission
	if m.ExecutionMode == ModeLoop && rc.project.Settings.Loop != nil && rc.project.Settings.Loop.SkipReviewStages {
		return stageOutcome{passed: true, summary: "skipped in agentic loop mode (governed by harness back-pressure & QA gate)"}, nil
	}
	if len(rc.wo.AcceptanceCriteria) == 0 {
		return stageOutcome{summary: "not_testable: the work order has no acceptance criteria", feedback: "Add acceptance criteria to the work order."}, nil
	}
	prompt := missionHeader(rc.project, m, m.Workspace) + "\n" + workOrderBlock(rc.wo) +
		"\nThe change (diff against the base):\n" + diffFrom(ctx, m.Workspace, m.BaseSHA, 24<<10)
	res, err := f.runAgent(ctx, rc.project, m.Workspace, agentTask{Role: RoleAcceptance, Prompt: prompt})
	if res != nil {
		f.addUsage(ctx, m.ID, res.Usage.InputTokens, res.Usage.OutputTokens)
	}
	if err != nil {
		return stageOutcome{}, err
	}
	out, err := decodeOutput[ValidationOutput](res)
	if err != nil {
		return stageOutcome{}, err
	}
	delivered := 0
	var missing []string
	for _, c := range out.Criteria {
		if c.Verdict == "delivered" {
			delivered++
		} else {
			missing = append(missing, fmt.Sprintf("- %s: %s (%s)", c.Criterion, c.Verdict, c.Evidence))
		}
	}
	// Pass only when the validator says pass AND every criterion it judged
	// is delivered AND it judged at least as many as the work order has.
	passed := out.Verdict == "pass" && len(missing) == 0 && delivered >= len(rc.wo.AcceptanceCriteria)
	summary := fmt.Sprintf("%d/%d criteria delivered. %s", delivered, len(rc.wo.AcceptanceCriteria), out.Summary)
	return stageOutcome{passed: passed, summary: summary, feedback: strings.Join(missing, "\n")}, nil
}

// stageCritic: the critic reviews the diff against the coding standard.
func (f *Factory) stageCritic(ctx context.Context, rc *runCtx) (stageOutcome, error) {
	m := rc.mission
	if m.ExecutionMode == ModeLoop && rc.project.Settings.Loop != nil && rc.project.Settings.Loop.SkipReviewStages {
		return stageOutcome{passed: true, summary: "skipped in agentic loop mode (governed by harness back-pressure & QA gate)"}, nil
	}
	prompt := missionHeader(rc.project, m, m.Workspace) + "\n" + workOrderBlock(rc.wo) +
		"\nReview this change (diff against the base):\n" + diffFrom(ctx, m.Workspace, m.BaseSHA, 48<<10)
	res, err := f.runAgent(ctx, rc.project, m.Workspace, agentTask{Role: RoleCritic, Prompt: prompt})
	if res != nil {
		f.addUsage(ctx, m.ID, res.Usage.InputTokens, res.Usage.OutputTokens)
	}
	if err != nil {
		return stageOutcome{}, err
	}
	out, err := decodeOutput[CriticOutput](res)
	if err != nil {
		return stageOutcome{}, err
	}
	var blocking []string
	for _, fd := range out.Findings {
		if fd.Severity == "blocking" {
			blocking = append(blocking, fmt.Sprintf("- %s:%d %s", fd.File, fd.Line, fd.Message))
		}
	}
	passed := out.Verdict == "pass" && len(blocking) == 0
	summary := fmt.Sprintf("%d finding(s), %d blocking. %s", len(out.Findings), len(blocking), out.Summary)
	return stageOutcome{passed: passed, summary: summary, feedback: strings.Join(blocking, "\n")}, nil
}

// stageQA is the QA gate: the project's checks run at the exact head commit
// in a clean workspace, and the result is a signed receipt. On GitHub the
// branch is pushed and the pull request opened first, and the receipt is
// reported on the head.
func (f *Factory) stageQA(ctx context.Context, rc *runCtx) (stageOutcome, error) {
	m, p := rc.mission, rc.project
	head, err := revParse(ctx, m.Workspace, "HEAD")
	if err != nil {
		return stageOutcome{}, err
	}
	if !strings.EqualFold(head, m.HeadSHA) {
		return stageOutcome{}, fmt.Errorf("the workspace head %s is not the mission head %s", short(head), short(m.HeadSHA))
	}
	clean, err := worktreeClean(ctx, m.Workspace)
	if err != nil {
		return stageOutcome{}, err
	}
	if !clean {
		// Uncommitted changes would be tested but not merged: refuse.
		return stageOutcome{}, errors.New("the workspace has uncommitted changes; the QA gate only tests a committed head")
	}
	if p.Repo.Provider == ProviderGitHub {
		if err := f.publishBranch(ctx, p, rc.wo, m); err != nil {
			return stageOutcome{}, err
		}
	}

	results := runChecks(ctx, m.Workspace, p.Settings.Checks)
	// The head must not have moved while the checks ran.
	if after, _ := revParse(ctx, m.Workspace, "HEAD"); !strings.EqualFold(after, head) {
		return stageOutcome{}, fmt.Errorf("the head moved from %s to %s while the checks ran", short(head), short(after))
	}
	verdict := VerdictPass
	if len(results) == 0 {
		verdict = VerdictFail
	}
	var failing []string
	for _, r := range results {
		if r.Status != CheckPass {
			verdict = VerdictFail
			failing = append(failing, fmt.Sprintf("- check %s: %s\n%s", r.Name, r.Status, lastLines(r.OutputTail, 30)))
		}
	}
	rec := &Receipt{
		ID: newID(), MissionID: m.ID, Repo: p.Repo.FullName(), Branch: m.Branch, HeadSHA: head,
		Checks: results, Verdict: verdict, CreatedAt: f.now().Truncate(time.Second),
	}
	if err := f.signer.Sign(rec); err != nil {
		return stageOutcome{}, err
	}
	if err := f.store.PutReceipt(ctx, rec); err != nil {
		return stageOutcome{}, err
	}
	if err := f.updateMission(ctx, m.ID, func(mm *Mission) error { mm.ReceiptID = rec.ID; return nil }); err != nil {
		return stageOutcome{}, err
	}
	f.emit(EventReceiptIssued, m.ProjectID, m.WorkOrderID, m.ID, rec)
	if span := trace.FromContext(ctx); span != nil {
		span.SetAttrs(map[string]any{"receipt.id": rec.ID, "receipt.verdict": string(rec.Verdict), "head_sha": head})
	}
	if p.Repo.Provider == ProviderGitHub {
		f.reportReceipt(ctx, p, m, rec)
	}
	if len(results) == 0 {
		return stageOutcome{summary: fmt.Sprintf("receipt %s: fail — the project has no required checks, and nothing untested passes", rec.ID),
			feedback: "Configure at least one check on the project."}, nil
	}
	pass := 0
	for _, r := range results {
		if r.Status == CheckPass {
			pass++
		}
	}
	summary := fmt.Sprintf("receipt %s: %s (%d/%d checks passed) at %s", rec.ID, verdict, pass, len(results), short(head))
	return stageOutcome{passed: verdict == VerdictPass, summary: summary, feedback: strings.Join(failing, "\n")}, nil
}

// runChecks runs each check with sh -c in ws, with a scrubbed environment and
// its timeout (default 10 minutes). A check that cannot start or times out is
// "error" (not tested), never a pass.
func runChecks(ctx context.Context, ws string, checks []Check) []CheckResult {
	out := make([]CheckResult, 0, len(checks))
	for _, c := range checks {
		timeout := time.Duration(c.TimeoutSeconds) * time.Second
		if timeout <= 0 {
			timeout = 10 * time.Minute
		}
		cctx, cancel := context.WithTimeout(ctx, timeout)
		start := time.Now()
		cmd := exec.CommandContext(cctx, "sh", "-c", c.Command)
		cmd.Dir = ws
		cmd.Env = scrubbedEnv("GIT_TERMINAL_PROMPT=0", "CI=true", "GOFLOW_FACTORY_CHECK="+c.Name)
		cmd.WaitDelay = 5 * time.Second
		outBytes, err := cmd.CombinedOutput()
		dur := time.Since(start)
		cancel()
		res := CheckResult{Name: c.Name, DurationMs: dur.Milliseconds(), OutputTail: tail(string(outBytes), 4000), Status: CheckPass}
		switch {
		case err == nil:
		case cctx.Err() == context.DeadlineExceeded:
			res.Status = CheckError
			res.OutputTail = tail(res.OutputTail+fmt.Sprintf("\n[goflow] check timed out after %s", timeout), 4000)
		case ctx.Err() != nil:
			res.Status = CheckError
			res.OutputTail = tail(res.OutputTail+"\n[goflow] check cancelled", 4000)
		case exitCode(err) > 0:
			res.Status = CheckFail
		default:
			res.Status = CheckError
			res.OutputTail = tail(res.OutputTail+"\n[goflow] "+err.Error(), 4000)
		}
		out = append(out, res)
	}
	return out
}

// publishBranch pushes the mission branch and opens or updates its PR.
func (f *Factory) publishBranch(ctx context.Context, p *Project, wo *WorkOrder, m *Mission) error {
	token, err := f.githubToken(ctx)
	if err != nil {
		return err
	}
	if err := pushBranch(ctx, m.Workspace, f.cfg.GitHubGitURL, token, m.Branch); err != nil {
		return fmt.Errorf("push: %w", err)
	}
	body := fmt.Sprintf("Work order **%s**: %s\n\n%s\n\nMission %s · risk tier `%s` · opened by GoFlow Factory. The QA gate reports on this head as `%s`.",
		wo.Key, wo.Title, wo.Description, m.Key, m.RiskTier, QAGateContext)
	pr, err := f.gh.EnsurePullRequest(ctx, p.Repo.Owner, p.Repo.Name, m.Branch, p.Repo.DefaultBranch, wo.Key+": "+wo.Title, body)
	if err != nil {
		return fmt.Errorf("pull request: %w", err)
	}
	return f.updateMission(ctx, m.ID, func(mm *Mission) error { mm.PR = pr; return nil })
}

// reportReceipt posts the receipt as the qa-gate status and a PR comment.
func (f *Factory) reportReceipt(ctx context.Context, p *Project, m *Mission, r *Receipt) {
	state := "failure"
	if r.Verdict == VerdictPass {
		state = "pending" // the merge decision sets the final state
	}
	if err := f.gh.SetStatus(ctx, p.Repo.Owner, p.Repo.Name, r.HeadSHA, state, "receipt "+string(r.Verdict)+" ("+r.ID+")", ""); err != nil {
		f.log.Warn("factory: posting the receipt status failed", "mission", m.Key, "err", err)
	}
	cur, _ := f.store.GetMission(ctx, m.ID)
	if cur == nil || cur.PR == nil {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "### QA receipt `%s`: **%s** at `%s`\n\n| Check | Status | Duration |\n|---|---|---|\n", r.ID, r.Verdict, short(r.HeadSHA))
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "| %s | %s | %d ms |\n", c.Name, c.Status, c.DurationMs)
	}
	js, _ := json.MarshalIndent(r, "", "  ")
	fmt.Fprintf(&b, "\nSigned with `%s`. Verify with `POST /api/factory/v1/receipts/verify`.\n\n<details><summary>Signed receipt</summary>\n\n```json\n%s\n```\n</details>\n", r.KeyID, js)
	if err := f.gh.Comment(ctx, p.Repo.Owner, p.Repo.Name, cur.PR.Number, b.String()); err != nil {
		f.log.Warn("factory: posting the receipt comment failed", "mission", m.Key, "err", err)
	}
}

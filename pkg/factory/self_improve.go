package factory

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/tools"
)

// StageTelemetry summarizes reliability and performance of one mission stage.
type StageTelemetry struct {
	Stage         string  `json:"stage"`
	Runs          int     `json:"runs"`
	Passed        int     `json:"passed"`
	Failed        int     `json:"failed"`
	Errors        int     `json:"errors"`
	FailureRate   float64 `json:"failure_rate"`
	AvgDurationMs int64   `json:"avg_duration_ms"`
}

// TelemetryReport aggregates mission outcomes, bottlenecks, token spend, and
// comprehension debt for a Self-Improving Factory.
type TelemetryReport struct {
	ProjectID         string             `json:"project_id"`
	TotalMissions     int                `json:"total_missions"`
	MergedMissions    int                `json:"merged_missions"`
	BlockedMissions   int                `json:"blocked_missions"`
	ActiveMissions    int                `json:"active_missions"`
	MergeRate         float64            `json:"merge_rate"`
	FailureRate       float64            `json:"failure_rate"`
	AvgQAFailures     float64            `json:"avg_qa_failures"`
	AvgTokensPerRun   int                `json:"avg_tokens_per_run"`
	BottleneckStage   string             `json:"bottleneck_stage,omitempty"`
	TopBlockReasons   []string           `json:"top_block_reasons,omitempty"`
	Stages            []StageTelemetry   `json:"stages"`
	ComprehensionDebt *ComprehensionDebt `json:"comprehension_debt,omitempty"`
	GeneratedAt       time.Time          `json:"generated_at"`
}

// OptimizationKind names the type of self-improvement adjustment proposed by the meta-agent.
type OptimizationKind string

const (
	OptPromptUpdate    OptimizationKind = "prompt_update"
	OptExecutionMode   OptimizationKind = "execution_mode"
	OptHarnessTuning   OptimizationKind = "harness_tuning"
	OptGuardrailUpdate OptimizationKind = "guardrail_update"
)

// OptimizationStatus tracks a proposal's lifecycle.
type OptimizationStatus string

const (
	OptPending    OptimizationStatus = "pending"
	OptApplied    OptimizationStatus = "applied"
	OptRolledBack OptimizationStatus = "rolled_back"
	OptRejected   OptimizationStatus = "rejected"
)

// OptimizationProposal is an auditable change proposed by the Self-Improving Factory's
// meta-agent, complete with a pre-apply snapshot so regressions can be rolled back.
type OptimizationProposal struct {
	ID              string             `json:"id"`
	ProjectID       string             `json:"project_id"`
	Kind            OptimizationKind   `json:"kind"`
	Title           string             `json:"title"`
	Rationale       string             `json:"rationale"`
	Status          OptimizationStatus `json:"status"`
	TargetRole      Role               `json:"target_role,omitempty"`
	PromptAppend    string             `json:"prompt_append,omitempty"`
	ExecutionMode   ExecutionMode      `json:"execution_mode,omitempty"`
	MaxIterations   int                `json:"max_iterations,omitempty"`
	StallLimit      int                `json:"stall_limit,omitempty"`
	DeniedPaths     []string           `json:"denied_paths,omitempty"`
	PreviousState   *ProjectSettings   `json:"previous_state,omitempty"`
	BaselineFailPct float64            `json:"baseline_failure_rate,omitempty"`
	CreatedAt       time.Time          `json:"created_at"`
	AppliedAt       *time.Time         `json:"applied_at,omitempty"`
	RolledBackAt    *time.Time         `json:"rolled_back_at,omitempty"`
}

// MetaAnalysisOutput is the JSON response from RoleMeta.
type MetaAnalysisOutput struct {
	Summary   string `json:"summary"`
	Proposals []struct {
		Kind          OptimizationKind `json:"kind"`
		Title         string           `json:"title"`
		Rationale     string           `json:"rationale"`
		TargetRole    Role             `json:"target_role,omitempty"`
		PromptAppend  string           `json:"prompt_append,omitempty"`
		ExecutionMode ExecutionMode    `json:"execution_mode,omitempty"`
		MaxIterations int              `json:"max_iterations,omitempty"`
		StallLimit    int              `json:"stall_limit,omitempty"`
		DeniedPaths   []string         `json:"denied_paths,omitempty"`
	} `json:"proposals"`
}

// AnalyzeTelemetry computes stage failure rates, bottlenecks, retries, token
// spend, and Dark Factory comprehension debt across a project's missions.
func (f *Factory) AnalyzeTelemetry(ctx context.Context, projectID string) (*TelemetryReport, error) {
	if _, err := f.store.GetProject(ctx, projectID); err != nil {
		return nil, err
	}
	missions, err := f.store.ListMissions(ctx)
	if err != nil {
		return nil, err
	}

	rep := &TelemetryReport{
		ProjectID:   projectID,
		GeneratedAt: f.now(),
	}

	type stageAgg struct {
		runs, passed, failed, errs int
		durMs                      int64
	}
	stageMap := map[string]*stageAgg{}
	reasonCounts := map[string]int{}
	var totalQAFails, totalTokens int

	for _, m := range missions {
		if m.ProjectID != projectID {
			continue
		}
		rep.TotalMissions++
		totalQAFails += m.QAFailures
		totalTokens += m.Usage.TokensIn + m.Usage.TokensOut

		switch m.Status {
		case MissionMerged:
			rep.MergedMissions++
		case MissionBlocked:
			rep.BlockedMissions++
			if m.BlockedReason != "" {
				key := firstLine(m.BlockedReason)
				if idx := strings.Index(key, ":"); idx > 0 {
					key = strings.TrimSpace(key[:idx])
				}
				reasonCounts[key]++
			}
		default:
			if m.Status.Active() {
				rep.ActiveMissions++
			}
		}

		for _, st := range m.Stages {
			if st.Attempts == 0 && st.Status == StagePending {
				continue
			}
			agg := stageMap[st.Name]
			if agg == nil {
				agg = &stageAgg{}
				stageMap[st.Name] = agg
			}
			agg.runs++
			switch st.Status {
			case StagePassed:
				agg.passed++
			case StageFailed:
				agg.failed++
			case StageError:
				agg.errs++
			}
			if st.StartedAt != nil && st.FinishedAt != nil {
				agg.durMs += st.FinishedAt.Sub(*st.StartedAt).Milliseconds()
			}
		}
	}

	finished := rep.MergedMissions + rep.BlockedMissions
	if finished > 0 {
		rep.MergeRate = float64(rep.MergedMissions) / float64(finished)
		rep.FailureRate = float64(rep.BlockedMissions) / float64(finished)
	}
	if rep.TotalMissions > 0 {
		rep.AvgQAFailures = float64(totalQAFails) / float64(rep.TotalMissions)
		rep.AvgTokensPerRun = totalTokens / rep.TotalMissions
	}

	var worstStage string
	worstRate := -1.0
	for _, name := range StageNames {
		agg := stageMap[name]
		if agg == nil {
			continue
		}
		failRate := float64(agg.failed+agg.errs) / float64(agg.runs)
		avgDur := agg.durMs / int64(agg.runs)
		rep.Stages = append(rep.Stages, StageTelemetry{
			Stage:         name,
			Runs:          agg.runs,
			Passed:        agg.passed,
			Failed:        agg.failed,
			Errors:        agg.errs,
			FailureRate:   failRate,
			AvgDurationMs: avgDur,
		})
		if failRate > worstRate && (agg.failed+agg.errs) > 0 {
			worstRate = failRate
			worstStage = name
		}
	}
	rep.BottleneckStage = worstStage

	type rc struct {
		k string
		n int
	}
	var reasons []rc
	for k, n := range reasonCounts {
		reasons = append(reasons, rc{k, n})
	}
	sort.Slice(reasons, func(i, j int) bool { return reasons[i].n > reasons[j].n })
	for i := 0; i < len(reasons) && i < 5; i++ {
		rep.TopBlockReasons = append(rep.TopBlockReasons, fmt.Sprintf("%s (%d)", reasons[i].k, reasons[i].n))
	}

	if debt, err := f.ext.GetComprehensionDebt(ctx, projectID); err == nil && debt != nil && (debt.UnreviewedMerges > 0 || debt.WarningActive) {
		rep.ComprehensionDebt = debt
	}

	return rep, nil
}

// ProposeImprovements runs the Self-Improving Factory meta-agent over the project's
// telemetry report, persists auditable OptimizationProposals, and auto-applies them
// when SelfImprovementConfig.AutoApply is enabled.
func (f *Factory) ProposeImprovements(ctx context.Context, projectID string) ([]*OptimizationProposal, *TelemetryReport, error) {
	p, err := f.store.GetProject(ctx, projectID)
	if err != nil {
		return nil, nil, err
	}
	rep, err := f.AnalyzeTelemetry(ctx, projectID)
	if err != nil {
		return nil, nil, err
	}

	repJSON, _ := json.MarshalIndent(rep, "", "  ")
	prompt := fmt.Sprintf("Project: %s (%s)\nCurrent execution_mode: %s\nCurrent delivery_mode: %s\n\nTelemetry report:\n%s\n\nAnalyze failure rates and bottlenecks and return concrete proposals.",
		p.Name, p.Key, p.Settings.ExecutionMode.Effective(), p.Settings.DeliveryMode, string(repJSON))

	var proposals []*OptimizationProposal
	if res, err := f.runAgentWithTools(ctx, p, "", tools.NewRegistry(), agentTask{Role: RoleMeta, Prompt: prompt}); err == nil && res != nil {
		if out, derr := decodeOutput[MetaAnalysisOutput](res); derr == nil {
			for _, item := range out.Proposals {
				if item.Title == "" {
					continue
				}
				prop := &OptimizationProposal{
					ID:              newID(),
					ProjectID:       p.ID,
					Kind:            item.Kind,
					Title:           item.Title,
					Rationale:       item.Rationale,
					Status:          OptPending,
					TargetRole:      item.TargetRole,
					PromptAppend:    item.PromptAppend,
					ExecutionMode:   item.ExecutionMode,
					MaxIterations:   item.MaxIterations,
					StallLimit:      item.StallLimit,
					DeniedPaths:     item.DeniedPaths,
					BaselineFailPct: rep.FailureRate,
					CreatedAt:       f.now(),
				}
				proposals = append(proposals, prop)
			}
		}
	}

	// Deterministic telemetry-based fallback/supplement when high failure rate or QA retries are observed.
	if len(proposals) == 0 && (rep.FailureRate > 0 || rep.AvgQAFailures >= 1.0) {
		targetRole := RoleDev
		promptHint := "Run the project's required checks before finishing and verify every acceptance criterion explicitly."
		if rep.BottleneckStage == StageCritic {
			promptHint = "Address code quality, error handling, and unit test coverage proactively to prevent critic blocking findings."
		} else if rep.BottleneckStage == StageValidate {
			promptHint = "Cross-check every work order acceptance criterion verbatim against edited files before finishing."
		}
		proposals = append(proposals, &OptimizationProposal{
			ID:              newID(),
			ProjectID:       p.ID,
			Kind:            OptPromptUpdate,
			Title:           fmt.Sprintf("Refine %s prompt for %s bottleneck", targetRole, firstNonEmpty(rep.BottleneckStage, "qa")),
			Rationale:       fmt.Sprintf("Observed failure_rate=%.0f%% and avg_qa_failures=%.2f across %d missions.", rep.FailureRate*100, rep.AvgQAFailures, rep.TotalMissions),
			Status:          OptPending,
			TargetRole:      targetRole,
			PromptAppend:    promptHint,
			BaselineFailPct: rep.FailureRate,
			CreatedAt:       f.now(),
		})
	}

	autoApply := p.Settings.SelfImprovement != nil && p.Settings.SelfImprovement.AutoApply
	for i, prop := range proposals {
		if err := f.ext.PutOptimization(ctx, prop); err != nil {
			return nil, rep, err
		}
		f.emit(EventOptimizationProposed, p.ID, "", "", prop)
		if autoApply {
			if applied, err := f.ApplyOptimization(ctx, prop.ID); err == nil {
				proposals[i] = applied
			}
		}
	}
	return proposals, rep, nil
}

// ListOptimizations lists all optimization proposals for a project.
func (f *Factory) ListOptimizations(ctx context.Context, projectID string) ([]*OptimizationProposal, error) {
	if projectID != "" {
		if _, err := f.store.GetProject(ctx, projectID); err != nil {
			return nil, err
		}
	}
	return f.ext.ListOptimizations(ctx, projectID)
}

// ApplyOptimization applies a pending OptimizationProposal to its project's settings,
// storing a snapshot of the previous settings so RollbackOptimization can revert cleanly.
func (f *Factory) ApplyOptimization(ctx context.Context, proposalID string) (*OptimizationProposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	prop, err := f.ext.GetOptimization(ctx, proposalID)
	if err != nil {
		return nil, err
	}
	if prop.Status != OptPending {
		return nil, errorf(ErrInvalidTransition, "optimization %s is %s", prop.ID, prop.Status)
	}
	p, err := f.store.GetProject(ctx, prop.ProjectID)
	if err != nil {
		return nil, err
	}

	prev := cloneJSON(&p.Settings)
	prop.PreviousState = prev

	switch prop.Kind {
	case OptPromptUpdate:
		role := prop.TargetRole
		if role == "" {
			role = RoleDev
		}
		if p.Settings.RolePromptOverrides == nil {
			p.Settings.RolePromptOverrides = map[Role]string{}
		}
		existing := strings.TrimSpace(p.Settings.RolePromptOverrides[role])
		if existing != "" {
			p.Settings.RolePromptOverrides[role] = existing + "\n" + strings.TrimSpace(prop.PromptAppend)
		} else {
			p.Settings.RolePromptOverrides[role] = strings.TrimSpace(prop.PromptAppend)
		}

	case OptExecutionMode:
		if !prop.ExecutionMode.Valid() || prop.ExecutionMode == "" {
			return nil, errorf(ErrValidation, "invalid execution_mode %q in optimization", prop.ExecutionMode)
		}
		p.Settings.ExecutionMode = prop.ExecutionMode

	case OptHarnessTuning:
		if p.Settings.Harness == nil {
			p.Settings.Harness = &HarnessConfig{}
		}
		if prop.MaxIterations > 0 {
			p.Settings.Harness.MaxIterations = prop.MaxIterations
		}
		if prop.StallLimit > 0 {
			p.Settings.Harness.StallLimit = prop.StallLimit
		}

	case OptGuardrailUpdate:
		if p.Settings.Harness == nil {
			p.Settings.Harness = &HarnessConfig{}
		}
		for _, dp := range prop.DeniedPaths {
			if dp != "" {
				p.Settings.Harness.DeniedPaths = append(p.Settings.Harness.DeniedPaths, dp)
			}
		}

	default:
		return nil, errorf(ErrValidation, "unknown optimization kind %q", prop.Kind)
	}

	now := f.now()
	p.UpdatedAt = now
	if err := f.store.PutProject(ctx, p); err != nil {
		return nil, err
	}
	prop.Status = OptApplied
	prop.AppliedAt = &now
	if err := f.ext.PutOptimization(ctx, prop); err != nil {
		return nil, err
	}
	f.emit(EventProjectUpdated, p.ID, "", "", p)
	f.emit(EventOptimizationApplied, p.ID, "", "", prop)
	return prop, nil
}

// RollbackOptimization reverts an applied OptimizationProposal back to its pre-apply ProjectSettings snapshot.
func (f *Factory) RollbackOptimization(ctx context.Context, proposalID string) (*OptimizationProposal, error) {
	f.mu.Lock()
	defer f.mu.Unlock()

	prop, err := f.ext.GetOptimization(ctx, proposalID)
	if err != nil {
		return nil, err
	}
	if prop.Status != OptApplied || prop.PreviousState == nil {
		return nil, errorf(ErrInvalidTransition, "optimization %s cannot be rolled back (status %s)", prop.ID, prop.Status)
	}
	p, err := f.store.GetProject(ctx, prop.ProjectID)
	if err != nil {
		return nil, err
	}

	now := f.now()
	p.Settings = *cloneJSON(prop.PreviousState)
	p.UpdatedAt = now
	if err := f.store.PutProject(ctx, p); err != nil {
		return nil, err
	}
	prop.Status = OptRolledBack
	prop.RolledBackAt = &now
	if err := f.ext.PutOptimization(ctx, prop); err != nil {
		return nil, err
	}
	f.emit(EventProjectUpdated, p.ID, "", "", p)
	f.emit(EventOptimizationRolledBack, p.ID, "", "", prop)
	return prop, nil
}

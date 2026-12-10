package factory

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// LoopOutput is the JSON response from one iteration of a RoleLoop agent.
type LoopOutput struct {
	Summary string `json:"summary"`
	Done    bool   `json:"done"`
	Note    string `json:"note,omitempty"`
}

// stageAgenticLoop runs single-thread continuous plan → act → observe execution
// ("Ralph loop" / "dark loop") inside a deterministic Agent Harness until
// back-pressure checks pass or budgets/stall limits stop the loop.
func (f *Factory) stageAgenticLoop(ctx context.Context, rc *runCtx) (stageOutcome, error) {
	m, p, wo := rc.mission, rc.project, rc.wo

	loopCfg := LoopConfig{MaxIterations: 10, StallWindow: 3}
	if p.Settings.Loop != nil {
		loopCfg = *p.Settings.Loop
		if loopCfg.MaxIterations <= 0 {
			loopCfg.MaxIterations = 10
		}
		if loopCfg.StallWindow <= 0 {
			loopCfg.StallWindow = 3
		}
	}

	hCfg := HarnessConfig{
		MaxIterations:      loopCfg.MaxIterations,
		MaxDurationSeconds: loopCfg.MaxDurationSeconds,
		MaxTokens:          loopCfg.MaxTokens,
		StallLimit:         loopCfg.StallWindow,
		RequireChecks:      len(p.Settings.Checks) > 0,
	}
	if p.Settings.Harness != nil {
		hc := *p.Settings.Harness
		if hc.MaxIterations <= 0 {
			hc.MaxIterations = loopCfg.MaxIterations
		}
		if hc.MaxDurationSeconds <= 0 {
			hc.MaxDurationSeconds = loopCfg.MaxDurationSeconds
		}
		if hc.MaxTokens <= 0 {
			hc.MaxTokens = loopCfg.MaxTokens
		}
		if hc.StallLimit <= 0 {
			hc.StallLimit = loopCfg.StallWindow
		}
		hCfg = hc
	}

	harness := NewHarness(m.Workspace, m.BaseSHA, &hCfg, p.Settings.Checks)
	reg, err := harness.Tools(true, p.Settings.ShellAllow)
	if err != nil {
		return stageOutcome{}, err
	}

	lastFeedback := stringOf(rc.state, kFeedback)
	lastSummary := ""
	stopReason := "max_iterations"
	passed := false

	for iter := 1; iter <= hCfg.MaxIterations; iter++ {
		if budget := harness.CheckBudget(); budget != "" {
			stopReason = budget
			break
		}
		if err := ctx.Err(); err != nil {
			return stageOutcome{}, err
		}

		iterStart := time.Now()
		var b strings.Builder
		b.WriteString(missionHeader(p, m, m.Workspace))
		fmt.Fprintf(&b, "Execution mode: agentic_loop (iteration %d/%d)\n\n", iter, hCfg.MaxIterations)
		b.WriteString(workOrderBlock(wo))
		if m.Plan != nil {
			b.WriteString("\nInitial plan:\n" + planText(m) + "\n")
		}
		if notes := harness.NotesBlock(); notes != "" {
			b.WriteString("\n" + notes + "\n")
		}
		if len(harness.Checks()) > 0 {
			b.WriteString("\nBack-pressure gates run after your turn:\n")
			for _, c := range harness.Checks() {
				fmt.Fprintf(&b, "- %s: %s\n", c.Name, c.Command)
			}
		}
		if lastFeedback != "" {
			b.WriteString("\nBack-pressure failures to fix from previous iteration:\n" + lastFeedback + "\n")
		}

		res, err := f.runAgentWithTools(ctx, p, m.Workspace, reg, agentTask{
			Role:   RoleLoop,
			Prompt: b.String(),
			Write:  true,
		})
		iterTokens := 0
		if res != nil {
			f.addUsage(ctx, m.ID, res.Usage.InputTokens, res.Usage.OutputTokens)
			harness.RecordTokens(res.Usage.InputTokens, res.Usage.OutputTokens)
			iterTokens = res.Usage.InputTokens + res.Usage.OutputTokens
		}
		if err != nil {
			return stageOutcome{}, err
		}
		out, err := decodeOutput[LoopOutput](res)
		if err != nil {
			return stageOutcome{}, err
		}
		lastSummary = strings.TrimSpace(out.Summary)
		if out.Note != "" {
			harness.AddNote(fmt.Sprintf("[iter %d] %s", iter, out.Note))
		} else if lastSummary != "" {
			harness.AddNote(fmt.Sprintf("[iter %d] %s", iter, lastSummary))
		}

		if loopCfg.AutoCommitEachStep {
			msg := fmt.Sprintf("%s: loop iteration %d\n\n%s\n\nFactory-Work-Order: %s\nFactory-Mission: %s\nFactory-Role: loop",
				wo.Key, iter, lastSummary, wo.Key, m.Key)
			if head, changed, cerr := commitAll(ctx, m.Workspace, msg); cerr == nil && changed {
				_ = f.updateMission(ctx, m.ID, func(mm *Mission) error { mm.HeadSHA = head; return nil })
			}
		}

		verdict := harness.Evaluate(ctx, iter, lastSummary, iterTokens, time.Since(iterStart))
		f.emit(EventHarnessIteration, p.ID, wo.ID, m.ID, verdict.Iteration)

		if verdict.Iteration.Passed {
			passed = true
			stopReason = "checks_passed"
			break
		}
		lastFeedback = verdict.Feedback
		if verdict.Stalled {
			stopReason = fmt.Sprintf("stalled_after_%d_identical_failures", hCfg.StallLimit)
			break
		}
		if verdict.BudgetStop != "" {
			stopReason = verdict.BudgetStop
			break
		}
	}

	commitMsg := fmt.Sprintf("%s: %s\n\n%s\n\nFactory-Work-Order: %s\nFactory-Mission: %s\nFactory-Role: loop\nFactory-Loop-Stop: %s",
		wo.Key, wo.Title, firstNonEmpty(lastSummary, "agentic loop completed"), wo.Key, m.Key, stopReason)
	head, changed, err := commitAll(ctx, m.Workspace, commitMsg)
	if err != nil {
		return stageOutcome{}, fmt.Errorf("commit: %w", err)
	}

	report := harness.Report(ctx, ModeLoop, passed, stopReason)
	diffStats := report.DiffStats
	if err := f.updateMission(ctx, m.ID, func(mm *Mission) error {
		mm.HeadSHA = head
		mm.HarnessReport = report
		mm.DiffStats = &diffStats
		return nil
	}); err != nil {
		return stageOutcome{}, err
	}

	ahead := head != "" && m.BaseSHA != "" && head != m.BaseSHA
	if !changed && !ahead {
		return stageOutcome{
			passed:   false,
			summary:  fmt.Sprintf("agentic loop stopped (%s) with no committed changes", stopReason),
			feedback: firstNonEmpty(lastFeedback, "Make changes to satisfy the work order and checks."),
		}, nil
	}
	if !passed {
		return stageOutcome{
			passed:   false,
			summary:  fmt.Sprintf("agentic loop stopped after %d iteration(s): %s", report.Iterations, stopReason),
			feedback: lastFeedback,
		}, nil
	}
	return stageOutcome{
		passed:  true,
		summary: fmt.Sprintf("agentic loop converged in %d iteration(s) at %s (%s)", report.Iterations, short(head), firstNonEmpty(lastSummary, stopReason)),
	}, nil
}

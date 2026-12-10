package factory

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
)

// ForemanSubtask is one delegated unit of work planned by the Foreman / Tech Lead.
type ForemanSubtask struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Role         Role     `json:"role"` // triage, dev, qa_engineer, security, critic
	Instructions string   `json:"instructions"`
	DependsOn    []string `json:"depends_on,omitempty"`
	Write        bool     `json:"write"`
}

// ForemanPlan is the structured output of RoleForeman.
type ForemanPlan struct {
	Summary  string           `json:"summary"`
	Subtasks []ForemanSubtask `json:"subtasks"`
}

// SpecialistOutput is the structured handoff emitted by a specialist worker agent.
type SpecialistOutput struct {
	Summary        string   `json:"summary"`
	Artifacts      []string `json:"artifacts,omitempty"`
	BlockingIssues []string `json:"blocking_issues,omitempty"`
	Passed         bool     `json:"passed"`
}

// ForemanHandoff records the state handoff from one completed subtask to downstream tasks.
type ForemanHandoff struct {
	SubtaskID      string    `json:"subtask_id"`
	Title          string    `json:"title"`
	Role           Role      `json:"role"`
	Passed         bool      `json:"passed"`
	Summary        string    `json:"summary"`
	Artifacts      []string  `json:"artifacts,omitempty"`
	BlockingIssues []string  `json:"blocking_issues,omitempty"`
	CompletedAt    time.Time `json:"completed_at"`
}

// ForemanSummary captures the Foreman plan and all specialist handoffs on the Mission.
type ForemanSummary struct {
	Plan          ForemanPlan      `json:"plan"`
	Handoffs      []ForemanHandoff `json:"handoffs"`
	Reassignments int              `json:"reassignments"`
	Passed        bool             `json:"passed"`
}

var defaultForemanSpecialists = []Role{RoleTriage, RoleDev, RoleQAEngineer, RoleSecurity, RoleCritic}

func roleCanWrite(r Role) bool {
	return r == RoleDev || r == RoleFixer || r == RoleQAEngineer
}

// stageForeman runs hierarchical Tech Lead orchestration:
// Foreman decomposes the work order → dispatches subtasks to specialist roles
// (Triage, Coder, QA Engineer, Security, Critic) respecting dependencies & handoffs →
// re-dispatches fixer subtasks on blocking specialist findings → runs harness back-pressure.
func (f *Factory) stageForeman(ctx context.Context, rc *runCtx) (stageOutcome, error) {
	m, p, wo := rc.mission, rc.project, rc.wo

	fc := ForemanConfig{
		Specialists:      defaultForemanSpecialists,
		MaxSubtasks:      8,
		MaxReassignments: 2,
		ParallelReadOnly: true,
	}
	if p.Settings.Foreman != nil {
		if len(p.Settings.Foreman.Specialists) > 0 {
			fc.Specialists = p.Settings.Foreman.Specialists
		}
		if p.Settings.Foreman.MaxSubtasks > 0 {
			fc.MaxSubtasks = p.Settings.Foreman.MaxSubtasks
		}
		if p.Settings.Foreman.MaxReassignments > 0 {
			fc.MaxReassignments = p.Settings.Foreman.MaxReassignments
		}
		fc.ParallelReadOnly = p.Settings.Foreman.ParallelReadOnly
	}

	harness := NewHarness(m.Workspace, m.BaseSHA, p.Settings.Harness, p.Settings.Checks)

	// 1. Foreman / Tech Lead decomposes the spec.
	var planPrompt strings.Builder
	planPrompt.WriteString(missionHeader(p, m, m.Workspace))
	planPrompt.WriteString("Execution mode: foreman\n")
	var specNames []string
	for _, r := range fc.Specialists {
		specNames = append(specNames, string(r))
	}
	fmt.Fprintf(&planPrompt, "Available specialist roles: %s\nMax subtasks: %d\n\n", strings.Join(specNames, ", "), fc.MaxSubtasks)
	planPrompt.WriteString(workOrderBlock(wo))
	if fb := stringOf(rc.state, kFeedback); fb != "" {
		planPrompt.WriteString("\nPrevious gate failure to address:\n" + fb + "\n")
	}

	planRes, err := f.runAgent(ctx, p, m.Workspace, agentTask{Role: RoleForeman, Prompt: planPrompt.String()})
	if planRes != nil {
		f.addUsage(ctx, m.ID, planRes.Usage.InputTokens, planRes.Usage.OutputTokens)
		harness.RecordTokens(planRes.Usage.InputTokens, planRes.Usage.OutputTokens)
	}
	if err != nil {
		return stageOutcome{}, err
	}
	plan, err := decodeOutput[ForemanPlan](planRes)
	if err != nil {
		return stageOutcome{}, err
	}
	if len(plan.Subtasks) == 0 {
		plan.Subtasks = []ForemanSubtask{
			{ID: "t1", Title: "Triage & scope", Role: RoleTriage, Instructions: "Inspect impacted files and risks.", Write: false},
			{ID: "t2", Title: "Implement changes", Role: RoleDev, Instructions: "Implement all acceptance criteria.", DependsOn: []string{"t1"}, Write: true},
			{ID: "t3", Title: "Security review", Role: RoleSecurity, Instructions: "Audit the diff for security issues.", DependsOn: []string{"t2"}, Write: false},
		}
	}
	if len(plan.Subtasks) > fc.MaxSubtasks {
		plan.Subtasks = plan.Subtasks[:fc.MaxSubtasks]
	}

	// Normalize roles and write flags.
	for i := range plan.Subtasks {
		st := &plan.Subtasks[i]
		if st.ID == "" {
			st.ID = fmt.Sprintf("t%d", i+1)
		}
		if !slices.Contains(fc.Specialists, st.Role) {
			st.Role = RoleDev
		}
		if !roleCanWrite(st.Role) {
			st.Write = false
		}
	}

	_ = f.updateMission(ctx, m.ID, func(mm *Mission) error {
		steps := make([]string, 0, len(plan.Subtasks))
		for _, st := range plan.Subtasks {
			steps = append(steps, fmt.Sprintf("[%s] %s: %s", st.Role, st.ID, st.Title))
		}
		mm.Plan = &Plan{Summary: firstNonEmpty(plan.Summary, "Foreman specialist plan"), Steps: steps}
		return nil
	})
	f.emit(EventForemanPlanned, p.ID, wo.ID, m.ID, plan)

	// 2. Execute subtasks respecting DAG dependencies and managing structured handoffs.
	handoffsByID := map[string]ForemanHandoff{}
	var handoffs []ForemanHandoff
	completed := map[string]bool{}
	remaining := append([]ForemanSubtask(nil), plan.Subtasks...)

	formatHandoffs := func(deps []string) string {
		if len(handoffs) == 0 {
			return ""
		}
		var b strings.Builder
		b.WriteString("Upstream specialist handoffs:\n")
		for _, h := range handoffs {
			if len(deps) > 0 && !slices.Contains(deps, h.SubtaskID) {
				continue
			}
			fmt.Fprintf(&b, "- [%s %s] passed=%v: %s\n", h.SubtaskID, h.Role, h.Passed, h.Summary)
			if len(h.Artifacts) > 0 {
				fmt.Fprintf(&b, "  Artifacts: %s\n", strings.Join(h.Artifacts, ", "))
			}
			if len(h.BlockingIssues) > 0 {
				fmt.Fprintf(&b, "  Blocking: %s\n", strings.Join(h.BlockingIssues, "; "))
			}
		}
		return b.String()
	}

	runSpecialist := func(st ForemanSubtask, extraFeedback string) (ForemanHandoff, error) {
		reg, err := harness.Tools(st.Write, p.Settings.ShellAllow)
		if err != nil {
			return ForemanHandoff{}, err
		}
		var sp strings.Builder
		sp.WriteString(missionHeader(p, m, m.Workspace))
		fmt.Fprintf(&sp, "Execution mode: foreman\nSubtask: %s (%s)\nAssigned role: %s\n\n", st.ID, st.Title, st.Role)
		sp.WriteString(workOrderBlock(wo))
		fmt.Fprintf(&sp, "\nForeman instructions:\n%s\n", st.Instructions)
		if ho := formatHandoffs(st.DependsOn); ho != "" {
			sp.WriteString("\n" + ho)
		}
		if extraFeedback != "" {
			sp.WriteString("\nBlocking issues to resolve:\n" + extraFeedback + "\n")
		}
		if !st.Write && m.BaseSHA != "" {
			sp.WriteString("\nCurrent workspace diff:\n" + diffFrom(ctx, m.Workspace, m.BaseSHA, 24<<10) + "\n")
		}

		res, err := f.runAgentWithTools(ctx, p, m.Workspace, reg, agentTask{
			Role:        st.Role,
			Prompt:      sp.String(),
			Write:       st.Write,
			ExtraSystem: fmt.Sprintf("Foreman subtask %s: %s", st.ID, st.Title),
		})
		if res != nil {
			f.addUsage(ctx, m.ID, res.Usage.InputTokens, res.Usage.OutputTokens)
			harness.RecordTokens(res.Usage.InputTokens, res.Usage.OutputTokens)
		}
		if err != nil {
			return ForemanHandoff{}, err
		}

		var ho ForemanHandoff
		ho.SubtaskID = st.ID
		ho.Title = st.Title
		ho.Role = st.Role
		ho.CompletedAt = time.Now().UTC()

		switch st.Role {
		case RoleDev, RoleFixer:
			out, derr := decodeOutput[BuildOutput](res)
			if derr != nil {
				return ForemanHandoff{}, derr
			}
			ho.Summary = out.Summary
			ho.Passed = true
		case RoleCritic:
			out, derr := decodeOutput[CriticOutput](res)
			if derr != nil {
				return ForemanHandoff{}, derr
			}
			ho.Summary = out.Summary
			for _, fd := range out.Findings {
				if fd.Severity == "blocking" {
					ho.BlockingIssues = append(ho.BlockingIssues, fmt.Sprintf("%s:%d %s", fd.File, fd.Line, fd.Message))
				}
			}
			ho.Passed = out.Verdict == "pass" && len(ho.BlockingIssues) == 0
		default:
			out, derr := decodeOutput[SpecialistOutput](res)
			if derr != nil {
				return ForemanHandoff{}, derr
			}
			ho.Summary = out.Summary
			ho.Artifacts = out.Artifacts
			ho.BlockingIssues = out.BlockingIssues
			ho.Passed = out.Passed && len(out.BlockingIssues) == 0
		}
		return ho, nil
	}

	var blockingFindings []string
	for len(remaining) > 0 {
		var ready, next []ForemanSubtask
		for _, st := range remaining {
			depsOK := true
			for _, d := range st.DependsOn {
				if !completed[d] {
					depsOK = false
					break
				}
			}
			if depsOK {
				ready = append(ready, st)
			} else {
				next = append(next, st)
			}
		}
		// Break cyclic/missing dependency safely by running the first remaining task.
		if len(ready) == 0 {
			ready = append(ready, remaining[0])
			next = remaining[1:]
		}
		remaining = next

		// Separate read-only tasks (parallelizable) from write tasks (sequential).
		var roTasks, rwTasks []ForemanSubtask
		for _, st := range ready {
			if st.Write || !fc.ParallelReadOnly {
				rwTasks = append(rwTasks, st)
			} else {
				roTasks = append(roTasks, st)
			}
		}

		if len(roTasks) > 0 {
			var (
				wg       sync.WaitGroup
				mu       sync.Mutex
				firstErr error
				batch    = make([]ForemanHandoff, len(roTasks))
			)
			for i, st := range roTasks {
				wg.Add(1)
				go func(idx int, task ForemanSubtask) {
					defer wg.Done()
					ho, err := runSpecialist(task, "")
					mu.Lock()
					defer mu.Unlock()
					if err != nil && firstErr == nil {
						firstErr = err
						return
					}
					batch[idx] = ho
				}(i, st)
			}
			wg.Wait()
			if firstErr != nil {
				return stageOutcome{}, firstErr
			}
			for _, ho := range batch {
				completed[ho.SubtaskID] = true
				handoffsByID[ho.SubtaskID] = ho
				handoffs = append(handoffs, ho)
				f.emit(EventForemanHandoff, p.ID, wo.ID, m.ID, ho)
				if !ho.Passed {
					blockingFindings = append(blockingFindings, ho.BlockingIssues...)
					if len(ho.BlockingIssues) == 0 && ho.Summary != "" {
						blockingFindings = append(blockingFindings, ho.Summary)
					}
				}
			}
		}

		for _, st := range rwTasks {
			ho, err := runSpecialist(st, "")
			if err != nil {
				return stageOutcome{}, err
			}
			completed[ho.SubtaskID] = true
			handoffsByID[ho.SubtaskID] = ho
			handoffs = append(handoffs, ho)
			f.emit(EventForemanHandoff, p.ID, wo.ID, m.ID, ho)
			if !ho.Passed {
				blockingFindings = append(blockingFindings, ho.BlockingIssues...)
			}
		}
	}

	// 3. Re-dispatch fixer + back-pressure checks if specialists or checks reported blocking issues.
	reassignments := 0
	evalStart := time.Now()
	verdict := harness.Evaluate(ctx, 1, "foreman initial pass", harness.TokensUsed(), time.Since(evalStart))
	f.emit(EventHarnessIteration, p.ID, wo.ID, m.ID, verdict.Iteration)

	allPassed := len(blockingFindings) == 0 && verdict.Iteration.Passed
	lastFeedback := strings.TrimSpace(strings.Join(blockingFindings, "\n") + "\n" + verdict.Feedback)

	for !allPassed && reassignments < fc.MaxReassignments {
		reassignments++
		fixTask := ForemanSubtask{
			ID:           fmt.Sprintf("fix-%d", reassignments),
			Title:        fmt.Sprintf("Foreman fix reassignment %d", reassignments),
			Role:         RoleFixer,
			Instructions: "Resolve every blocking finding and back-pressure check failure listed below.",
			Write:        true,
		}
		ho, err := runSpecialist(fixTask, lastFeedback)
		if err != nil {
			return stageOutcome{}, err
		}
		handoffs = append(handoffs, ho)
		f.emit(EventForemanHandoff, p.ID, wo.ID, m.ID, ho)

		verdict = harness.Evaluate(ctx, reassignments+1, ho.Summary, harness.TokensUsed(), time.Since(evalStart))
		f.emit(EventHarnessIteration, p.ID, wo.ID, m.ID, verdict.Iteration)
		if verdict.Iteration.Passed {
			allPassed = true
			lastFeedback = ""
			break
		}
		lastFeedback = verdict.Feedback
	}

	commitMsg := fmt.Sprintf("%s: %s\n\nForeman orchestrated %d specialist handoff(s) (%d reassignment(s)).\n\nFactory-Work-Order: %s\nFactory-Mission: %s\nFactory-Role: foreman",
		wo.Key, wo.Title, len(handoffs), reassignments, wo.Key, m.Key)
	head, changed, err := commitAll(ctx, m.Workspace, commitMsg)
	if err != nil {
		return stageOutcome{}, fmt.Errorf("commit: %w", err)
	}

	summary := &ForemanSummary{
		Plan:          plan,
		Handoffs:      handoffs,
		Reassignments: reassignments,
		Passed:        allPassed,
	}
	stopReason := "foreman_passed"
	if !allPassed {
		stopReason = "foreman_blocking_issues"
	}
	report := harness.Report(ctx, ModeForeman, allPassed, stopReason)
	diffStats := report.DiffStats
	if err := f.updateMission(ctx, m.ID, func(mm *Mission) error {
		mm.HeadSHA = head
		mm.ForemanSummary = summary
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
			summary:  "foreman pipeline produced no workspace changes",
			feedback: firstNonEmpty(lastFeedback, "Specialist workers must apply changes to satisfy the work order."),
		}, nil
	}
	if !allPassed {
		return stageOutcome{
			passed:   false,
			summary:  fmt.Sprintf("foreman pipeline finished with unresolved findings after %d reassignment(s)", reassignments),
			feedback: lastFeedback,
		}, nil
	}
	return stageOutcome{
		passed:  true,
		summary: fmt.Sprintf("foreman completed %d handoff(s) (%d reassignment(s)) at %s", len(handoffs), reassignments, short(head)),
	}, nil
}

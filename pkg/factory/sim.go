package factory

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/gateway"
)

// Simulated mode. SimLLM is a scripted core.ToolLLM that plays every role so
// the whole mission loop (plan, implement, validate, critic, qa, merge) runs
// without an API key. It is routed through a private pkg/gateway provider
// named "simulated", so model calls look like any other gateway call.
//
// What each role does:
//   - sa: lists the workspace, then returns a plan naming factory/<KEY>.md;
//   - dev / fixer: writes factory/<KEY>.md with the work order's title,
//     description and criteria (and the build attempt), then reports;
//   - acceptance: reads that file and marks each criterion delivered when its
//     text is in the file (so the check is real);
//   - critic: passes, with one advisory finding.
//
// Labels on the work order steer the script, for demos and tests:
//   - sim:critic-blocking — the critic blocks the first build attempt;
//   - sim:validator-fail  — the validator always fails;
//   - sim:no-change       — the builder changes nothing (no new commit);
//   - sim:bad-output      — the critic answers without its JSON result (a
//     stage error: "not tested", retried, then the mission is blocked).
//
// The QA gate is never simulated: checks are the project's real commands.
const (
	SimProvider = "simulated"
	SimModel    = "scripted-v1"
)

// SimLLM is the scripted model.
type SimLLM struct {
	calls atomic.Int64
}

// Calls returns how many model calls were made.
func (s *SimLLM) Calls() int64 { return s.calls.Load() }

// newSimGateway returns a gateway with only the simulated provider, and the
// routed model to use.
func newSimGateway(sim *SimLLM) (*gateway.Gateway, core.LLM) {
	gw := gateway.New(gateway.Config{Providers: []gateway.ProviderConfig{{
		Name:          SimProvider,
		Factory:       func(model, apiKey string) core.LLM { return sim },
		DefaultModels: map[string]string{"default": SimModel},
	}}})
	return gw, gw.Model(SimProvider + "/" + SimModel)
}

var (
	reRole      = regexp.MustCompile(`(?m)^Factory role: (\S+)`)
	reWorkOrder = regexp.MustCompile(`(?m)^Work order: (\S+)`)
	reAttempt   = regexp.MustCompile(`(?m)^Build attempt: (\d+)`)
	reLabels    = regexp.MustCompile(`(?m)^Labels: (.*)$`)
)

type simFacts struct {
	role     Role
	key      string
	attempt  int
	labels   []string
	title    string
	desc     string
	criteria []string
}

func parseSimFacts(req core.ModelRequest) simFacts {
	var f simFacts
	if m := reRole.FindStringSubmatch(req.System); m != nil {
		f.role = Role(m[1])
	}
	var prompt string
	for _, msg := range req.Messages {
		if msg.Role == core.RoleUser {
			prompt = msg.Content
			break
		}
	}
	if m := reWorkOrder.FindStringSubmatch(prompt); m != nil {
		f.key = m[1]
	}
	f.attempt = 1
	if m := reAttempt.FindStringSubmatch(prompt); m != nil {
		f.attempt, _ = strconv.Atoi(m[1])
	}
	if m := reLabels.FindStringSubmatch(prompt); m != nil {
		for _, l := range strings.Split(m[1], ",") {
			if l = strings.TrimSpace(l); l != "" {
				f.labels = append(f.labels, l)
			}
		}
	}
	if i := strings.Index(prompt, "<work_order_text>"); i >= 0 {
		text := prompt[i:]
		if j := strings.Index(text, "</work_order_text>"); j >= 0 {
			text = text[:j]
		}
		for _, line := range strings.Split(text, "\n") {
			if t, ok := strings.CutPrefix(line, "Title: "); ok {
				f.title = t
			}
		}
		if _, after, ok := strings.Cut(text, "Description:\n"); ok {
			f.desc, _, _ = strings.Cut(after, "\n\nAcceptance criteria:")
			f.desc = strings.TrimSpace(f.desc)
		}
		if _, after, ok := strings.Cut(text, "Acceptance criteria:\n"); ok {
			for _, line := range strings.Split(after, "\n") {
				line = strings.TrimSpace(line)
				if dot := strings.Index(line, ". "); dot > 0 && dot < 4 {
					f.criteria = append(f.criteria, line[dot+2:])
				}
			}
		}
	}
	return f
}

func (f simFacts) has(label string) bool { return slices.Contains(f.labels, label) }

func (f simFacts) file() string { return "factory/" + f.key + ".md" }

// GenerateWithTools implements core.ToolLLM.
func (s *SimLLM) GenerateWithTools(ctx context.Context, req core.ModelRequest) (*core.ModelResponse, error) {
	s.calls.Add(1)
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	facts := parseSimFacts(req)
	var toolResults []string
	for _, m := range req.Messages {
		if m.Role == core.RoleTool {
			toolResults = append(toolResults, m.Content)
		}
	}
	step := len(toolResults)
	var resp *core.ModelResponse
	switch facts.role {
	case RoleSA:
		if step == 0 {
			resp = simCall("list_directory", map[string]any{"path": "."})
		} else {
			steps := []string{"Add " + facts.file() + " describing the change"}
			for _, c := range facts.criteria {
				steps = append(steps, "Cover: "+c)
			}
			resp = simJSON(PlanOutput{
				Summary: fmt.Sprintf("Implement %s (%s) as one small change.", facts.key, facts.title),
				Steps:   steps, Files: []string{facts.file()},
			})
		}
	case RoleDev, RoleFixer:
		switch {
		case step == 0 && !facts.has("sim:no-change"):
			var b strings.Builder
			fmt.Fprintf(&b, "# %s: %s\n\n%s\n\n## Acceptance criteria\n\n", facts.key, facts.title, facts.desc)
			for _, c := range facts.criteria {
				fmt.Fprintf(&b, "- [x] %s\n", c)
			}
			fmt.Fprintf(&b, "\n_Built by the %s agent, build attempt %d._\n", facts.role, facts.attempt)
			resp = simCall("write_file", map[string]any{"path": facts.file(), "content": b.String()})
		default:
			resp = simJSON(BuildOutput{Summary: fmt.Sprintf("Wrote %s (build attempt %d).", facts.file(), facts.attempt)})
		}
	case RoleAcceptance:
		if step == 0 {
			resp = simCall("read_file", map[string]any{"path": facts.file()})
		} else {
			content := toolResults[0]
			out := ValidationOutput{Verdict: "pass"}
			for _, c := range facts.criteria {
				cr := CriterionResult{Criterion: c, Verdict: "delivered", Evidence: facts.file()}
				if !strings.Contains(content, c) {
					cr.Verdict, cr.Evidence = "missing", "not found in "+facts.file()
					out.Verdict = "fail"
				}
				out.Criteria = append(out.Criteria, cr)
			}
			if facts.has("sim:validator-fail") {
				out.Verdict = "fail"
				out.Criteria = append(out.Criteria, CriterionResult{Criterion: "(simulated)", Verdict: "wrong", Evidence: "label sim:validator-fail"})
			}
			out.Summary = fmt.Sprintf("%d criteria checked against the workspace: %s.", len(out.Criteria), out.Verdict)
			resp = simJSON(out)
		}
	case RoleCritic:
		if facts.has("sim:bad-output") {
			resp = &core.ModelResponse{Text: "Looks fine to me!", FinishReason: "stop"}
			break
		}
		out := CriticOutput{Verdict: "pass", Findings: []Finding{{Severity: "advisory", File: facts.file(), Line: 1, Message: "Consider linking the work order from the README."}}}
		if facts.has("sim:critic-blocking") && facts.attempt == 1 {
			out.Verdict = "fail"
			out.Findings = append(out.Findings, Finding{Severity: "blocking", File: facts.file(), Line: 1, Message: "The first attempt is missing a heading the standard requires (simulated)."})
		}
		out.Summary = fmt.Sprintf("%d finding(s); verdict %s.", len(out.Findings), out.Verdict)
		resp = simJSON(out)
	case RoleLoop:
		switch {
		case step == 0 && !facts.has("sim:no-change"):
			var b strings.Builder
			fmt.Fprintf(&b, "# %s: %s\n\n%s\n\n## Acceptance criteria\n\n", facts.key, facts.title, facts.desc)
			for _, c := range facts.criteria {
				fmt.Fprintf(&b, "- [x] %s\n", c)
			}
			fmt.Fprintf(&b, "\n_Built by agentic loop (attempt %d)._\n", facts.attempt)
			resp = simCall("write_file", map[string]any{"path": facts.file(), "content": b.String()})
		case step == 1 && !facts.has("sim:no-change"):
			resp = simCall("harness_note_write", map[string]any{"note": "Wrote " + facts.file() + " and ready for back-pressure checks"})
		default:
			resp = simJSON(LoopOutput{
				Summary: fmt.Sprintf("Agentic loop updated %s.", facts.file()),
				Done:    true,
				Note:    "Verified criteria in " + facts.file(),
			})
		}
	case RoleSwarmPeer:
		hasWrite := false
		for _, t := range req.Tools {
			if t.Name == "write_file" {
				hasWrite = true
				break
			}
		}
		isExplorer := strings.Contains(req.System, "specialist role: explorer")
		isArchitect := strings.Contains(req.System, "specialist role: architect")
		switch {
		case step == 0 && isExplorer:
			if facts.has("sim:swarm-spawn") {
				resp = simCall("spawn_peer", map[string]any{"role": "security_scout", "objective": "Check security edge cases", "write": false})
			} else {
				resp = simCall("board_post", map[string]any{"kind": "finding", "content": "Explored workspace for " + facts.key})
			}
		case step == 0 && isArchitect:
			resp = simCall("propose_approach", map[string]any{"summary": "Implement " + facts.key + " in " + facts.file()})
		case step == 0 && hasWrite && !facts.has("sim:no-change"):
			var b strings.Builder
			fmt.Fprintf(&b, "# %s: %s\n\n%s\n\n## Acceptance criteria\n\n", facts.key, facts.title, facts.desc)
			for _, c := range facts.criteria {
				fmt.Fprintf(&b, "- [x] %s\n", c)
			}
			fmt.Fprintf(&b, "\n_Built by agent swarm._\n")
			resp = simCall("write_file", map[string]any{"path": facts.file(), "content": b.String()})
		case step == 1 && hasWrite:
			resp = simCall("vote_proposal", map[string]any{"decision": "approve"})
		default:
			resp = simJSON(SwarmPeerOutput{
				Summary:         fmt.Sprintf("Swarm peer completed contribution for %s.", facts.key),
				Vote:            "approve",
				ReadyToConverge: true,
			})
		}
	case RoleForeman:
		if step == 0 {
			resp = simCall("list_directory", map[string]any{"path": "."})
		} else {
			resp = simJSON(ForemanPlan{
				Summary: fmt.Sprintf("Foreman decomposed %s into triage, dev, qa_engineer, and security.", facts.key),
				Subtasks: []ForemanSubtask{
					{ID: "t1", Title: "Triage scope", Role: RoleTriage, Instructions: "Analyze impacted files and edge cases.", Write: false},
					{ID: "t2", Title: "Implement work order", Role: RoleDev, Instructions: "Implement all acceptance criteria in " + facts.file(), DependsOn: []string{"t1"}, Write: true},
					{ID: "t3", Title: "QA verification", Role: RoleQAEngineer, Instructions: "Verify tests and criteria.", DependsOn: []string{"t2"}, Write: true},
					{ID: "t4", Title: "Security review", Role: RoleSecurity, Instructions: "Audit changes for security issues.", DependsOn: []string{"t2"}, Write: false},
				},
			})
		}
	case RoleTriage:
		resp = simJSON(SpecialistOutput{
			Summary:   fmt.Sprintf("Triaged %s: target file is %s.", facts.key, facts.file()),
			Artifacts: []string{facts.file()},
			Passed:    true,
		})
	case RoleQAEngineer:
		resp = simJSON(SpecialistOutput{
			Summary:   fmt.Sprintf("QA specialist verified %s criteria.", facts.key),
			Artifacts: []string{facts.file()},
			Passed:    true,
		})
	case RoleSecurity:
		if facts.has("sim:security-blocking") && step == 0 {
			resp = simJSON(SpecialistOutput{
				Summary:        "Security audit found one blocking issue (simulated).",
				BlockingIssues: []string{"missing input validation (simulated)"},
				Passed:         false,
			})
		} else {
			resp = simJSON(SpecialistOutput{
				Summary: "Security audit passed with no blocking findings.",
				Passed:  true,
			})
		}
	case RoleMeta:
		resp = simJSON(map[string]any{
			"summary": "Analyzed factory telemetry and generated optimization proposals.",
			"proposals": []map[string]any{
				{
					"kind":          string(OptPromptUpdate),
					"title":         "Add pre-commit self-check guidance to dev role",
					"rationale":     "Reduces QA retry cycles by reminding dev agents to verify acceptance criteria before finishing.",
					"target_role":   string(RoleDev),
					"prompt_append": "Before finishing, verify each acceptance criterion and run all allowed checks.",
				},
			},
		})
	default:
		resp = &core.ModelResponse{Text: `{"summary":"simulated model: unknown role"}`, FinishReason: "stop"}
	}
	resp.Model, resp.Provider = SimModel, SimProvider
	in := 0
	for _, m := range req.Messages {
		in += len(m.Content)
	}
	resp.Usage = core.Usage{InputTokens: (in + len(req.System)) / 4, OutputTokens: (len(resp.Text) + 40) / 4}
	resp.Usage.TotalTokens = resp.Usage.InputTokens + resp.Usage.OutputTokens
	return resp, nil
}

var simCallSeq atomic.Int64

func simCall(name string, args map[string]any) *core.ModelResponse {
	raw, _ := json.Marshal(args)
	id := fmt.Sprintf("sim_call_%d", simCallSeq.Add(1))
	return &core.ModelResponse{ToolCalls: []core.ToolCall{{ID: id, Name: name, Arguments: raw}}, FinishReason: "tool_calls"}
}

func simJSON(v any) *core.ModelResponse {
	raw, _ := json.Marshal(v)
	return &core.ModelResponse{Text: string(raw), FinishReason: "stop"}
}

// Generate implements core.LLM.
func (s *SimLLM) Generate(ctx context.Context, prompt string, _ ...core.Option) (string, error) {
	return s.GenerateChat(ctx, []core.Message{{Role: core.RoleUser, Content: prompt}})
}

// GenerateChat implements core.LLM.
func (s *SimLLM) GenerateChat(ctx context.Context, messages []core.Message, _ ...core.Option) (string, error) {
	req := core.ModelRequest{}
	for _, m := range messages {
		if m.Role == core.RoleSystem {
			req.System = m.Content
			continue
		}
		req.Messages = append(req.Messages, core.ChatMessage{Role: m.Role, Content: m.Content})
	}
	resp, err := s.GenerateWithTools(ctx, req)
	if err != nil {
		return "", err
	}
	return resp.Text, nil
}

// Stream implements core.LLM.
func (s *SimLLM) Stream(ctx context.Context, prompt string, opts ...core.Option) (<-chan string, error) {
	return s.StreamChat(ctx, []core.Message{{Role: core.RoleUser, Content: prompt}}, opts...)
}

// StreamChat implements core.LLM.
func (s *SimLLM) StreamChat(ctx context.Context, messages []core.Message, opts ...core.Option) (<-chan string, error) {
	text, err := s.GenerateChat(ctx, messages, opts...)
	if err != nil {
		return nil, err
	}
	ch := make(chan string, 1)
	ch <- text
	close(ch)
	return ch, nil
}

package gate

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"time"
)

// Command is one toolchain command, run directly (no shell) in the worktree.
type Command struct {
	Name string   `json:"name"`
	Argv []string `json:"argv"`
	// FailOnOutput fails when the command prints anything (gofmt -l).
	FailOnOutput bool          `json:"fail_on_output,omitempty"`
	Timeout      time.Duration `json:"timeout,omitempty"`
}

// expand fills {base_sha} and {head_sha}.
func (c Command) expand(cs ChangeSet) []string {
	out := make([]string, len(c.Argv))
	r := strings.NewReplacer("{base_sha}", cs.BaseSHA, "{head_sha}", cs.HeadSHA)
	for i, a := range c.Argv {
		out[i] = r.Replace(a)
	}
	return out
}

// CommandStep runs commands and fails when any does. A command that cannot
// run or times out is an Error.
type CommandStep struct {
	StepID   string
	StepMode Mode
	Commands []Command
	// MaxDetail caps each command's captured output in the detail (4000).
	MaxDetail int
}

// ID implements GateStep.
func (s *CommandStep) ID() string { return s.StepID }

// Mode implements GateStep.
func (s *CommandStep) Mode() Mode {
	if s.StepMode == "" {
		return Enforce
	}
	return s.StepMode
}

// DigestInputs implements Digester.
func (s *CommandStep) DigestInputs(cs ChangeSet) any {
	var argv [][]string
	for _, c := range s.Commands {
		argv = append(argv, c.expand(cs))
	}
	return argv
}

// Run implements GateStep.
func (s *CommandStep) Run(ctx context.Context, cs ChangeSet, box *Box) StepOutcome {
	if len(s.Commands) == 0 {
		return StepOutcome{Outcome: Skipped, Detail: "no commands in the profile"}
	}
	maxDetail := s.MaxDetail
	if maxDetail <= 0 {
		maxDetail = 4000
	}
	out := StepOutcome{Outcome: Pass}
	var failed []string
	for _, c := range s.Commands {
		argv := c.expand(cs)
		ch := Check{Name: c.Name, Reproduce: strings.Join(argv, " ")}
		res, err := box.Exec(ctx, argv, c.Timeout)
		switch {
		case err != nil:
			ch.Result, ch.Detail = Error, err.Error()
			out.Checks = append(out.Checks, ch)
			out.Outcome, out.Detail = Error, fmt.Sprintf("%s could not run: %v", c.Name, err)
			return out
		case res.TimedOut:
			ch.Result, ch.Detail = Error, "timed out"
			out.Checks = append(out.Checks, ch)
			out.Outcome, out.Detail = Error, c.Name+" timed out"
			return out
		}
		text := strings.TrimSpace(string(res.Stdout) + "\n" + string(res.Stderr))
		pass := res.ExitCode == 0 && !(c.FailOnOutput && strings.TrimSpace(string(res.Stdout)) != "")
		ch.Result, ch.Detail = Pass, fmt.Sprintf("exit %d", res.ExitCode)
		if !pass {
			ch.Result = Fail
			if text != "" {
				ch.Detail += ": " + tail(text, maxDetail)
			}
			failed = append(failed, c.Name)
		}
		out.Checks = append(out.Checks, ch)
	}
	if len(failed) > 0 {
		out.Outcome, out.Detail = Fail, "failed: "+strings.Join(failed, ", ")
		out.Reproduce = out.Checks[slices.IndexFunc(out.Checks, func(c Check) bool { return c.Result == Fail })].Reproduce
	}
	return out
}

func tail(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return "…" + s[len(s)-n:]
}

/* ───────────────────────── e2e ───────────────────────── */

// Replayer replays recorded end-to-end tests against a cache, with no model
// call (strict-cache replay).
type Replayer interface {
	Replay(ctx context.Context, cs ChangeSet, box *Box) StepOutcome
}

// E2EStep is the hook for the e2e stage. With no Replayer it is Skipped.
type E2EStep struct {
	StepMode Mode
	Replayer Replayer
}

// ID implements GateStep.
func (s *E2EStep) ID() string { return "e2e" }

// Mode implements GateStep.
func (s *E2EStep) Mode() Mode {
	if s.StepMode == "" {
		return Enforce
	}
	return s.StepMode
}

// Run implements GateStep.
func (s *E2EStep) Run(ctx context.Context, cs ChangeSet, box *Box) StepOutcome {
	if s.Replayer == nil {
		return StepOutcome{Outcome: Skipped, Detail: "no e2e replay is configured"}
	}
	return s.Replayer.Replay(ctx, cs, box)
}

// CommandReplayer replays by running commands (e.g. "npx playwright test
// --grep @gate" against a replay cache baked into the image).
type CommandReplayer struct{ Commands []Command }

// Replay implements Replayer.
func (r *CommandReplayer) Replay(ctx context.Context, cs ChangeSet, box *Box) StepOutcome {
	return (&CommandStep{StepID: "e2e", Commands: r.Commands}).Run(ctx, cs, box)
}

/* ───────────────────────── toolchain profiles ───────────────────────── */

// ToolchainProfile is one toolchain's commands: the setup step (the only
// time registries are reachable), the static and unit stages, the bites
// configuration and the e2e replay.
type ToolchainProfile struct {
	Name   string    `json:"name"`
	Image  string    `json:"image,omitempty"`
	Setup  []Command `json:"setup,omitempty"`
	Static []Command `json:"static"`
	Unit   []Command `json:"unit"`
	// Bites configures mutation testing (nil: no bites stage).
	Bites *BitesStep `json:"bites,omitempty"`
	E2E   []Command  `json:"e2e,omitempty"`
	// EgressProfile is the session profile for this toolchain ("build_go").
	EgressProfile string `json:"egress_profile,omitempty"`
}

// GoProfile is the profile for Go modules.
func GoProfile() ToolchainProfile {
	return ToolchainProfile{
		Name:          "go",
		Setup:         []Command{{Name: "deps", Argv: []string{"go", "mod", "download"}}},
		Static:        []Command{{Name: "format", Argv: []string{"gofmt", "-l", "."}, FailOnOutput: true}, {Name: "vet", Argv: []string{"go", "vet", "./..."}}},
		Unit:          []Command{{Name: "tests", Argv: []string{"go", "test", "-count=1", "./..."}}},
		Bites:         &BitesStep{},
		EgressProfile: "build_go",
	}
}

// NodeProfile is the profile for Node projects using npm.
func NodeProfile() ToolchainProfile {
	return ToolchainProfile{
		Name:          "node",
		Setup:         []Command{{Name: "deps", Argv: []string{"npm", "ci", "--ignore-scripts"}}},
		Static:        []Command{{Name: "lint", Argv: []string{"npm", "run", "--if-present", "lint"}}, {Name: "types", Argv: []string{"npm", "run", "--if-present", "typecheck"}}},
		Unit:          []Command{{Name: "tests", Argv: []string{"npm", "test"}}},
		EgressProfile: "build",
	}
}

// PythonProfile is the profile for Python projects.
func PythonProfile() ToolchainProfile {
	return ToolchainProfile{
		Name:          "python",
		Setup:         []Command{{Name: "deps", Argv: []string{"pip", "install", "--no-input", "-r", "requirements.txt"}}},
		Static:        []Command{{Name: "lint", Argv: []string{"ruff", "check", "."}}},
		Unit:          []Command{{Name: "tests", Argv: []string{"python", "-m", "pytest", "-q"}}},
		EgressProfile: "build",
	}
}

// Profiles returns the built-in profiles by name.
func Profiles() map[string]ToolchainProfile {
	return map[string]ToolchainProfile{"go": GoProfile(), "node": NodeProfile(), "python": PythonProfile()}
}

// Steps returns the profile's gate steps in order: static, unit, bites (when
// configured), e2e.
func (p ToolchainProfile) Steps(replayer Replayer) []GateStep {
	steps := []GateStep{
		&CommandStep{StepID: "static", Commands: p.Static},
		&CommandStep{StepID: "unit", Commands: p.Unit},
	}
	if p.Bites != nil {
		b := *p.Bites
		steps = append(steps, &b)
	}
	if replayer == nil && len(p.E2E) > 0 {
		replayer = &CommandReplayer{Commands: p.E2E}
	}
	steps = append(steps, &E2EStep{Replayer: replayer})
	return steps
}

// RulesHash hashes the profile's step configuration.
func (p ToolchainProfile) RulesHash() string {
	h, _ := HashRules(p)
	return h
}

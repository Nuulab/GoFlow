package gate

import (
	"context"
	"fmt"
	"go/parser"
	"go/scanner"
	"go/token"
	"path"
	"slices"
	"strings"
	"time"
)

// BitesStep is the bites stage: mutation testing of the added and changed
// lines. For each changed line of a non-test .go file it swaps one operator
// at a time (== and !=, < and >=, > and <=, && and ||, + and -, * and /,
// true and false, += and -=, ++ and --), runs the package's tests and counts
// the mutant killed when they fail. Mutants that do not compile are not
// counted. A changed line whose every counted mutant survived is a surviving
// line; the stage fails when there is one and the survival rate is above
// MaxSurvivalRate (0: any surviving line fails).
//
// It is bounded: at most MaxMutants mutants (spread across lines), each test
// run under MutantTimeout, and the file is always restored.
type BitesStep struct {
	StepMode Mode `json:"mode,omitempty"`
	// TestCommand runs one package's tests; "{dir}" is the package directory
	// relative to the worktree ("go test -count=1 ./{dir}" by default).
	TestCommand []string `json:"test_command,omitempty"`
	// MaxMutants caps the mutants per run (30).
	MaxMutants int `json:"max_mutants,omitempty"`
	// MutantTimeout bounds each test run (2m).
	MutantTimeout time.Duration `json:"mutant_timeout,omitempty"`
	// MaxSurvivalRate tolerated (0..1).
	MaxSurvivalRate float64 `json:"max_survival_rate,omitempty"`
}

// ID implements GateStep.
func (b *BitesStep) ID() string { return "bites" }

// Mode implements GateStep.
func (b *BitesStep) Mode() Mode {
	if b.StepMode == "" {
		return Enforce
	}
	return b.StepMode
}

// DigestInputs implements Digester.
func (b *BitesStep) DigestInputs(cs ChangeSet) any {
	return map[string]any{"test": b.testCommand("{dir}"), "max_mutants": b.maxMutants(), "max_survival_rate": b.MaxSurvivalRate}
}

func (b *BitesStep) maxMutants() int {
	if b.MaxMutants <= 0 {
		return 30
	}
	return b.MaxMutants
}

func (b *BitesStep) testCommand(dir string) []string {
	cmd := b.TestCommand
	if len(cmd) == 0 {
		cmd = []string{"go", "test", "-count=1", "./{dir}"}
	}
	out := make([]string, len(cmd))
	for i, a := range cmd {
		out[i] = strings.ReplaceAll(a, "{dir}", dir)
	}
	if dir == "." {
		for i, a := range out {
			out[i] = strings.ReplaceAll(a, "./.", ".")
		}
	}
	return out
}

// Mutant is one operator swap.
type Mutant struct {
	File    string `json:"file"`
	Line    int    `json:"line"`
	Col     int    `json:"col"`
	From    string `json:"from"`
	To      string `json:"to"`
	Status  string `json:"status"` // killed, survived, invalid, timeout
	offset  int
	pkgDir  string
	content []byte
}

// BitesReport is the stage's evidence.
type BitesReport struct {
	Mutants        int      `json:"mutants"` // counted (killed + survived)
	Killed         int      `json:"killed"`
	Survived       int      `json:"survived"`
	Invalid        int      `json:"invalid"`
	SurvivalRate   float64  `json:"survival_rate"`
	LinesMutated   int      `json:"lines_mutated"`
	SurvivingLines []string `json:"surviving_lines,omitempty"` // file:line
	Truncated      bool     `json:"truncated,omitempty"`
	Results        []Mutant `json:"results"`
}

var swaps = map[token.Token]string{
	token.EQL: "!=", token.NEQ: "==", token.LSS: ">=", token.GTR: "<=", token.LEQ: ">", token.GEQ: "<",
	token.LAND: "||", token.LOR: "&&", token.ADD: "-", token.SUB: "+", token.MUL: "/", token.QUO: "*",
	token.ADD_ASSIGN: "-=", token.SUB_ASSIGN: "+=", token.INC: "--", token.DEC: "++",
}

// Run implements GateStep.
func (b *BitesStep) Run(ctx context.Context, cs ChangeSet, box *Box) StepOutcome {
	byLine := map[string][]*Mutant{}
	var order []string
	dirs := map[string]bool{}
	for _, f := range cs.Files {
		if f.Status == "D" || !strings.HasSuffix(f.Path, ".go") || strings.HasSuffix(f.Path, "_test.go") || len(f.Added) == 0 {
			continue
		}
		src, err := box.ReadFile(ctx, f.Path)
		if err != nil {
			return StepOutcome{Outcome: Error, Detail: fmt.Sprintf("read %s: %v", f.Path, err)}
		}
		for _, m := range mutantsFor(f.Path, src, f.Added) {
			key := fmt.Sprintf("%s:%d", m.File, m.Line)
			if _, ok := byLine[key]; !ok {
				order = append(order, key)
			}
			byLine[key] = append(byLine[key], m)
			dirs[m.pkgDir] = true
		}
	}
	if len(order) == 0 {
		return StepOutcome{Outcome: Skipped, Detail: "no changed Go lines with a mutable operator"}
	}
	// Baseline: the tests must pass before anything is mutated.
	for _, d := range sortedSet(dirs) {
		res, err := box.Exec(ctx, b.testCommand(d), b.timeout())
		if err != nil {
			return StepOutcome{Outcome: Error, Detail: fmt.Sprintf("baseline tests for %s could not run: %v", d, err)}
		}
		if res.TimedOut || res.ExitCode != 0 {
			return StepOutcome{Outcome: Error, Detail: fmt.Sprintf("baseline tests for %s fail, so mutants cannot be judged: %s", d,
				tail(strings.TrimSpace(string(res.Stdout)+"\n"+string(res.Stderr)), 1500))}
		}
	}
	// Spread the budget across lines: one mutant per line per round.
	var picked []*Mutant
	truncated := false
	for round := 0; ; round++ {
		added := false
		for _, k := range order {
			if round < len(byLine[k]) {
				if len(picked) >= b.maxMutants() {
					truncated = true
					break
				}
				picked = append(picked, byLine[k][round])
				added = true
			}
		}
		if !added || truncated {
			break
		}
	}
	rep := BitesReport{Truncated: truncated}
	for _, m := range picked {
		if err := ctx.Err(); err != nil {
			return StepOutcome{Outcome: Error, Detail: "bites stopped: " + err.Error(), Data: rep}
		}
		status, err := b.runMutant(ctx, box, m)
		if err != nil {
			return StepOutcome{Outcome: Error, Detail: err.Error(), Data: rep}
		}
		m.Status = status
		rep.Results = append(rep.Results, *m)
	}
	lines := map[string][2]int{} // killed, counted
	for _, m := range rep.Results {
		key := fmt.Sprintf("%s:%d", m.File, m.Line)
		c := lines[key]
		switch m.Status {
		case "killed", "timeout":
			rep.Killed++
			c[0]++
			c[1]++
		case "survived":
			rep.Survived++
			c[1]++
		case "invalid":
			rep.Invalid++
		}
		lines[key] = c
	}
	rep.Mutants = rep.Killed + rep.Survived
	for _, k := range order {
		c, ok := lines[k]
		if !ok || c[1] == 0 {
			continue
		}
		rep.LinesMutated++
		if c[0] == 0 {
			rep.SurvivingLines = append(rep.SurvivingLines, k)
		}
	}
	if rep.Mutants > 0 {
		rep.SurvivalRate = float64(rep.Survived) / float64(rep.Mutants)
	}
	out := StepOutcome{Outcome: Pass, Data: rep,
		Detail: fmt.Sprintf("%d mutants on %d lines: %d killed, %d survived (%.0f%% survival), %d did not compile",
			rep.Mutants, rep.LinesMutated, rep.Killed, rep.Survived, 100*rep.SurvivalRate, rep.Invalid)}
	if rep.Mutants == 0 {
		out.Outcome, out.Detail = Skipped, "no mutant compiled; "+out.Detail
		return out
	}
	if len(rep.SurvivingLines) > 0 && rep.SurvivalRate > b.MaxSurvivalRate {
		out.Outcome = Fail
		var surv []string
		for _, m := range rep.Results {
			if m.Status == "survived" && len(surv) < 20 {
				surv = append(surv, fmt.Sprintf("%s:%d:%d `%s` → `%s` survived", m.File, m.Line, m.Col, m.From, m.To))
			}
		}
		out.Detail += "\nchanged lines with no killed mutant: " + strings.Join(rep.SurvivingLines, ", ") + "\n" + strings.Join(surv, "\n")
		out.Reproduce = strings.Join(b.testCommand(picked[0].pkgDir), " ")
	}
	return out
}

func (b *BitesStep) timeout() time.Duration {
	if b.MutantTimeout <= 0 {
		return 2 * time.Minute
	}
	return b.MutantTimeout
}

// runMutant writes the mutant, runs the tests and always restores the file.
func (b *BitesStep) runMutant(ctx context.Context, box *Box, m *Mutant) (status string, err error) {
	mutated := make([]byte, 0, len(m.content)+2)
	mutated = append(mutated, m.content[:m.offset]...)
	mutated = append(mutated, m.To...)
	mutated = append(mutated, m.content[m.offset+len(m.From):]...)
	if _, perr := parser.ParseFile(token.NewFileSet(), m.File, mutated, parser.SkipObjectResolution); perr != nil {
		return "invalid", nil
	}
	if err := box.WriteFile(ctx, m.File, mutated); err != nil {
		return "", fmt.Errorf("write mutant %s:%d: %w", m.File, m.Line, err)
	}
	defer func() {
		rctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 30*time.Second)
		defer cancel()
		if rerr := box.WriteFile(rctx, m.File, m.content); rerr != nil && err == nil {
			err = fmt.Errorf("restore %s: %w", m.File, rerr)
		}
	}()
	res, err := box.Exec(ctx, b.testCommand(m.pkgDir), b.timeout())
	if err != nil {
		return "", fmt.Errorf("tests for mutant %s:%d: %w", m.File, m.Line, err)
	}
	out := string(res.Stdout) + string(res.Stderr)
	switch {
	case res.TimedOut:
		return "timeout", nil
	case strings.Contains(out, "[build failed]") || strings.Contains(out, "[setup failed]") || strings.Contains(out, "build failed"):
		return "invalid", nil
	case res.ExitCode != 0:
		return "killed", nil
	default:
		return "survived", nil
	}
}

// mutantsFor lists the operator swaps on the given lines of one Go file.
func mutantsFor(file string, src []byte, lines []int) []*Mutant {
	want := map[int]bool{}
	for _, l := range lines {
		want[l] = true
	}
	fset := token.NewFileSet()
	tf := fset.AddFile(file, -1, len(src))
	var s scanner.Scanner
	s.Init(tf, src, nil, 0) // no comments
	dir := path.Dir(file)
	var out []*Mutant
	for {
		pos, tok, lit := s.Scan()
		if tok == token.EOF {
			break
		}
		p := fset.Position(pos)
		if !want[p.Line] {
			continue
		}
		from := tok.String()
		to, ok := swaps[tok]
		if tok == token.IDENT && (lit == "true" || lit == "false") {
			from, to, ok = lit, map[string]string{"true": "false", "false": "true"}[lit], true
		}
		if !ok {
			continue
		}
		off := tf.Offset(pos)
		if off+len(from) > len(src) || string(src[off:off+len(from)]) != from {
			continue
		}
		out = append(out, &Mutant{File: file, Line: p.Line, Col: p.Column, From: from, To: to, offset: off, pkgDir: dir, content: src})
	}
	return out
}

func sortedSet(m map[string]bool) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	slices.Sort(out)
	return out
}

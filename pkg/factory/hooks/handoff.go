package hooks

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// End reasons of a handoff.
const (
	EndCompleted     = "completed"
	EndBlocked       = "blocked"
	EndStopHookLimit = "stop_hook_limit"
	EndBudget        = "budget"
	EndWallClock     = "wall_clock"
	EndFired         = "fired"
	EndError         = "error"
)

// Exit codes of the agent host.
const (
	ExitDone      = 0
	ExitError     = 1
	ExitBudget    = 10
	ExitWallClock = 11
	ExitBlocked   = 12
)

// ExitCode maps a handoff's end reason to the agent host's exit code.
func ExitCode(endReason string) int {
	switch endReason {
	case EndCompleted, EndStopHookLimit:
		return ExitDone
	case EndBudget:
		return ExitBudget
	case EndWallClock:
		return ExitWallClock
	case EndBlocked:
		return ExitBlocked
	default:
		return ExitError
	}
}

// Handoff is the structured end-of-run document (handoff.schema.json's
// fields). The agent writes the first part with its handoff tool; the agent
// host adds what it measured.
type Handoff struct {
	SchemaVersion     string           `json:"schema_version"`
	EndReason         string           `json:"end_reason"`
	Completed         []string         `json:"completed"`
	LeftUndone        []string         `json:"left_undone"`
	Commands          []HandoffCommand `json:"commands"`
	IssuesFound       []Issue          `json:"issues_found"`
	ProcedureFollowed Procedure        `json:"procedure_followed"`
	FilesChanged      []string         `json:"files_changed"`
	Commits           []string         `json:"commits"`
	NextSteps         []string         `json:"next_steps"`
	HistoryConsulted  []string         `json:"history_consulted,omitempty"`
	Pending           []string         `json:"pending,omitempty"`
	MissionKey        *string          `json:"mission_key"`
	CheckpointKey     *string          `json:"checkpoint_key"`

	// Added by the agent host.
	Posted      bool      `json:"posted"`
	Author      string    `json:"author,omitempty"` // "agent", "agent-host"
	RunID       string    `json:"run_id,omitempty"`
	Role        string    `json:"role,omitempty"`
	Model       string    `json:"model,omitempty"`
	Provider    string    `json:"provider,omitempty"`
	TokensUsed  int64     `json:"tokens_used"`
	Turns       int       `json:"turns"`
	StopOutcome string    `json:"stop_outcome,omitempty"`
	GateCommand []string  `json:"gate_command,omitempty"`
	HookLogs    []string  `json:"hook_logs,omitempty"`
	ExitCode    int       `json:"exit_code"`
	Error       string    `json:"error,omitempty"`
	WrittenAt   time.Time `json:"written_at"`
}

// HandoffCommand is one command that mattered, with its exit code.
type HandoffCommand struct {
	Command  string `json:"command"`
	ExitCode int    `json:"exit_code"`
}

// Issue is one problem found.
type Issue struct {
	Summary  string `json:"summary"`
	Blocking bool   `json:"blocking"`
	File     string `json:"file,omitempty"`
	Needs    string `json:"needs,omitempty"`
}

// Procedure says whether the skill's steps were followed.
type Procedure struct {
	Followed bool     `json:"followed"`
	Skipped  []string `json:"skipped,omitempty"`
}

// Validate checks the fields an agent must fill.
func (h *Handoff) Validate() error {
	switch h.EndReason {
	case EndCompleted, EndBlocked, EndStopHookLimit, EndBudget, EndWallClock, EndFired, EndError, "rotation", "lost":
	default:
		return fmt.Errorf("handoff: end_reason %q is not one of completed, blocked, stop_hook_limit, budget, wall_clock, fired, error, rotation, lost", h.EndReason)
	}
	for i, is := range h.IssuesFound {
		if is.Summary == "" {
			return fmt.Errorf("handoff: issues_found[%d].summary is required", i)
		}
	}
	return nil
}

func (h *Handoff) normalize() {
	if h.SchemaVersion == "" {
		h.SchemaVersion = "1"
	}
	for _, s := range []*[]string{&h.Completed, &h.LeftUndone, &h.FilesChanged, &h.Commits, &h.NextSteps} {
		if *s == nil {
			*s = []string{}
		}
	}
	if h.Commands == nil {
		h.Commands = []HandoffCommand{}
	}
	if h.IssuesFound == nil {
		h.IssuesFound = []Issue{}
	}
}

// DraftBlockedHandoff is the stop hook's fallback when it releases a stop at
// a limit and no handoff was posted: end_reason stop_hook_limit, each failing
// check as a blocking issue, procedure_followed false.
func DraftBlockedHandoff(g *StopGate, rep *Report) *Handoff {
	h := &Handoff{EndReason: EndStopHookLimit, Author: "agent-host",
		ProcedureFollowed: Procedure{Followed: false, Skipped: []string{"the local checks did not pass within the stop hook's limits"}},
		LeftUndone:        []string{"the local checks still fail"}}
	if g != nil && g.Checkpoint != "" {
		cp := g.Checkpoint
		h.CheckpointKey = &cp
	}
	if rep != nil {
		for _, c := range rep.Failing() {
			h.IssuesFound = append(h.IssuesFound, Issue{Summary: c.Name + ": " + clip(c.Detail, 500), Blocking: true,
				Needs: "make " + c.Reproduce + " pass"})
		}
	}
	h.normalize()
	return h
}

// FinishInput is what the agent host knows at the end of a session.
type FinishInput struct {
	// EndReason when the agent did not post a handoff (completed, budget,
	// wall_clock, error, ...).
	EndReason string
	Err       error
	RunID     string
	Role      string
	Model     string
	Provider  string
	Mission   string
	Checkpt   string
	HookLogs  []string
}

// FinishSession builds the final handoff: the agent's own
// posted handoff when there is one, else the stop hook's draft, else a draft
// from the stop state; then the agent host's measurements and the exit code.
func FinishSession(st *State, in FinishInput) *Handoff {
	var h Handoff
	switch {
	case st.Handoff() != nil:
		h = *st.Handoff()
		h.Posted, h.Author = true, "agent"
	case st.Draft() != nil && (in.EndReason == "" || in.EndReason == EndCompleted || in.EndReason == EndStopHookLimit):
		h = *st.Draft()
	default:
		reason := in.EndReason
		if reason == "" || reason == EndCompleted {
			reason = EndCompleted
			if m := st.Markers(); m.Blocked {
				reason = EndBlocked
			}
		}
		h = Handoff{EndReason: reason, Author: "agent-host",
			ProcedureFollowed: Procedure{Followed: false, Skipped: []string{"the agent did not post a handoff"}}}
		if m := st.Markers(); m.Blocked {
			h.IssuesFound = append(h.IssuesFound, Issue{Summary: "blocked: " + m.BlockedWhy, Blocking: true, Needs: m.BlockedCat})
		}
		if rep := st.Stop().LastReport; rep != nil {
			for _, c := range rep.Failing() {
				h.IssuesFound = append(h.IssuesFound, Issue{Summary: c.Name + ": " + clip(c.Detail, 500), Blocking: true})
			}
		}
	}
	if in.Err != nil {
		h.Error = clip(in.Err.Error(), 2000)
		if !h.Posted && in.EndReason != "" {
			h.EndReason = in.EndReason
		}
	}
	if h.MissionKey == nil && in.Mission != "" {
		m := in.Mission
		h.MissionKey = &m
	}
	if h.CheckpointKey == nil && in.Checkpt != "" {
		c := in.Checkpt
		h.CheckpointKey = &c
	}
	u := st.Usage()
	h.RunID, h.Role, h.Model, h.Provider = in.RunID, in.Role, in.Model, in.Provider
	h.TokensUsed, h.Turns = u.Total(), u.Turns
	h.StopOutcome = st.Stop().Outcome
	h.HookLogs = in.HookLogs
	h.ExitCode = ExitCode(h.EndReason)
	h.WrittenAt = time.Now().UTC()
	h.normalize()
	return &h
}

// WriteHandoff writes h to path atomically (temp file and rename), mode 0644.
func WriteHandoff(path string, h *Handoff) error {
	return WriteJSONAtomic(path, h, 0o644)
}

// WriteJSONAtomic writes v as indented JSON to path via a temp file and rename.
func WriteJSONAtomic(path string, v any, mode os.FileMode) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*")
	if err != nil {
		// A file bind mount cannot be replaced by rename; write in place.
		return os.WriteFile(path, append(data, '\n'), mode)
	}
	name := tmp.Name()
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(name)
		return fmt.Errorf("write %s: %v %v", path, werr, cerr)
	}
	if err := os.Chmod(name, mode); err != nil {
		os.Remove(name)
		return err
	}
	if err := os.Rename(name, path); err != nil {
		os.Remove(name)
		return os.WriteFile(path, append(data, '\n'), mode)
	}
	return nil
}

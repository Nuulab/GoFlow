package factory

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/harness"
	"github.com/nuulab/goflow/pkg/tools"
)

// CodingSessionOptions customizes a standalone pkg/harness.Session created via
// Factory.NewCodingSession.
type CodingSessionOptions struct {
	SessionPath       string
	Profile           harness.Profile
	SystemPrompt      string
	ExtensionDirs     []string
	DisableExtensions bool
	MaxTurns          int
}

// NewCodingSession creates a standalone pkg/harness.Session bound to workspace
// ws using the Factory's configured model gateway (or simulated model when
// proj.Settings.Simulated is true).
func (f *Factory) NewCodingSession(proj *Project, ws string, opts CodingSessionOptions) (*harness.Session, error) {
	model, err := f.modelFor(proj)
	if err != nil {
		return nil, err
	}
	tl, ok := model.(core.ToolLLM)
	if !ok {
		return nil, fmt.Errorf("factory coding session: model %T does not implement core.ToolLLM", model)
	}
	spec := f.cfg.Model
	if proj != nil && strings.TrimSpace(proj.Settings.Model) != "" {
		spec = proj.Settings.Model
	}
	profile := opts.Profile
	if profile == "" {
		profile = harness.ProfileSafe
		if proj != nil && proj.Settings.Harness != nil && strings.EqualFold(proj.Settings.Harness.CodingHarnessProfile, string(harness.ProfileYOLO)) {
			profile = harness.ProfileYOLO
		}
	}
	maxTurns := opts.MaxTurns
	if maxTurns <= 0 {
		maxTurns = f.cfg.MaxAgentSteps
	}
	extDirs := append([]string(nil), opts.ExtensionDirs...)
	if len(extDirs) == 0 && proj != nil && proj.Settings.Harness != nil && len(proj.Settings.Harness.CodingHarnessExtensions) > 0 {
		extDirs = append(extDirs, proj.Settings.Harness.CodingHarnessExtensions...)
	}
	return harness.NewSession(harness.SessionConfig{
		WorkDir:           ws,
		SessionPath:       opts.SessionPath,
		Gateway:           f.cfg.Gateway,
		LLM:               tl,
		Model:             spec,
		Profile:           profile,
		SystemPrompt:      opts.SystemPrompt,
		MaxTurns:          maxTurns,
		ExtensionDirs:     extDirs,
		DisableExtensions: opts.DisableExtensions,
	})
}

// runAgentViaCodingHarness executes one Factory stage on pkg/harness.Session
// while strictly preserving Factory's role-scoped tool registry (read-only
// roles never gain write/shell tools). Write roles also gain the surgical
// harness edit tool (confined to ws under ProfileSafe).
func (f *Factory) runAgentViaCodingHarness(
	ctx context.Context,
	proj *Project,
	ws string,
	reg *tools.Registry,
	model core.LLM,
	system string,
	task agentTask,
) (*agentResult, error) {
	tl, ok := model.(core.ToolLLM)
	if !ok {
		return nil, fmt.Errorf("%s agent: model %T does not implement core.ToolLLM", task.Role, model)
	}

	hc := proj.Settings.Harness
	profile := harness.ProfileSafe
	if hc != nil && strings.EqualFold(strings.TrimSpace(hc.CodingHarnessProfile), string(harness.ProfileYOLO)) {
		profile = harness.ProfileYOLO
	}

	// Copy role-scoped tools and, for write-enabled roles only, add the
	// surgical exact-match `edit` tool from pkg/harness if not already present.
	stageReg := tools.NewRegistry()
	if reg != nil {
		for _, t := range reg.List() {
			_ = stageReg.Register(t)
		}
	}
	if task.Write {
		if _, exists := stageReg.Get("edit"); !exists {
			coreReg := tools.NewRegistry()
			if err := harness.RegisterCoreTools(coreReg, harness.CoreToolConfig{
				WorkDir: ws,
				Profile: profile,
			}); err == nil {
				if editTool, ok := coreReg.Get("edit"); ok {
					_ = stageReg.Register(editTool)
				}
			}
		}
	}

	var sessionPath string
	if hc != nil && strings.TrimSpace(hc.CodingHarnessSessionDir) != "" {
		dir := hc.CodingHarnessSessionDir
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return nil, fmt.Errorf("%s agent: create harness session dir: %w", task.Role, err)
		}
		key := "factory"
		if proj != nil && proj.Key != "" {
			key = proj.Key
		}
		sessionPath = filepath.Join(dir, fmt.Sprintf("%s-%s-%d.jsonl", key, task.Role, time.Now().UnixNano()))
	}

	var extDirs []string
	if hc != nil && len(hc.CodingHarnessExtensions) > 0 {
		extDirs = append(extDirs, hc.CodingHarnessExtensions...)
	} else {
		// Default to project-local extensions inside the workspace only (never user home dir in factory).
		extDirs = []string{filepath.Join(ws, ".goflow", "extensions")}
	}

	spec := f.cfg.Model
	if proj != nil && strings.TrimSpace(proj.Settings.Model) != "" {
		spec = proj.Settings.Model
	}

	sess, err := harness.NewSession(harness.SessionConfig{
		WorkDir:       ws,
		SessionPath:   sessionPath,
		Gateway:       f.cfg.Gateway,
		LLM:           tl,
		Model:         spec,
		Profile:       profile,
		SystemPrompt:  system,
		MaxTurns:      f.cfg.MaxAgentSteps,
		ExtensionDirs: extDirs,
		BaseRegistry:  stageReg,
		SkipCoreTools: true,
	})
	if err != nil {
		return nil, fmt.Errorf("%s agent: init coding harness: %w", task.Role, err)
	}

	res, err := sess.Prompt(ctx, task.Prompt)
	if err != nil {
		return nil, fmt.Errorf("%s agent: %w", task.Role, err)
	}

	out := &agentResult{Text: res.Text, Usage: res.Usage}
	if js := extractJSONObject(res.Text); js != "" {
		out.JSON = json.RawMessage(js)
	} else {
		// Scan assistant messages in reverse on the active branch for the JSON object.
		msgs := sess.Tree().Messages()
		for i := len(msgs) - 1; i >= 0 && out.JSON == nil; i-- {
			if msgs[i].Role == core.RoleAssistant {
				if js := extractJSONObject(msgs[i].Content); js != "" {
					out.JSON = json.RawMessage(js)
				}
			}
		}
	}
	if out.JSON == nil {
		return out, fmt.Errorf("%s agent finished without the JSON result it must produce (coding harness steps=%d)", task.Role, res.Steps)
	}
	return out, nil
}

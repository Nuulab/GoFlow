package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nuulab/goflow/pkg/agent"
	"github.com/nuulab/goflow/pkg/core"
	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/workflow"
)

// Built-in job types and workflows. They're registered through the same hooks
// as user code, so RegisterJobHandler / RegisterWorkflow can override them.
const (
	JobAgentTask     = "agent_task"     // run an agent: {"task", "tools", "max_iterations", "system_prompt", "model"}
	JobAIGenerate    = "ai_generate"    // one completion: {"prompt", "system", "model", "temperature", "max_tokens"}
	JobWorkflowStart = "workflow_start" // start a workflow: {"workflow", "input"}

	WorkflowAgentTask  = "agent_task"  // input: same fields as the agent_task job
	WorkflowAIGenerate = "ai_generate" // input: same fields as the ai_generate job
)

// AgentTask is the payload of agent_task jobs and the input of the agent_task workflow.
type AgentTask struct {
	Task          string   `json:"task"`
	Tools         []string `json:"tools,omitempty"` // toolkits or tool names: web, data, math, calculator, http_get, ...
	MaxIterations int      `json:"max_iterations,omitempty"`
	SystemPrompt  string   `json:"system_prompt,omitempty"`
	Model         string   `json:"model,omitempty"` // AI Gateway model, e.g. "anthropic/claude-sonnet-4-5"; default: the server LLM
}

// AIGenerate is the payload of ai_generate jobs and the input of the ai_generate workflow.
type AIGenerate struct {
	Prompt      string  `json:"prompt"`
	System      string  `json:"system,omitempty"`
	Model       string  `json:"model,omitempty"`
	Temperature float64 `json:"temperature,omitempty"`
	MaxTokens   int     `json:"max_tokens,omitempty"`
}

// WorkflowStart is the payload of workflow_start jobs.
type WorkflowStart struct {
	Workflow string         `json:"workflow"`
	Input    map[string]any `json:"input,omitempty"`
}

func init() {
	RegisterJobHandler(JobAgentTask, func(a *App) queue.Handler {
		return func(ctx context.Context, job *queue.Job) error {
			var p AgentTask
			if err := job.UnmarshalPayload(&p); err != nil {
				return fmt.Errorf("agent_task: invalid payload: %w", err)
			}
			out, err := a.RunAgentTask(ctx, p)
			if err != nil {
				return err
			}
			a.Logf("🤖 agent_task %s done: %s", job.ID, truncate(out, 300))
			return nil
		}
	})
	RegisterJobHandler(JobAIGenerate, func(a *App) queue.Handler {
		return func(ctx context.Context, job *queue.Job) error {
			var p AIGenerate
			if err := job.UnmarshalPayload(&p); err != nil {
				return fmt.Errorf("ai_generate: invalid payload: %w", err)
			}
			out, err := a.Generate(ctx, p)
			if err != nil {
				return err
			}
			a.Logf("✨ ai_generate %s done: %s", job.ID, truncate(out, 300))
			return nil
		}
	})
	RegisterJobHandler(JobWorkflowStart, func(a *App) queue.Handler {
		return func(ctx context.Context, job *queue.Job) error {
			var p WorkflowStart
			if err := job.UnmarshalPayload(&p); err != nil {
				return fmt.Errorf("workflow_start: invalid payload: %w", err)
			}
			if p.Workflow == "" {
				return errors.New("workflow_start: payload.workflow is required")
			}
			// The run outlives the job, so it uses the process context.
			id, err := a.Engine.Start(a.context(), p.Workflow, p.Input)
			if err != nil {
				return fmt.Errorf("workflow_start: %w", err)
			}
			a.Logf("🔄 workflow_start %s started %s (%s)", job.ID, p.Workflow, id)
			return nil
		}
	})

	RegisterWorkflow(WorkflowAgentTask, func(a *App) (*workflow.Workflow, error) {
		return workflow.New(WorkflowAgentTask).
			Step("run_agent", func(ctx context.Context, st *workflow.State) (any, error) {
				var p AgentTask
				if err := decodeInput(st, &p); err != nil {
					return nil, err
				}
				return a.RunAgentTask(ctx, p)
			}).Then().Build(), nil
	})
	RegisterWorkflow(WorkflowAIGenerate, func(a *App) (*workflow.Workflow, error) {
		return workflow.New(WorkflowAIGenerate).
			Step("generate", func(ctx context.Context, st *workflow.State) (any, error) {
				var p AIGenerate
				if err := decodeInput(st, &p); err != nil {
					return nil, err
				}
				return a.Generate(ctx, p)
			}).Then().Build(), nil
	})
}

// Model resolves a model spec: "" is the App's LLM; anything else is routed
// through the AI Gateway ("openai/<model>", "anthropic/<model>", ...).
func (a *App) Model(spec string) (core.LLM, error) {
	if strings.TrimSpace(spec) == "" || spec == "default" {
		return a.LLM, nil
	}
	if a.Gateway == nil || len(a.Gateway.Providers()) == 0 {
		return nil, fmt.Errorf("model %q needs an AI Gateway provider (set a provider API key or AI_GATEWAY_API_KEY)", spec)
	}
	return a.Gateway.Model(spec), nil
}

// RunAgentTask runs an agent with the safe toolkits only (web, data, math):
// queued work must not reach the server's filesystem or shell.
func (a *App) RunAgentTask(ctx context.Context, p AgentTask) (string, error) {
	if strings.TrimSpace(p.Task) == "" {
		return "", errors.New("agent_task: task is required")
	}
	llm, err := a.Model(p.Model)
	if err != nil {
		return "", err
	}
	reg, err := ResolveTools(p.Tools, "", SafeToolkits)
	if err != nil {
		return "", fmt.Errorf("agent_task: %w", err)
	}
	maxIter := p.MaxIterations
	if maxIter <= 0 || maxIter > 50 {
		maxIter = a.Config.MaxIterations
	}
	opts := []agent.Option{agent.WithMaxIterations(maxIter)}
	if p.SystemPrompt != "" {
		opts = append(opts, agent.WithSystemPrompt(p.SystemPrompt))
	}
	ctx, cancel := context.WithTimeout(ctx, a.Config.DefaultTimeout)
	defer cancel()
	res, err := agent.New(llm, reg, opts...).Run(ctx, p.Task)
	if err != nil {
		return "", fmt.Errorf("agent_task: %w", err)
	}
	return res.Output, nil
}

// Generate runs one completion.
func (a *App) Generate(ctx context.Context, p AIGenerate) (string, error) {
	if strings.TrimSpace(p.Prompt) == "" {
		return "", errors.New("ai_generate: prompt is required")
	}
	llm, err := a.Model(p.Model)
	if err != nil {
		return "", err
	}
	var opts []core.Option
	if p.Temperature > 0 {
		opts = append(opts, core.WithTemperature(p.Temperature))
	}
	if p.MaxTokens > 0 {
		opts = append(opts, core.WithMaxTokens(p.MaxTokens))
	}
	msgs := []core.Message{}
	if p.System != "" {
		msgs = append(msgs, core.Message{Role: core.RoleSystem, Content: p.System})
	}
	msgs = append(msgs, core.Message{Role: core.RoleUser, Content: p.Prompt})
	ctx, cancel := context.WithTimeout(ctx, a.Config.DefaultTimeout)
	defer cancel()
	out, err := llm.GenerateChat(ctx, msgs, opts...)
	if err != nil {
		return "", fmt.Errorf("ai_generate: %w", err)
	}
	return out, nil
}

func decodeInput(st *workflow.State, v any) error {
	raw, err := json.Marshal(st.DataCopy())
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, v)
}

func truncate(s string, n int) string {
	s = strings.ReplaceAll(s, "\n", " ")
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

package app

import (
	"fmt"
	"sort"
	"sync"

	"github.com/nuulab/goflow/pkg/queue"
	"github.com/nuulab/goflow/pkg/workflow"
)

// WorkflowFactory builds a workflow once the App's LLM, engine and queue exist.
type WorkflowFactory func(a *App) (*workflow.Workflow, error)

// JobHandlerFactory builds a queue job handler once the App exists.
type JobHandlerFactory func(a *App) queue.Handler

// Registration hooks. Code in this module adds workflows and job handlers to
// every App built afterwards (goflow server/worker/scheduler and cmd/server)
// by calling RegisterWorkflow / RegisterJobHandler from an init function:
//
//	func init() {
//		app.RegisterWorkflow("nightly_report", func(a *app.App) (*workflow.Workflow, error) {
//			return workflow.New("nightly_report").Step("run", ...).Then().Build(), nil
//		})
//		app.RegisterJobHandler("send_invoice", func(a *app.App) queue.Handler { ... })
//	}
//
// Registering a name twice replaces the earlier entry, so a hook can override
// a built-in. For one App only, use App.AddWorkflow and App.HandleJob between
// New and Run.
var hooks = struct {
	sync.Mutex
	workflows map[string]WorkflowFactory
	jobs      map[string]JobHandlerFactory
}{workflows: map[string]WorkflowFactory{}, jobs: map[string]JobHandlerFactory{}}

// RegisterWorkflow registers a workflow factory under name.
func RegisterWorkflow(name string, f WorkflowFactory) {
	if name == "" || f == nil {
		panic("app: RegisterWorkflow needs a name and a factory")
	}
	hooks.Lock()
	defer hooks.Unlock()
	hooks.workflows[name] = f
}

// RegisterJobHandler registers a job handler factory for jobType.
func RegisterJobHandler(jobType string, f JobHandlerFactory) {
	if jobType == "" || f == nil {
		panic("app: RegisterJobHandler needs a job type and a factory")
	}
	hooks.Lock()
	defer hooks.Unlock()
	hooks.jobs[jobType] = f
}

// RegisteredWorkflows returns the registered workflow names, sorted.
func RegisteredWorkflows() []string {
	hooks.Lock()
	defer hooks.Unlock()
	return sortedKeys(hooks.workflows)
}

// RegisteredJobTypes returns the registered job types, sorted.
func RegisteredJobTypes() []string {
	hooks.Lock()
	defer hooks.Unlock()
	return sortedKeys(hooks.jobs)
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// applyHooks registers every hooked workflow and job handler on a.
func (a *App) applyHooks() error {
	hooks.Lock()
	wfs := make(map[string]WorkflowFactory, len(hooks.workflows))
	for k, v := range hooks.workflows {
		wfs[k] = v
	}
	jobs := make(map[string]JobHandlerFactory, len(hooks.jobs))
	for k, v := range hooks.jobs {
		jobs[k] = v
	}
	hooks.Unlock()

	for _, name := range sortedKeys(wfs) {
		wf, err := wfs[name](a)
		if err != nil {
			return fmt.Errorf("workflow %s: %w", name, err)
		}
		if wf != nil {
			a.AddWorkflow(wf)
		}
	}
	for _, jobType := range sortedKeys(jobs) {
		if h := jobs[jobType](a); h != nil {
			a.HandleJob(jobType, h)
		}
	}
	return nil
}

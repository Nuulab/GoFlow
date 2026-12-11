package harness

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/dop251/goja"
	"github.com/nuulab/goflow/pkg/tools"
)

// Extension is implemented by Go extensions registered programmatically on a Session.
type Extension interface {
	Name() string
	Register(host *ExtensionHost) error
}

// SlashCommand is a user-invoked command (/name args) registered by an extension or built-in.
type SlashCommand struct {
	Name        string
	Description string
	Source      string
	Run         func(ctx context.Context, args string) (string, error)
}

// TurnHookInput is passed to BeforeTurn hooks.
type TurnHookInput struct {
	Prompt       string
	SystemSuffix string
}

// ToolHookInput is passed to BeforeTool hooks.
type ToolHookInput struct {
	Tool      string
	Arguments string // JSON object string
}

// ToolHookDecision lets a BeforeTool hook allow, mutate, or block a tool call.
type ToolHookDecision struct {
	Block     bool
	Reason    string
	Arguments string // non-empty replaces the tool's JSON arguments
}

// AfterToolInput is passed to AfterTool hooks.
type AfterToolInput struct {
	Tool      string
	Arguments string
	Output    string
	Error     string
	Duration  time.Duration
}

// AfterTurnInput is passed to AfterTurn hooks.
type AfterTurnInput struct {
	Prompt   string
	Response string
	Model    string
	Turns    int
}

// ExtensionInfo describes a loaded Go or JS extension.
type ExtensionInfo struct {
	Name     string   `json:"name"`
	Kind     string   `json:"kind"` // "go" or "js"
	Path     string   `json:"path,omitempty"`
	Tools    []string `json:"tools,omitempty"`
	Commands []string `json:"commands,omitempty"`
	Hooks    []string `json:"hooks,omitempty"`
}

type registeredExt struct {
	info        ExtensionInfo
	tools       []*tools.Tool
	commands    map[string]SlashCommand
	beforeTurn  []func(context.Context, *TurnHookInput) error
	beforeTool  []func(context.Context, ToolHookInput) (ToolHookDecision, error)
	afterTool   []func(context.Context, AfterToolInput)
	afterTurn   []func(context.Context, AfterTurnInput)
	jsRuntimeMu *sync.Mutex
}

// ExtensionHost manages Go extensions and hot-reloadable JS extensions (.goflow/extensions/*.js).
type ExtensionHost struct {
	mu      sync.RWMutex
	workDir string
	dirs    []string
	goExts  []Extension
	loaded  []*registeredExt
	current *registeredExt // only set while Register() is running
}

// NewExtensionHost creates an extension manager rooted at workDir.
func NewExtensionHost(workDir string, dirs []string, goExts []Extension) *ExtensionHost {
	return &ExtensionHost{
		workDir: workDir,
		dirs:    append([]string(nil), dirs...),
		goExts:  append([]Extension(nil), goExts...),
	}
}

// RegisterTool adds a tool from inside an Extension.Register callback.
func (h *ExtensionHost) RegisterTool(t *tools.Tool) error {
	if t == nil || strings.TrimSpace(t.Name) == "" {
		return errors.New("harness: tool name is required")
	}
	if h.current == nil {
		return errors.New("harness: RegisterTool may only be called during extension registration")
	}
	h.current.tools = append(h.current.tools, t)
	h.current.info.Tools = append(h.current.info.Tools, t.Name)
	return nil
}

// RegisterCommand adds a /slash command from inside an Extension.Register callback.
func (h *ExtensionHost) RegisterCommand(cmd SlashCommand) error {
	name := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(cmd.Name)), "/")
	if name == "" {
		return errors.New("harness: command name is required")
	}
	if h.current == nil {
		return errors.New("harness: RegisterCommand may only be called during extension registration")
	}
	cmd.Name = name
	cmd.Source = h.current.info.Name
	h.current.commands[name] = cmd
	h.current.info.Commands = append(h.current.info.Commands, name)
	return nil
}

// OnBeforeTurn registers a hook invoked before each user prompt enters the model loop.
func (h *ExtensionHost) OnBeforeTurn(fn func(context.Context, *TurnHookInput) error) {
	if h.current == nil || fn == nil {
		return
	}
	h.current.beforeTurn = append(h.current.beforeTurn, fn)
	h.current.info.Hooks = appendUnique(h.current.info.Hooks, "before_turn")
}

// OnBeforeTool registers a hook invoked before each tool execution.
func (h *ExtensionHost) OnBeforeTool(fn func(context.Context, ToolHookInput) (ToolHookDecision, error)) {
	if h.current == nil || fn == nil {
		return
	}
	h.current.beforeTool = append(h.current.beforeTool, fn)
	h.current.info.Hooks = appendUnique(h.current.info.Hooks, "before_tool")
}

// OnAfterTool registers a hook invoked after each tool execution.
func (h *ExtensionHost) OnAfterTool(fn func(context.Context, AfterToolInput)) {
	if h.current == nil || fn == nil {
		return
	}
	h.current.afterTool = append(h.current.afterTool, fn)
	h.current.info.Hooks = appendUnique(h.current.info.Hooks, "after_tool")
}

// OnAfterTurn registers a hook invoked when a turn finishes.
func (h *ExtensionHost) OnAfterTurn(fn func(context.Context, AfterTurnInput)) {
	if h.current == nil || fn == nil {
		return
	}
	h.current.afterTurn = append(h.current.afterTurn, fn)
	h.current.info.Hooks = appendUnique(h.current.info.Hooks, "after_turn")
}

// Reload re-registers all Go extensions and re-loads all *.js files from ExtensionDirs.
// It is atomic: if a reload succeeds, the new extension set replaces the old one cleanly.
func (h *ExtensionHost) Reload() ([]ExtensionInfo, error) {
	h.mu.Lock()
	defer h.mu.Unlock()

	var next []*registeredExt
	var errs []string

	// 1. Go extensions.
	for _, ext := range h.goExts {
		rec := &registeredExt{
			info:     ExtensionInfo{Name: ext.Name(), Kind: "go"},
			commands: make(map[string]SlashCommand),
		}
		h.current = rec
		err := ext.Register(h)
		h.current = nil
		if err != nil {
			errs = append(errs, fmt.Sprintf("%s: %v", ext.Name(), err))
			continue
		}
		next = append(next, rec)
	}

	// 2. Hot-reloadable JS extensions (*.js).
	for _, dir := range h.dirs {
		entries, err := os.ReadDir(dir)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			errs = append(errs, fmt.Sprintf("read %s: %v", dir, err))
			continue
		}
		sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
		for _, de := range entries {
			name := de.Name()
			if de.IsDir() || strings.HasPrefix(name, "._") || !strings.HasSuffix(name, ".js") {
				continue
			}
			full := filepath.Join(dir, name)
			rec, err := h.loadJSExtensionLocked(full)
			if err != nil {
				errs = append(errs, fmt.Sprintf("%s: %v", name, err))
				continue
			}
			next = append(next, rec)
		}
	}

	h.loaded = next
	infos := make([]ExtensionInfo, len(next))
	for i, r := range next {
		infos[i] = r.info
	}
	if len(errs) > 0 {
		return infos, errors.New(strings.Join(errs, "; "))
	}
	return infos, nil
}

func (h *ExtensionHost) loadJSExtensionLocked(path string) (*registeredExt, error) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	vm := goja.New()
	rtMu := &sync.Mutex{}
	rec := &registeredExt{
		info: ExtensionInfo{
			Name: strings.TrimSuffix(filepath.Base(path), ".js"),
			Kind: "js",
			Path: path,
		},
		commands:    make(map[string]SlashCommand),
		jsRuntimeMu: rtMu,
	}

	runWithTimeout := func(timeout time.Duration, fn func() (goja.Value, error)) (goja.Value, error) {
		rtMu.Lock()
		defer rtMu.Unlock()
		vm.ClearInterrupt()
		timer := time.AfterFunc(timeout, func() {
			vm.Interrupt("extension execution timeout")
		})
		defer timer.Stop()
		return fn()
	}

	api := vm.NewObject()
	_ = api.Set("cwd", h.workDir)
	_ = api.Set("readFile", func(p string) (string, error) {
		full := p
		if !filepath.IsAbs(full) {
			full = filepath.Join(h.workDir, full)
		}
		data, err := os.ReadFile(filepath.Clean(full))
		if err != nil {
			return "", err
		}
		return string(data), nil
	})

	_ = api.Set("registerTool", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) == 0 {
			panic(vm.NewTypeError("registerTool expects a config object"))
		}
		obj := call.Arguments[0].ToObject(vm)
		name := strings.TrimSpace(obj.Get("name").String())
		desc := strings.TrimSpace(obj.Get("description").String())
		execFn, ok := goja.AssertFunction(obj.Get("execute"))
		if name == "" || !ok {
			panic(vm.NewTypeError("registerTool requires name and execute(args) function"))
		}
		schema := tools.Schema{Type: "object", Properties: map[string]tools.Property{}}
		if pv := obj.Get("parameters"); pv != nil && !goja.IsUndefined(pv) && !goja.IsNull(pv) {
			if raw, err := json.Marshal(pv.Export()); err == nil {
				_ = json.Unmarshal(raw, &schema)
			}
		}
		tool := &tools.Tool{
			Name:        name,
			Description: desc,
			Parameters:  schema,
			Execute: func(_ context.Context, jsonInput string) (string, error) {
				var parsed any = map[string]any{}
				if strings.TrimSpace(jsonInput) != "" {
					_ = json.Unmarshal([]byte(jsonInput), &parsed)
				}
				val, err := runWithTimeout(15*time.Second, func() (goja.Value, error) {
					return execFn(goja.Undefined(), vm.ToValue(parsed))
				})
				if err != nil {
					return "", err
				}
				if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
					return "", nil
				}
				if s, ok := val.Export().(string); ok {
					return s, nil
				}
				b, _ := json.Marshal(val.Export())
				return string(b), nil
			},
		}
		rec.tools = append(rec.tools, tool)
		rec.info.Tools = append(rec.info.Tools, name)
		return goja.Undefined()
	})

	_ = api.Set("registerCommand", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 3 {
			panic(vm.NewTypeError("registerCommand(name, description, fn) requires 3 arguments"))
		}
		name := strings.TrimPrefix(strings.ToLower(strings.TrimSpace(call.Arguments[0].String())), "/")
		desc := call.Arguments[1].String()
		fn, ok := goja.AssertFunction(call.Arguments[2])
		if name == "" || !ok {
			panic(vm.NewTypeError("registerCommand requires name and handler function"))
		}
		rec.commands[name] = SlashCommand{
			Name:        name,
			Description: desc,
			Source:      rec.info.Name,
			Run: func(_ context.Context, args string) (string, error) {
				val, err := runWithTimeout(10*time.Second, func() (goja.Value, error) {
					return fn(goja.Undefined(), vm.ToValue(args))
				})
				if err != nil {
					return "", err
				}
				if val == nil || goja.IsUndefined(val) || goja.IsNull(val) {
					return "", nil
				}
				return val.String(), nil
			},
		}
		rec.info.Commands = append(rec.info.Commands, name)
		return goja.Undefined()
	})

	_ = api.Set("on", func(call goja.FunctionCall) goja.Value {
		if len(call.Arguments) < 2 {
			panic(vm.NewTypeError("on(event, fn) requires 2 arguments"))
		}
		ev := strings.ToLower(strings.TrimSpace(call.Arguments[0].String()))
		fn, ok := goja.AssertFunction(call.Arguments[1])
		if !ok {
			panic(vm.NewTypeError("on(event, fn) expects a function"))
		}
		switch ev {
		case "before_turn":
			rec.info.Hooks = appendUnique(rec.info.Hooks, ev)
			rec.beforeTurn = append(rec.beforeTurn, func(_ context.Context, in *TurnHookInput) error {
				val, err := runWithTimeout(5*time.Second, func() (goja.Value, error) {
					return fn(goja.Undefined(), vm.ToValue(map[string]any{
						"prompt":        in.Prompt,
						"system_suffix": in.SystemSuffix,
					}))
				})
				if err != nil {
					return err
				}
				if m, ok := exportMap(val); ok {
					if p, ok := m["prompt"].(string); ok && p != "" {
						in.Prompt = p
					}
					if s, ok := m["system_suffix"].(string); ok {
						in.SystemSuffix = s
					}
				}
				return nil
			})
		case "before_tool":
			rec.info.Hooks = appendUnique(rec.info.Hooks, ev)
			rec.beforeTool = append(rec.beforeTool, func(_ context.Context, in ToolHookInput) (ToolHookDecision, error) {
				var parsed any = map[string]any{}
				if strings.TrimSpace(in.Arguments) != "" {
					_ = json.Unmarshal([]byte(in.Arguments), &parsed)
				}
				val, err := runWithTimeout(5*time.Second, func() (goja.Value, error) {
					return fn(goja.Undefined(), vm.ToValue(map[string]any{
						"tool": in.Tool,
						"args": parsed,
					}))
				})
				if err != nil {
					return ToolHookDecision{}, err
				}
				var dec ToolHookDecision
				if m, ok := exportMap(val); ok {
					if blk, ok := m["block"].(bool); ok {
						dec.Block = blk
					}
					if r, ok := m["reason"].(string); ok {
						dec.Reason = r
					}
					if newArgs, exists := m["args"]; exists && newArgs != nil {
						if b, err := json.Marshal(newArgs); err == nil {
							dec.Arguments = string(b)
						}
					}
				}
				return dec, nil
			})
		case "after_tool":
			rec.info.Hooks = appendUnique(rec.info.Hooks, ev)
			rec.afterTool = append(rec.afterTool, func(_ context.Context, in AfterToolInput) {
				_, _ = runWithTimeout(5*time.Second, func() (goja.Value, error) {
					return fn(goja.Undefined(), vm.ToValue(map[string]any{
						"tool":        in.Tool,
						"output":      in.Output,
						"error":       in.Error,
						"duration_ms": in.Duration.Milliseconds(),
					}))
				})
			})
		case "after_turn":
			rec.info.Hooks = appendUnique(rec.info.Hooks, ev)
			rec.afterTurn = append(rec.afterTurn, func(_ context.Context, in AfterTurnInput) {
				_, _ = runWithTimeout(5*time.Second, func() (goja.Value, error) {
					return fn(goja.Undefined(), vm.ToValue(map[string]any{
						"prompt":   in.Prompt,
						"response": in.Response,
						"model":    in.Model,
						"turns":    in.Turns,
					}))
				})
			})
		default:
			panic(vm.NewTypeError("unknown harness event: " + ev))
		}
		return goja.Undefined()
	})

	_ = vm.Set("harness", api)

	if _, err := runWithTimeout(5*time.Second, func() (goja.Value, error) {
		return vm.RunString(string(src))
	}); err != nil {
		return nil, fmt.Errorf("load %s: %w", path, err)
	}
	return rec, nil
}

// Info returns metadata about every currently loaded extension.
func (h *ExtensionHost) Info() []ExtensionInfo {
	h.mu.RLock()
	defer h.mu.RUnlock()
	out := make([]ExtensionInfo, len(h.loaded))
	for i, r := range h.loaded {
		out[i] = r.info
	}
	return out
}

// Tools returns all tools registered by loaded extensions.
func (h *ExtensionHost) Tools() []*tools.Tool {
	h.mu.RLock()
	defer h.mu.RUnlock()
	var out []*tools.Tool
	for _, r := range h.loaded {
		out = append(out, r.tools...)
	}
	return out
}

// Command looks up a slash command registered by an extension.
func (h *ExtensionHost) Command(name string) (SlashCommand, bool) {
	h.mu.RLock()
	defer h.mu.RUnlock()
	name = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(name)), "/")
	for i := len(h.loaded) - 1; i >= 0; i-- {
		if cmd, ok := h.loaded[i].commands[name]; ok {
			return cmd, true
		}
	}
	return SlashCommand{}, false
}

// Commands lists all extension-provided slash commands.
func (h *ExtensionHost) Commands() []SlashCommand {
	h.mu.RLock()
	defer h.mu.RUnlock()
	seen := make(map[string]bool)
	var out []SlashCommand
	for i := len(h.loaded) - 1; i >= 0; i-- {
		for k, cmd := range h.loaded[i].commands {
			if !seen[k] {
				seen[k] = true
				out = append(out, cmd)
			}
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// RunBeforeTurn runs all BeforeTurn hooks in registration order.
func (h *ExtensionHost) RunBeforeTurn(ctx context.Context, in *TurnHookInput) error {
	h.mu.RLock()
	hooks := make([]func(context.Context, *TurnHookInput) error, 0)
	for _, r := range h.loaded {
		hooks = append(hooks, r.beforeTurn...)
	}
	h.mu.RUnlock()
	for _, fn := range hooks {
		if err := fn(ctx, in); err != nil {
			return err
		}
	}
	return nil
}

// RunBeforeTool runs all BeforeTool hooks; first blocker wins.
func (h *ExtensionHost) RunBeforeTool(ctx context.Context, in ToolHookInput) (ToolHookDecision, error) {
	h.mu.RLock()
	hooks := make([]func(context.Context, ToolHookInput) (ToolHookDecision, error), 0)
	for _, r := range h.loaded {
		hooks = append(hooks, r.beforeTool...)
	}
	h.mu.RUnlock()
	cur := in
	for _, fn := range hooks {
		dec, err := fn(ctx, cur)
		if err != nil {
			return ToolHookDecision{}, err
		}
		if dec.Block {
			return dec, nil
		}
		if dec.Arguments != "" {
			cur.Arguments = dec.Arguments
		}
	}
	return ToolHookDecision{Arguments: cur.Arguments}, nil
}

// RunAfterTool invokes all AfterTool hooks.
func (h *ExtensionHost) RunAfterTool(ctx context.Context, in AfterToolInput) {
	h.mu.RLock()
	hooks := make([]func(context.Context, AfterToolInput), 0)
	for _, r := range h.loaded {
		hooks = append(hooks, r.afterTool...)
	}
	h.mu.RUnlock()
	for _, fn := range hooks {
		fn(ctx, in)
	}
}

// RunAfterTurn invokes all AfterTurn hooks.
func (h *ExtensionHost) RunAfterTurn(ctx context.Context, in AfterTurnInput) {
	h.mu.RLock()
	hooks := make([]func(context.Context, AfterTurnInput), 0)
	for _, r := range h.loaded {
		hooks = append(hooks, r.afterTurn...)
	}
	h.mu.RUnlock()
	for _, fn := range hooks {
		fn(ctx, in)
	}
}

func exportMap(v goja.Value) (map[string]any, bool) {
	if v == nil || goja.IsUndefined(v) || goja.IsNull(v) {
		return nil, false
	}
	m, ok := v.Export().(map[string]any)
	return m, ok
}

func appendUnique(slice []string, item string) []string {
	for _, s := range slice {
		if s == item {
			return slice
		}
	}
	return append(slice, item)
}

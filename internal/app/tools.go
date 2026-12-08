package app

import (
	"fmt"
	"os"
	"sort"
	"strings"

	"github.com/nuulab/goflow/pkg/tools"
)

// Toolkit names accepted by ResolveTools (and `goflow agent --tools`).
const (
	ToolkitWeb   = "web"   // http_get, http_post, json_api, url_encode
	ToolkitData  = "data"  // json_parse, json_format, text_transform, template
	ToolkitMath  = "math"  // calculator, statistics, convert
	ToolkitFile  = "file"  // read/write/list files under the working directory
	ToolkitShell = "shell" // run commands (dangerous commands blocked)
	ToolkitGit   = "git"   // git status/log/diff/branch in the working directory
)

// SafeToolkits are toolkits with no local filesystem or process access. The
// server exposes these, and queued agent_task jobs may only use these.
var SafeToolkits = []string{ToolkitWeb, ToolkitData, ToolkitMath}

// ToolkitNames lists every toolkit ResolveTools accepts.
func ToolkitNames() []string {
	return []string{ToolkitWeb, ToolkitData, ToolkitMath, ToolkitFile, ToolkitShell, ToolkitGit}
}

// canonicalToolkit maps toolkit aliases to their ToolkitNames entry.
func canonicalToolkit(name string) string {
	switch n := strings.ToLower(strings.TrimSpace(name)); n {
	case "files", "filesystem", "fs":
		return ToolkitFile
	default:
		return n
	}
}

// Toolkit returns a toolkit by name, rooted at dir for file, shell and git.
func Toolkit(name, dir string) (*tools.Toolkit, bool) {
	if dir == "" {
		dir, _ = os.Getwd()
	}
	switch canonicalToolkit(name) {
	case ToolkitWeb:
		return tools.WebToolkit(), true
	case ToolkitData:
		return tools.DataToolkit(), true
	case ToolkitMath:
		return tools.MathToolkit(), true
	case ToolkitFile:
		return tools.FileToolkit(dir), true
	case ToolkitShell:
		cfg := tools.DefaultShellConfig()
		cfg.WorkingDir = dir
		return tools.ShellToolkit(cfg), true
	case ToolkitGit:
		return tools.GitToolkit(dir), true
	}
	return nil, false
}

// ResolveTools builds a registry with the built-in tools (final_answer, think)
// plus each named toolkit or individual tool. A name may be a toolkit
// ("web", "file", ...), a single tool from any toolkit ("http_get",
// "calculator", ...), or a comma-separated list of those. allowed, when
// non-nil, restricts the toolkits that may be used.
func ResolveTools(names []string, dir string, allowed []string) (*tools.Registry, error) {
	reg := tools.BuiltinTools()
	var expanded []string
	for _, n := range names {
		for _, part := range strings.Split(n, ",") {
			if part = strings.ToLower(strings.TrimSpace(part)); part != "" {
				expanded = append(expanded, part)
			}
		}
	}
	if len(expanded) == 0 {
		return reg, nil
	}
	kits := ToolkitNames()
	if allowed != nil {
		kits = allowed
	}
	permitted := map[string]bool{}
	for _, k := range kits {
		permitted[k] = true
	}

	add := func(t *tools.Tool) error {
		if _, exists := reg.Get(t.Name); exists {
			return nil
		}
		return reg.Register(t)
	}
	for _, name := range expanded {
		if name == "calculator" {
			if err := add(tools.CalculatorTool()); err != nil {
				return nil, err
			}
			continue
		}
		if tk, ok := Toolkit(name, dir); ok {
			if !permitted[canonicalToolkit(name)] {
				return nil, fmt.Errorf("toolkit %q is not allowed here (allowed: %s)", name, strings.Join(kits, ", "))
			}
			for _, t := range tk.Tools {
				if err := add(t); err != nil {
					return nil, err
				}
			}
			continue
		}
		found := false
		for _, kit := range kits {
			tk, _ := Toolkit(kit, dir)
			for _, t := range tk.Tools {
				if t.Name == name {
					if err := add(t); err != nil {
						return nil, err
					}
					found = true
				}
			}
			if found {
				break
			}
		}
		if !found {
			return nil, fmt.Errorf("unknown tool or toolkit %q (toolkits: %s; or a tool name from one of them, see `goflow agent --list-tools`)", name, strings.Join(kits, ", "))
		}
	}
	return reg, nil
}

// ToolCatalog maps each toolkit name to its tool names, sorted.
func ToolCatalog(dir string) map[string][]string {
	out := map[string][]string{}
	for _, kit := range ToolkitNames() {
		tk, _ := Toolkit(kit, dir)
		names := make([]string, 0, len(tk.Tools))
		for _, t := range tk.Tools {
			names = append(names, t.Name)
		}
		sort.Strings(names)
		out[kit] = names
	}
	return out
}

// ServerRegistry is the tool registry the API server exposes: the built-ins,
// the calculator and the safe toolkits.
func ServerRegistry() *tools.Registry {
	reg := tools.BuiltinTools()
	_ = reg.Register(tools.CalculatorTool())
	for _, k := range SafeToolkits {
		tk, _ := Toolkit(k, "")
		for _, t := range tk.Tools {
			if _, exists := reg.Get(t.Name); !exists {
				_ = reg.Register(t)
			}
		}
	}
	return reg
}

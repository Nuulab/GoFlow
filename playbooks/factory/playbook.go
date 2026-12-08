// Package factory is the GoFlow Factory playbook: a downloadable, modular
// build-out of a software factory in Go, by Nuulab (https://nuulab.com).
//
// The package embeds the playbook (README.md, PLAYBOOK.md, the templates a
// factory repository carries and the deploy files) and scaffolds factory
// projects from it. `goflow factory init` and `goflow factory components`
// are thin wrappers over Write and Components.
//
// There are three ways to use it, and the choice is yours:
//
//   - Take one piece: import a single package (say, pkg/factory's receipt
//     signer or pkg/factory/sandbox) into your own system.
//   - Compose: `goflow factory init --with core,sandbox,trace` generates a
//     server that wires exactly the components you pick.
//   - Run the whole factory: `goflow factory init --with all`, or the
//     compose files in deploy/.
package factory

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"go/format"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"text/template"

	gf "github.com/nuulab/goflow/pkg/factory"
)

//go:embed all:templates deploy README.md PLAYBOOK.md
var playbookFS embed.FS

//go:embed scaffold/*.tmpl
var scaffoldFS embed.FS

// Junk reports whether a file name is platform litter that never ships:
// macOS AppleDouble files ("._name", which exFAT volumes collect) and
// .DS_Store.
func Junk(name string) bool {
	base := path.Base(name)
	return strings.HasPrefix(base, "._") || base == ".DS_Store"
}

// Files returns the playbook as a read-only file system: README.md,
// PLAYBOOK.md, templates/factory/… and deploy/…, without platform litter.
func Files() fs.FS { return cleanFS{playbookFS} }

// cleanFS hides Junk files.
type cleanFS struct{ fsys fs.FS }

func (c cleanFS) Open(name string) (fs.File, error) {
	if Junk(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return c.fsys.Open(name)
}

func (c cleanFS) ReadDir(name string) ([]fs.DirEntry, error) {
	entries, err := fs.ReadDir(c.fsys, name)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(entries, func(e fs.DirEntry) bool { return Junk(e.Name()) }), nil
}

func (c cleanFS) ReadFile(name string) ([]byte, error) {
	if Junk(name) {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return fs.ReadFile(c.fsys, name)
}

// PlaceholderVersion is the GoFlow version written to a generated go.mod when
// no release is known; `go get github.com/nuulab/goflow@latest` (or a replace
// directive) fixes it.
const PlaceholderVersion = "v0.0.0-00010101000000-000000000000"

// Options configure Write.
type Options struct {
	// Module is the generated go.mod's module path (default
	// "example.com/<dir name>").
	Module string
	// With lists component ids (comma-separated entries are split; "all"
	// takes everything). Empty means DefaultComponents.
	With []string
	// Simulated makes the generated project run every agent on the scripted
	// model, so the whole loop runs without an API key.
	Simulated bool
	// GoFlowVersion is the version in the generated require line (default
	// PlaceholderVersion).
	GoFlowVersion string
	// Replace, when set, adds `replace github.com/nuulab/goflow => Replace`
	// (a local checkout).
	Replace string
	// ProjectName and ProjectKey name the project in factory/project.json
	// (defaults: the directory name, and its letters upper-cased).
	ProjectName string
	ProjectKey  string
	// RepoPath is the repository factory/project.json points at
	// (default /tmp/goflow-factory-demo).
	RepoPath string
	// Force overwrites existing files. Without it Write refuses to touch a
	// directory that already holds any file it would write.
	Force bool
}

// Result describes what Write produced.
type Result struct {
	Dir        string
	Module     string
	Files      []string    // relative paths, sorted
	Components []Component // every selected component
	Coming     []Component // the selected components that are not built yet
}

// Write scaffolds a factory project in dir: the factory/ folder from
// templates/factory, a go.mod requiring GoFlow, a main.go that wires exactly
// the selected components, a Dockerfile, a docker-compose.yml and a README
// with next steps.
func Write(dir string, opts Options) (*Result, error) {
	if dir == "" {
		return nil, errors.New("playbook: a target directory is required")
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	comps, err := Resolve(opts.With)
	if err != nil {
		return nil, err
	}
	data := newScaffoldData(abs, opts, comps)

	files := map[string][]byte{}
	// The factory folder.
	err = fs.WalkDir(Files(), "templates/factory", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := fs.ReadFile(Files(), p)
		if err != nil {
			return err
		}
		files["factory/"+strings.TrimPrefix(p, "templates/factory/")] = b
		return nil
	})
	if err != nil {
		return nil, err
	}
	gen := []struct{ out, tmpl string }{
		{"go.mod", "go.mod.tmpl"},
		{"main.go", "main.go.tmpl"},
		{"Dockerfile", "Dockerfile.tmpl"},
		{"docker-compose.yml", "docker-compose.yml.tmpl"},
		{"README.md", "README.md.tmpl"},
		{".gitignore", "gitignore.tmpl"},
	}
	if data.Has["sandbox"] {
		gen = append(gen, struct{ out, tmpl string }{"factory/sandboxd.json", "sandboxd.json.tmpl"})
	}
	for _, g := range gen {
		b, err := render(g.tmpl, data)
		if err != nil {
			return nil, err
		}
		if strings.HasSuffix(g.out, ".go") {
			if b, err = format.Source(b); err != nil {
				return nil, fmt.Errorf("playbook: generated %s does not parse: %w", g.out, err)
			}
		}
		files[g.out] = b
	}

	project, err := projectJSON(data)
	if err != nil {
		return nil, err
	}
	files["factory/project.json"] = project

	names := make([]string, 0, len(files))
	for name := range files {
		names = append(names, name)
	}
	sort.Strings(names)

	if !opts.Force {
		var exist []string
		for _, name := range names {
			if _, err := os.Lstat(filepath.Join(abs, filepath.FromSlash(name))); err == nil {
				exist = append(exist, name)
			}
		}
		if len(exist) > 0 {
			if len(exist) > 5 {
				exist = append(exist[:5], fmt.Sprintf("and %d more", len(exist)-5))
			}
			return nil, fmt.Errorf("playbook: %s already has %s (use --force to overwrite)", dir, strings.Join(exist, ", "))
		}
	}
	for _, name := range names {
		target := filepath.Join(abs, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return nil, err
		}
		if err := os.WriteFile(target, files[name], 0o644); err != nil {
			return nil, err
		}
	}
	return &Result{Dir: abs, Module: data.Module, Files: names, Components: comps, Coming: data.Coming}, nil
}

// sideService is a docker-compose service for a component that ships its
// own binary. Config, when set, is a file under factory/ mounted read-only
// at /etc/goflow/<Config>; Doc is the docs page that explains it.
type sideService struct {
	Name, Binary, Comment, Port, Config, Doc string
	Args                                     []string
	Built                                    bool
}

type scaffoldData struct {
	Module, GoFlowVersion, GetVersion, Replace string
	ProjectName, ProjectKey, RepoPath          string
	Simulated                                  bool
	All, Built, Coming                         []Component
	// Wired are built components main.go wires; Services run as compose
	// services; Libraries are built packages for the user's own code.
	Wired, Services, Libraries []Component
	Has                        map[string]bool
	SideServices               []sideService
}

var reNonKey = regexp.MustCompile(`[^A-Z0-9]`)
var reModuleElem = regexp.MustCompile(`[^a-z0-9._-]+`)

func newScaffoldData(abs string, opts Options, comps []Component) scaffoldData {
	base := filepath.Base(abs)
	d := scaffoldData{
		Module:        opts.Module,
		GoFlowVersion: opts.GoFlowVersion,
		Replace:       filepath.ToSlash(opts.Replace),
		ProjectName:   opts.ProjectName,
		ProjectKey:    opts.ProjectKey,
		RepoPath:      opts.RepoPath,
		Simulated:     opts.Simulated,
		All:           comps,
		Has:           map[string]bool{},
	}
	if d.Module == "" {
		elem := strings.Trim(reModuleElem.ReplaceAllString(strings.ToLower(base), "-"), "-.")
		if elem == "" {
			elem = "factory"
		}
		d.Module = "example.com/" + elem
	}
	if d.GoFlowVersion == "" {
		d.GoFlowVersion = PlaceholderVersion
	}
	d.GetVersion = d.GoFlowVersion
	if d.GetVersion == PlaceholderVersion {
		d.GetVersion = "latest"
	}
	if d.ProjectName == "" {
		d.ProjectName = base
	}
	if d.ProjectKey == "" {
		key := reNonKey.ReplaceAllString(strings.ToUpper(base), "")
		key = strings.TrimLeft(key, "0123456789")
		if len(key) > 6 {
			key = key[:6]
		}
		if len(key) < 2 {
			key = "GF"
		}
		d.ProjectKey = key
	}
	if d.RepoPath == "" {
		d.RepoPath = "/tmp/goflow-factory-demo"
	}
	for _, c := range comps {
		if !c.Built() {
			d.Coming = append(d.Coming, c)
			if s, ok := sideServices[c.ID]; ok {
				d.SideServices = append(d.SideServices, s)
			}
			continue
		}
		d.Built = append(d.Built, c)
		d.Has[c.ID] = true
		switch s, isService := sideServices[c.ID]; {
		case wiredInMain[c.ID]:
			d.Wired = append(d.Wired, c)
		case isService:
			s.Built = true
			d.Services = append(d.Services, c)
			d.SideServices = append(d.SideServices, s)
		default:
			d.Libraries = append(d.Libraries, c)
		}
	}
	return d
}

// wiredInMain are the components the generated main.go wires itself.
var wiredInMain = map[string]bool{
	"core": true, "gateway": true, "trace": true, "console": true, "sandbox": true, "pgstore": true,
}

// sideServices are the compose services of components that ship a binary.
// The binaries are in the image built from playbooks/factory/deploy/Dockerfile.
var sideServices = map[string]sideService{
	"modelgw": {Name: "modelgw", Binary: "goflow-modelgw", Port: "127.0.0.1:8081:8081",
		Args: []string{"serve", "-config", "/etc/goflow/modelgw.yaml"}, Config: "modelgw.yaml",
		Doc:     "https://github.com/nuulab/goflow/blob/main/docs/content/docs/guide/factory-model-plane.mdx",
		Comment: "goflow-modelgw (pkg/factory/modelgw) holds provider keys and meters weighted tokens."},
	"egress": {Name: "egress", Binary: "goflow-egress",
		Args: []string{"-config", "/etc/goflow/egress.json"}, Config: "egress.json",
		Doc:     "https://github.com/nuulab/goflow/blob/main/docs/content/docs/guide/factory-runner-plane.mdx",
		Comment: "goflow-egress (pkg/factory/egress) is the sandboxes' only route out, with per-sandbox allow-lists."},
	"laya": {Name: "laya", Binary: "goflow-laya", Port: "127.0.0.1:7801:7801",
		Args:    []string{"-addr", "0.0.0.0:7801"},
		Doc:     "https://github.com/nuulab/goflow/blob/main/docs/content/docs/guide/factory-model-plane.mdx",
		Comment: "goflow-laya (pkg/factory/laya) answers /v1/decide from the starter catalogue with the rules backend."},
	"sentinel": {Name: "sentinel", Binary: "goflow-sentinel",
		Args: []string{"-config", "/etc/goflow/sentinel.yaml"}, Config: "sentinel.yaml",
		Doc:     "https://github.com/nuulab/goflow/blob/main/docs/content/docs/guide/factory-trusted-core.mdx",
		Comment: "goflow-sentinel (pkg/factory/sentinel) watches the factory from outside."},
	"runner": {Name: "runner", Binary: "goflow-runner",
		Args: []string{"-config", "/etc/goflow/runner.json"}, Config: "runner.json",
		Doc:     "https://github.com/nuulab/goflow/blob/main/docs/content/docs/guide/factory-runner-plane.mdx",
		Comment: "goflow-runner (pkg/factory/runner) claims jobs and runs goflow-agent-host in sandboxes."},
}

// projectJSON is the body of POST /api/factory/v1/projects for the
// generated project.
func projectJSON(d scaffoldData) ([]byte, error) {
	in := gf.ProjectInput{
		Key:         d.ProjectKey,
		Name:        d.ProjectName,
		Description: "Created by goflow factory init. Create it with: goflow factory project create --file factory/project.json",
		Repo:        gf.Repo{Provider: gf.ProviderLocal, Path: d.RepoPath, DefaultBranch: "main"},
		Settings: &gf.ProjectSettings{
			Checks:         []gf.Check{{Name: "readme", Command: "test -f README.md", TimeoutSeconds: 60}},
			AutoMergeTiers: slices.Clone(gf.DefaultAutoMergeTiers),
			ShellAllow:     []string{},
			Simulated:      d.Simulated,
		},
	}
	b, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func render(name string, data any) ([]byte, error) {
	t, err := template.New(name).ParseFS(scaffoldFS, "scaffold/"+name)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	if err := t.Execute(&buf, data); err != nil {
		return nil, fmt.Errorf("playbook: %s: %w", name, err)
	}
	return buf.Bytes(), nil
}

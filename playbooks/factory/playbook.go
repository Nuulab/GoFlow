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
	"strconv"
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
	// ExecutionMode chooses how missions run: pipeline (default), loop, swarm, or foreman.
	ExecutionMode gf.ExecutionMode
	// DeliveryMode chooses how verified code ships: "" / tiered (default), pr, release, fleet, or dark.
	DeliveryMode gf.DeliveryMode
	// Features enables optional factory capabilities: harness, self-healing,
	// self-improving, dark-ack, dark-t3, skip-review-stages.
	Features []string
	// Database chooses the persistence backend: file (default), memory, postgres,
	// sqlite, mysql, or redis (also supports dragonfly/valkey).
	Database string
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
	if !opts.ExecutionMode.Valid() {
		return nil, fmt.Errorf("playbook: invalid execution_mode %q (valid: pipeline, loop, swarm, foreman)", opts.ExecutionMode)
	}
	if !opts.DeliveryMode.Valid() {
		return nil, fmt.Errorf("playbook: invalid delivery_mode %q (valid: tiered, pr, release, fleet, dark)", opts.DeliveryMode)
	}
	featSet, err := parseFeatures(opts.Features)
	if err != nil {
		return nil, err
	}
	dbNorm, extraComps, err := normalizeDatabase(opts.Database)
	if err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	with := append([]string(nil), opts.With...)
	if len(extraComps) > 0 {
		if len(with) == 0 {
			with = append(with, DefaultComponents...)
		}
		with = append(with, extraComps...)
	}
	comps, err := Resolve(with)
	if err != nil {
		return nil, err
	}
	data := newScaffoldData(abs, opts, comps, featSet, dbNorm)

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
	if data.Features["self-healing"] {
		trig, err := triggerJSON(data)
		if err != nil {
			return nil, err
		}
		files["factory/trigger.json"] = trig
	}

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
	ExecutionMode                              gf.ExecutionMode
	DeliveryMode                               gf.DeliveryMode
	Database                                   string
	Features                                   map[string]bool
	FeatureList                                []string
	All, Built, Coming                         []Component
	// Wired are built components main.go wires; Services run as compose
	// services; Libraries are built packages for the user's own code.
	Wired, Services, Libraries []Component
	Has                        map[string]bool
	SideServices               []sideService
}

var reNonKey = regexp.MustCompile(`[^A-Z0-9]`)
var reModuleElem = regexp.MustCompile(`[^a-z0-9._-]+`)

var validFeatures = map[string]bool{
	"harness":            true,
	"self-healing":       true,
	"self-improving":     true,
	"dark-ack":           true,
	"dark-t3":            true,
	"skip-review-stages": true,
}

func quoteGoModPath(p string) string {
	if strings.ContainsAny(p, " \t\n\"'") {
		return strconv.Quote(p)
	}
	return p
}

func parseFeatures(raw []string) (map[string]bool, error) {
	out := map[string]bool{}
	for _, entry := range raw {
		for _, tok := range strings.Split(entry, ",") {
			tok = strings.ToLower(strings.TrimSpace(tok))
			if tok == "" {
				continue
			}
			if !validFeatures[tok] {
				return nil, fmt.Errorf("playbook: unknown feature %q (valid: harness, self-healing, self-improving, dark-ack, dark-t3, skip-review-stages)", tok)
			}
			out[tok] = true
		}
	}
	return out, nil
}

func normalizeDatabase(db string) (string, []string, error) {
	db = strings.ToLower(strings.TrimSpace(db))
	switch db {
	case "", "file":
		return "file", nil, nil
	case "memory":
		return "memory", nil, nil
	case "postgres", "postgresql", "pg":
		return "postgres", []string{"pgstore"}, nil
	case "sqlite", "sqlite3", "libsql", "turso":
		return "sqlite", []string{"sqlstore"}, nil
	case "mysql", "mariadb", "tidb", "planetscale":
		return "mysql", []string{"sqlstore"}, nil
	case "redis", "dragonfly", "valkey":
		return "redis", []string{"redisstore"}, nil
	default:
		return "", nil, fmt.Errorf("playbook: unknown database %q (valid: file, memory, postgres, sqlite, mysql, redis)", db)
	}
}

func newScaffoldData(abs string, opts Options, comps []Component, features map[string]bool, db string) scaffoldData {
	base := filepath.Base(abs)
	featList := make([]string, 0, len(features))
	for k := range features {
		featList = append(featList, k)
	}
	sort.Strings(featList)
	d := scaffoldData{
		Module:        opts.Module,
		GoFlowVersion: opts.GoFlowVersion,
		Replace:       quoteGoModPath(filepath.ToSlash(opts.Replace)),
		ProjectName:   opts.ProjectName,
		ProjectKey:    opts.ProjectKey,
		RepoPath:      opts.RepoPath,
		Simulated:     opts.Simulated,
		ExecutionMode: opts.ExecutionMode.Effective(),
		DeliveryMode:  opts.DeliveryMode,
		Database:      db,
		Features:      features,
		FeatureList:   featList,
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
	"core": true, "gateway": true, "trace": true, "console": true, "sandbox": true, "pgstore": true, "redisstore": true,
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
	settings := &gf.ProjectSettings{
		Checks:         []gf.Check{{Name: "readme", Command: "test -f README.md", TimeoutSeconds: 60}},
		AutoMergeTiers: slices.Clone(gf.DefaultAutoMergeTiers),
		ShellAllow:     []string{},
		Simulated:      d.Simulated,
	}
	if d.ExecutionMode != "" && d.ExecutionMode != gf.ModePipeline {
		settings.ExecutionMode = d.ExecutionMode
	}
	switch d.ExecutionMode {
	case gf.ModeLoop:
		settings.Loop = &gf.LoopConfig{
			MaxIterations:    15,
			StallWindow:      3,
			SkipReviewStages: d.Features["skip-review-stages"],
		}
	case gf.ModeSwarm:
		settings.Swarm = &gf.SwarmConfig{
			InitialRoles:       []string{"explorer", "architect", "implementer"},
			MaxPeers:           6,
			MaxRounds:          4,
			ConsensusThreshold: 0.5,
		}
	case gf.ModeForeman:
		settings.Foreman = &gf.ForemanConfig{
			MaxSubtasks:      8,
			MaxReassignments: 2,
			ParallelReadOnly: true,
		}
	}

	if d.DeliveryMode != "" && d.DeliveryMode != "tiered" {
		settings.DeliveryMode = d.DeliveryMode
	}
	switch d.DeliveryMode {
	case gf.DeliveryPR:
		settings.AutoMergeTiers = []gf.RiskTier{}
	case gf.DeliveryFleet:
		settings.Fleet = &gf.FleetPolicy{
			AllowedLabels:   slices.Clone(gf.DefaultFleetLabels),
			MaxFilesChanged: 20,
			MaxLinesChanged: 500,
			MaxTier:         gf.TierT2,
		}
	case gf.DeliveryDark:
		settings.Dark = &gf.DarkPolicy{
			AcknowledgeRisk:      d.Features["dark-ack"],
			AllowT3AutoMerge:     d.Features["dark-t3"],
			MaxDebtLines:         2000,
			PauseOnDebtThreshold: true,
		}
	}

	if d.Features["harness"] || d.ExecutionMode == gf.ModeLoop {
		settings.Harness = &gf.HarnessConfig{
			RequireChecks: true,
			StallLimit:    3,
			DeniedPaths:   []string{"secrets/**"},
		}
	}
	if d.Features["self-improving"] {
		settings.SelfImprovement = &gf.SelfImprovementConfig{
			Enabled:              true,
			MinMissions:          3,
			FailureRateThreshold: 0.25,
		}
	}

	in := gf.ProjectInput{
		Key:         d.ProjectKey,
		Name:        d.ProjectName,
		Description: "Created by goflow factory init. Create it with: goflow factory project create --file factory/project.json",
		Repo:        gf.Repo{Provider: gf.ProviderLocal, Path: d.RepoPath, DefaultBranch: "main"},
		Settings:    settings,
	}
	b, err := json.MarshalIndent(in, "", "  ")
	if err != nil {
		return nil, err
	}
	return append(b, '\n'), nil
}

func triggerJSON(d scaffoldData) ([]byte, error) {
	mode := d.ExecutionMode
	if mode == "" || mode == gf.ModePipeline {
		mode = gf.ModeLoop
	}
	in := gf.TriggerRuleInput{
		Name:            "self-heal-ci",
		Kind:            gf.TriggerCIFailure,
		ExecutionMode:   mode,
		RiskTier:        gf.TierT2,
		Priority:        gf.PriorityHigh,
		CooldownSeconds: 900,
		MaxConcurrent:   2,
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

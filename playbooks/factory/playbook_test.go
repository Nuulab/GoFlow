package factory

import (
	"encoding/json"
	"flag"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	gf "github.com/nuulab/goflow/pkg/factory"
	"github.com/nuulab/goflow/pkg/factory/sandbox"
)

var update = flag.Bool("update", false, "rewrite the catalogue in README.md")

const catStart, catEnd = "<!-- catalogue:start -->\n", "<!-- catalogue:end -->"

func TestREADMECatalogueIsCurrent(t *testing.T) {
	data, err := os.ReadFile("README.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(data)
	i, j := strings.Index(s, catStart), strings.Index(s, catEnd)
	if i < 0 || j < i {
		t.Fatal("README.md lacks the catalogue markers")
	}
	want := s[:i+len(catStart)] + CatalogueMarkdown() + s[j:]
	if want == s {
		return
	}
	if *update {
		if err := os.WriteFile("README.md", []byte(want), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	t.Fatal("README.md's catalogue is out of date: go test ./playbooks/factory -run README -update")
}

func TestComponentsTable(t *testing.T) {
	seen := map[string]bool{}
	for _, c := range Components() {
		if c.ID == "" || c.Package == "" || c.Summary == "" || c.Stage < 1 || c.Stage > 8 {
			t.Errorf("incomplete component %+v", c)
		}
		if c.Status != StatusBuilt && c.Status != StatusComing {
			t.Errorf("%s: status %q", c.ID, c.Status)
		}
		if seen[c.ID] {
			t.Errorf("duplicate id %s", c.ID)
		}
		seen[c.ID] = true
	}
	for _, c := range Components() {
		for _, r := range c.Requires {
			if !seen[r] {
				t.Errorf("%s requires unknown %s", c.ID, r)
			}
		}
	}
	// Every package named built must exist in this checkout.
	for _, c := range Components() {
		if !c.Built() {
			continue
		}
		dir := filepath.Join("..", "..", strings.TrimPrefix(c.Package, "github.com/nuulab/goflow/"))
		if _, err := os.Stat(dir); err != nil {
			t.Errorf("%s is marked built but %s does not exist", c.ID, dir)
		}
	}
}

func ids(cs []Component) []string {
	out := make([]string, len(cs))
	for i, c := range cs {
		out[i] = c.ID
	}
	return out
}

func TestResolve(t *testing.T) {
	got, err := Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"core", "gateway", "sandbox", "console"}; !slices.Equal(ids(got), want) {
		t.Errorf("default = %v, want %v", ids(got), want)
	}
	got, err = Resolve([]string{"trace, preview"})
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"core", "gateway", "trace", "preview", "runner", "sandbox"} {
		if !slices.Contains(ids(got), id) {
			t.Errorf("trace,preview: missing %s in %v", id, ids(got))
		}
	}
	all, err := Resolve([]string{"all"})
	if err != nil || len(all) != len(Components()) {
		t.Fatalf("all = %d components, %v", len(all), err)
	}
	if _, err := Resolve([]string{"core,nope"}); err == nil || !strings.Contains(err.Error(), `"nope"`) {
		t.Errorf("unknown id: %v", err)
	}
}

func TestFilesHasPlaybookAndNoJunk(t *testing.T) {
	var files []string
	err := fs.WalkDir(Files(), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if Junk(p) {
			t.Errorf("junk file in Files(): %s", p)
		}
		if !d.IsDir() {
			files = append(files, p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"README.md", "PLAYBOOK.md",
		"templates/factory/policy/rules.yaml", "templates/factory/policy/risk.toml",
		"templates/factory/checks/catalogue.yaml", "templates/factory/models/registry.yaml",
		"templates/factory/hooks/hooks.yaml", "templates/factory/settings/roles.yaml",
		"templates/factory/skills/planner/SKILL.md", "templates/factory/skills/implementer/SKILL.md",
		"templates/factory/skills/validator/SKILL.md", "templates/factory/skills/critic/SKILL.md",
		"templates/factory/skills/fixer/SKILL.md", "templates/factory/evals/validator.yaml",
		"templates/factory/project.example.json",
		"deploy/docker-compose.yml", "deploy/docker-compose.minimal.yml", "deploy/Dockerfile", "deploy/sandboxd.json",
	} {
		if !slices.Contains(files, want) {
			t.Errorf("Files() lacks %s", want)
		}
	}
	if _, err := fs.ReadFile(Files(), "templates/._x"); err == nil {
		t.Error("Junk names must not open")
	}
}

func TestProjectExampleDecodes(t *testing.T) {
	data, err := fs.ReadFile(Files(), "templates/factory/project.example.json")
	if err != nil {
		t.Fatal(err)
	}
	var in gf.ProjectInput
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		t.Fatal(err)
	}
	if in.Key == "" || in.Settings == nil || len(in.Settings.Checks) == 0 {
		t.Errorf("project example is incomplete: %+v", in)
	}
}

func TestSandboxdConfigIsValidPolicy(t *testing.T) {
	data, err := fs.ReadFile(Files(), "deploy/sandboxd.json")
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		Policy json.RawMessage `json:"policy"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	p, err := sandbox.ParsePolicy(cfg.Policy)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestWrite(t *testing.T) {
	for _, tc := range []struct {
		name string
		with []string
		sim  bool
	}{
		{"default", nil, true},
		{"core-only", []string{"core"}, false},
		{"all", []string{"all"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), "My Factory")
			res, err := Write(dir, Options{With: tc.with, Simulated: tc.sim, Replace: "../goflow"})
			if err != nil {
				t.Fatal(err)
			}
			if res.Module != "example.com/my-factory" {
				t.Errorf("module = %q", res.Module)
			}
			for _, f := range []string{"go.mod", "main.go", "Dockerfile", "docker-compose.yml", "README.md", ".gitignore",
				"factory/project.json", "factory/policy/rules.yaml", "factory/skills/critic/SKILL.md"} {
				if !slices.Contains(res.Files, f) {
					t.Errorf("missing %s in %v", f, res.Files)
				}
			}
			src, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := parser.ParseFile(token.NewFileSet(), "main.go", src, parser.AllErrors); err != nil {
				t.Fatal(err)
			}
			main := string(src)
			hasSandbox := slices.Contains(ids(res.Components), "sandbox")
			if strings.Contains(main, `"github.com/nuulab/goflow/pkg/factory/sandbox"`) != hasSandbox {
				t.Errorf("sandbox import does not match the selection %v", ids(res.Components))
			}
			for _, c := range res.Coming {
				if !strings.Contains(main, "TODO("+c.ID+")") {
					t.Errorf("main.go lacks TODO(%s)", c.ID)
				}
			}
			gomod, _ := os.ReadFile(filepath.Join(dir, "go.mod"))
			if !strings.Contains(string(gomod), "replace github.com/nuulab/goflow => ../goflow") {
				t.Errorf("go.mod:\n%s", gomod)
			}
			var proj gf.ProjectInput
			pj, _ := os.ReadFile(filepath.Join(dir, "factory", "project.json"))
			if err := json.Unmarshal(pj, &proj); err != nil {
				t.Fatal(err)
			}
			if proj.Key != "MYFACT" || proj.Settings.Simulated != tc.sim {
				t.Errorf("project.json: key %q simulated %v", proj.Key, proj.Settings.Simulated)
			}
			if _, err := Write(dir, Options{With: tc.with}); err == nil || !strings.Contains(err.Error(), "--force") {
				t.Errorf("second Write without Force: %v", err)
			}
			if _, err := Write(dir, Options{With: tc.with, Force: true}); err != nil {
				t.Errorf("Write with Force: %v", err)
			}
		})
	}
}

func TestWriteModesAndDatabases(t *testing.T) {
	cases := []struct {
		name      string
		opts      Options
		wantComp  string
		wantTrig  bool
		wantCheck func(t *testing.T, proj gf.ProjectInput, mainSrc string)
	}{
		{
			name: "swarm-release-sqlite-features",
			opts: Options{
				ExecutionMode: gf.ModeSwarm,
				DeliveryMode:  gf.DeliveryRelease,
				Features:      []string{"harness", "self-healing", "self-improving"},
				Database:      "sqlite",
				Simulated:     true,
				Replace:       "../goflow",
			},
			wantComp: "sqlstore",
			wantTrig: true,
			wantCheck: func(t *testing.T, proj gf.ProjectInput, mainSrc string) {
				if proj.Settings.ExecutionMode != gf.ModeSwarm {
					t.Errorf("execution_mode = %q", proj.Settings.ExecutionMode)
				}
				if proj.Settings.DeliveryMode != gf.DeliveryRelease {
					t.Errorf("delivery_mode = %q", proj.Settings.DeliveryMode)
				}
				if proj.Settings.Harness == nil || proj.Settings.Harness.StallLimit == 0 {
					t.Error("expected harness configured")
				}
				if proj.Settings.SelfImprovement == nil || !proj.Settings.SelfImprovement.Enabled {
					t.Error("expected self_improvement enabled")
				}
				if !strings.Contains(mainSrc, `"github.com/nuulab/goflow/pkg/factory/sqlstore"`) {
					t.Error("main.go missing sqlstore import")
				}
			},
		},
		{
			name: "loop-dark-redis",
			opts: Options{
				ExecutionMode: gf.ModeLoop,
				DeliveryMode:  gf.DeliveryDark,
				Features:      []string{"dark-ack"},
				Database:      "redis",
				Replace:       "../goflow",
			},
			wantComp: "redisstore",
			wantCheck: func(t *testing.T, proj gf.ProjectInput, mainSrc string) {
				if proj.Settings.ExecutionMode != gf.ModeLoop {
					t.Errorf("execution_mode = %q", proj.Settings.ExecutionMode)
				}
				if proj.Settings.DeliveryMode != gf.DeliveryDark {
					t.Errorf("delivery_mode = %q", proj.Settings.DeliveryMode)
				}
				if proj.Settings.Dark == nil || !proj.Settings.Dark.AcknowledgeRisk {
					t.Error("expected dark.acknowledge_risk")
				}
				if !strings.Contains(mainSrc, `"github.com/nuulab/goflow/pkg/factory/redisstore"`) {
					t.Error("main.go missing redisstore import")
				}
			},
		},
		{
			name: "foreman-fleet-postgres",
			opts: Options{
				ExecutionMode: gf.ModeForeman,
				DeliveryMode:  gf.DeliveryFleet,
				Database:      "postgres",
				Replace:       "../goflow",
			},
			wantComp: "pgstore",
			wantCheck: func(t *testing.T, proj gf.ProjectInput, mainSrc string) {
				if proj.Settings.ExecutionMode != gf.ModeForeman || proj.Settings.DeliveryMode != gf.DeliveryFleet {
					t.Errorf("got %q / %q", proj.Settings.ExecutionMode, proj.Settings.DeliveryMode)
				}
				if proj.Settings.Fleet == nil || proj.Settings.Fleet.MaxFilesChanged == 0 {
					t.Error("expected fleet defaults")
				}
				if !strings.Contains(mainSrc, `"github.com/nuulab/goflow/pkg/factory/pgstore"`) {
					t.Error("main.go missing pgstore import")
				}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dir := filepath.Join(t.TempDir(), tc.name)
			res, err := Write(dir, tc.opts)
			if err != nil {
				t.Fatalf("Write: %v", err)
			}
			if !slices.Contains(ids(res.Components), tc.wantComp) {
				t.Errorf("components = %v, want %s", ids(res.Components), tc.wantComp)
			}
			if tc.wantTrig != slices.Contains(res.Files, "factory/trigger.json") {
				t.Errorf("factory/trigger.json presence = %v, want %v", slices.Contains(res.Files, "factory/trigger.json"), tc.wantTrig)
			}
			src, err := os.ReadFile(filepath.Join(dir, "main.go"))
			if err != nil {
				t.Fatal(err)
			}
			if _, err := parser.ParseFile(token.NewFileSet(), "main.go", src, parser.AllErrors); err != nil {
				t.Fatalf("parse main.go: %v", err)
			}
			var proj gf.ProjectInput
			pj, err := os.ReadFile(filepath.Join(dir, "factory", "project.json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(pj, &proj); err != nil {
				t.Fatalf("unmarshal project.json: %v", err)
			}
			tc.wantCheck(t, proj, string(src))
		})
	}
}

package factory

import (
	"fmt"
	"slices"
	"sort"
	"strings"
)

// Status says whether a component can be used today.
type Status string

const (
	// StatusBuilt: implemented and importable now.
	StatusBuilt Status = "built"
	// StatusComing: being built; not importable yet.
	StatusComing Status = "coming"
)

// Plane groups components: the control plane, the runner plane (runner
// hosts and sandboxes) and the interface.
type Plane string

const (
	PlaneControl   Plane = "control"
	PlaneRunner    Plane = "runner"
	PlaneInterface Plane = "interface"
)

// Component is one piece of the factory: a Go package (and sometimes a
// binary).
//
// Components is the one table the CLI (`goflow factory components`,
// `goflow factory init --with`), the playbook README and the docs are kept
// in step with. When a package lands, flip its Status here.
type Component struct {
	// ID is the name used with `goflow factory init --with`.
	ID string `json:"id"`
	// Name is a short human name.
	Name string `json:"name"`
	// Package is the Go import path (or a directory for non-Go parts).
	Package string `json:"package"`
	// Binaries are the commands that ship this component, if any.
	Binaries []string `json:"binaries,omitempty"`
	// Plane is control, runner or interface.
	Plane Plane `json:"plane"`
	// Stage is the PLAYBOOK.md stage that introduces it.
	Stage int `json:"stage"`
	// Status is built or coming.
	Status Status `json:"status"`
	// Requires lists the component ids it cannot work without.
	Requires []string `json:"requires,omitempty"`
	// Summary is one line on what it does.
	Summary string `json:"summary"`
}

// Built reports whether the component can be imported today.
func (c Component) Built() bool { return c.Status == StatusBuilt }

const mod = "github.com/nuulab/goflow/"

var components = []Component{
	// ── Control plane ────────────────────────────────────────────────
	{ID: "core", Name: "Factory core", Package: mod + "pkg/factory", Binaries: []string{"goflow-server"},
		Plane: PlaneControl, Stage: 1, Status: StatusBuilt, Requires: []string{"gateway"},
		Summary: "Projects, work orders and missions on pkg/workflow; the QA gate, signed receipts, the merge decision; REST and SSE at /api/factory/v1."},
	{ID: "gateway", Name: "Provider gateway", Package: mod + "pkg/gateway",
		Plane: PlaneControl, Stage: 1, Status: StatusBuilt,
		Summary: "One LLM interface over pkg/llm providers with routing and fallbacks; the factory's agents call models through it."},
	{ID: "trace", Name: "Tracing", Package: mod + "pkg/trace",
		Plane: PlaneControl, Stage: 1, Status: StatusBuilt,
		Summary: "Span tree across HTTP, workflows, agents, tools and every LLM attempt; JSONL files and OTLP/HTTP export."},
	{ID: "cli", Name: "CLI", Package: mod + "cmd/goflow", Binaries: []string{"goflow"},
		Plane: PlaneControl, Stage: 1, Status: StatusBuilt,
		Summary: "`goflow factory …`: scaffold a factory, drive projects, work orders, missions and approvals, verify receipts."},
	{ID: "receipt", Name: "Receipt signer", Package: mod + "pkg/factory/receipt",
		Plane: PlaneControl, Stage: 2, Status: StatusBuilt,
		Summary: "Canonical JSON, domain tag, Ed25519 sign and verify in a fixed order. Today the same functions live in pkg/factory (Signer, VerifyReceipt)."},
	{ID: "policy", Name: "Policy", Package: mod + "pkg/factory/policy",
		Plane: PlaneControl, Stage: 2, Status: StatusBuilt,
		Summary: "Pure permit rules and the merge permit, tighten-only overlays, a rules hash. Today pkg/factory has DecideMerge."},
	{ID: "audit", Name: "Audit chain", Package: mod + "pkg/factory/audit",
		Plane: PlaneControl, Stage: 2, Status: StatusBuilt,
		Summary: "Append-only, hash-chained audit records for every decision and permit."},
	{ID: "pgstore", Name: "Postgres store", Package: mod + "pkg/factory/pgstore",
		Plane: PlaneControl, Stage: 3, Status: StatusBuilt,
		Summary: "The factory Store and ExtendedStore on PostgreSQL through pgx, with migrations."},
	{ID: "sqlstore", Name: "SQL store (SQLite / MySQL / SQL)", Package: mod + "pkg/factory/sqlstore",
		Plane: PlaneControl, Stage: 3, Status: StatusBuilt,
		Summary: "Driver-agnostic database/sql Store & ExtendedStore for SQLite, MySQL/MariaDB, PostgreSQL, CockroachDB, and Turso/libSQL."},
	{ID: "redisstore", Name: "Redis / DragonflyDB store", Package: mod + "pkg/factory/redisstore",
		Plane: PlaneControl, Stage: 3, Status: StatusBuilt,
		Summary: "The factory Store & ExtendedStore on Redis, DragonflyDB, or Valkey via go-redis/v9."},
	{ID: "pgqueue", Name: "Postgres queue", Package: mod + "pkg/queue/pgqueue",
		Plane: PlaneControl, Stage: 3, Status: StatusBuilt, Requires: []string{"pgstore"},
		Summary: "A pkg/queue backend on PostgreSQL with SKIP LOCKED leases."},
	{ID: "identity", Name: "Identity", Package: mod + "pkg/factory/identity",
		Plane: PlaneControl, Stage: 3, Status: StatusBuilt,
		Summary: "Sessions, personal access tokens and short-lived run tokens."},
	{ID: "secrets", Name: "Secret store", Package: mod + "pkg/factory/secrets",
		Plane: PlaneControl, Stage: 3, Status: StatusBuilt,
		Summary: "env, encrypted file, Vault KV v2 and exec-helper backends behind one interface."},
	{ID: "ca", Name: "Internal CA", Package: mod + "pkg/factory/ca",
		Plane: PlaneControl, Stage: 3, Status: StatusBuilt,
		Summary: "Issues and renews runner and service certificates with crypto/x509."},
	{ID: "blob", Name: "Object storage", Package: mod + "pkg/factory/blob",
		Plane: PlaneControl, Stage: 3, Status: StatusBuilt,
		Summary: "Logs, evidence and uploads on the filesystem or S3-compatible storage."},
	{ID: "integrations", Name: "Integrations", Package: mod + "pkg/factory/integrations",
		Plane: PlaneControl, Stage: 4, Status: StatusBuilt,
		Summary: "Tracker and notification adapters on pkg/connect. GitHub pull requests and statuses already work in pkg/factory."},
	{ID: "gatekeeper", Name: "MCP gatekeeper", Package: mod + "pkg/factory/gatekeeper",
		Plane: PlaneControl, Stage: 4, Status: StatusBuilt,
		Summary: "An MCP server on pkg/mcp that grants agents tools per hire and audits every call."},
	{ID: "modelgw", Name: "Model gateway service", Package: mod + "pkg/factory/modelgw", Binaries: []string{"goflow-modelgw"},
		Plane: PlaneControl, Stage: 4, Status: StatusBuilt, Requires: []string{"gateway"},
		Summary: "Holds provider keys outside every sandbox, checks run tokens, meters weighted tokens against budgets."},
	{ID: "deploy", Name: "Deploy targets", Package: mod + "pkg/factory/deploy",
		Plane: PlaneControl, Stage: 7, Status: StatusBuilt,
		Summary: "Deploy status and the served revision for each target."},
	{ID: "sentinel", Name: "Sentinel", Package: mod + "pkg/factory/sentinel", Binaries: []string{"goflow-sentinel"},
		Plane: PlaneControl, Stage: 7, Status: StatusBuilt,
		Summary: "Watches the factory from outside: health, stuck missions, key and certificate expiry."},

	// ── Runner hosts and sandboxes ──────────────────────────────────
	{ID: "sandbox", Name: "Sandbox driver", Package: mod + "pkg/factory/sandbox", Binaries: []string{"goflow-sandboxd"},
		Plane: PlaneRunner, Stage: 5, Status: StatusBuilt,
		Summary: "Hardened Docker sandboxes over the Engine API in pure Go, spec validation, post-create verification; E2B and in-memory providers."},
	{ID: "runner", Name: "Runner", Package: mod + "pkg/factory/runner", Binaries: []string{"goflow-runner"},
		Plane: PlaneRunner, Stage: 5, Status: StatusBuilt, Requires: []string{"sandbox"},
		Summary: "Claims jobs, builds sandbox specs, runs the agent host, gates pushes."},
	{ID: "agenthost", Name: "Agent host", Package: mod + "pkg/factory/agenthost", Binaries: []string{"goflow-agent-host"},
		Plane: PlaneRunner, Stage: 5, Status: StatusBuilt, Requires: []string{"hooks"},
		Summary: "The agent session inside every sandbox, on pkg/ai tool loops and the pkg/mcp client."},
	{ID: "hooks", Name: "Hooks", Package: mod + "pkg/factory/hooks",
		Plane: PlaneRunner, Stage: 5, Status: StatusBuilt,
		Summary: "Go hook interfaces the agent host loads from factory/hooks/hooks.yaml."},
	{ID: "egress", Name: "Egress proxy", Package: mod + "pkg/factory/egress", Binaries: []string{"goflow-egress"},
		Plane: PlaneRunner, Stage: 5, Status: StatusBuilt,
		Summary: "A net/http CONNECT proxy with SNI allow-lists per sandbox and a report mode."},
	{ID: "gate", Name: "Deterministic gate", Package: mod + "pkg/factory/gate",
		Plane: PlaneRunner, Stage: 6, Status: StatusBuilt,
		Summary: "Runs the check catalogue's stages per toolchain profile. Today pkg/factory runs project checks with sh -c."},
	{ID: "laya", Name: "Laya", Package: mod + "pkg/factory/laya", Binaries: []string{"goflow-laya"},
		Plane: PlaneRunner, Stage: 6, Status: StatusBuilt,
		Summary: "The same REST API (/v1/decide, /v1/catalogue) on rules plus a gateway-backed model."},
	{ID: "extract", Name: "Document extraction", Package: mod + "pkg/factory/extract",
		Plane: PlaneRunner, Stage: 6, Status: StatusBuilt,
		Summary: "Pure-Go text extraction with limits on size, pages and time."},
	{ID: "recorder", Name: "QA recorder", Package: mod + "pkg/factory/recorder",
		Plane: PlaneRunner, Stage: 6, Status: StatusBuilt,
		Summary: "Browser evidence (screenshots, traces) with chromedp."},
	{ID: "preview", Name: "Previews", Package: mod + "pkg/factory/preview",
		Plane: PlaneRunner, Stage: 6, Status: StatusBuilt, Requires: []string{"runner"},
		Summary: "A Compose stack per mission on demand, with a TTL."},
	{ID: "previewproxy", Name: "Preview proxy", Package: mod + "pkg/factory/previewproxy",
		Plane: PlaneRunner, Stage: 6, Status: StatusBuilt, Requires: []string{"preview"},
		Summary: "httputil.ReverseProxy that trades a one-time ticket for a preview cookie."},

	// ── Interface ───────────────────────────────────────────────────
	{ID: "console", Name: "Console", Package: mod + "pkg/console",
		Plane: PlaneInterface, Stage: 1, Status: StatusBuilt,
		Summary: "The embedded React UI (built from ui/) for the factory and operations, with password sessions and CSP."},
	{ID: "desktop", Name: "Desktop shell", Package: mod + "desktop",
		Plane: PlaneInterface, Stage: 8, Status: StatusBuilt,
		Summary: "A Wails v2 shell around the console UI: token in the OS keychain, API proxied in Go, native notifications. A separate Go module; build it with the Wails CLI."},
}

// Components returns every component, in catalogue order.
func Components() []Component {
	out := make([]Component, len(components))
	for i, c := range components {
		c.Binaries = slices.Clone(c.Binaries)
		c.Requires = slices.Clone(c.Requires)
		out[i] = c
	}
	return out
}

// Lookup returns the component with the given id.
func Lookup(id string) (Component, bool) {
	for _, c := range components {
		if c.ID == id {
			return c, true
		}
	}
	return Component{}, false
}

// DefaultComponents is what `goflow factory init` wires when --with is not
// given: the core, the sandbox and the console.
var DefaultComponents = []string{"core", "sandbox", "console"}

// Resolve expands a --with list into component ids in catalogue order: "all"
// takes everything, "core" is always included, and each component's Requires
// are added. Unknown ids are an error that lists the valid ones.
func Resolve(with []string) ([]Component, error) {
	want := map[string]bool{"core": true}
	var queue []string
	for _, raw := range with {
		for _, id := range strings.Split(raw, ",") {
			id = strings.ToLower(strings.TrimSpace(id))
			switch id {
			case "":
				continue
			case "all":
				for _, c := range components {
					queue = append(queue, c.ID)
				}
				continue
			}
			if _, ok := Lookup(id); !ok {
				ids := make([]string, 0, len(components))
				for _, c := range components {
					ids = append(ids, c.ID)
				}
				sort.Strings(ids)
				return nil, fmt.Errorf("unknown component %q (valid: all, %s)", id, strings.Join(ids, ", "))
			}
			queue = append(queue, id)
		}
	}
	if len(with) == 0 {
		queue = append(queue, DefaultComponents...)
	}
	queue = append(queue, "core")
	for len(queue) > 0 {
		id := queue[0]
		queue = queue[1:]
		want[id] = true
		c, _ := Lookup(id)
		for _, r := range c.Requires {
			if !want[r] {
				queue = append(queue, r)
			}
		}
	}
	var out []Component
	for _, c := range Components() {
		if want[c.ID] {
			out = append(out, c)
		}
	}
	return out, nil
}

// RepoURL is where component links in the catalogue point.
const RepoURL = "https://github.com/nuulab/goflow/tree/main/"

// CatalogueMarkdown renders the component catalogue as a Markdown table, the
// one README.md carries between its catalogue markers.
func CatalogueMarkdown() string {
	var b strings.Builder
	b.WriteString("| Component | Go package | Binary | What it does | Stage | Status |\n")
	b.WriteString("| --- | --- | --- | --- | --- | --- |\n")
	for _, c := range components {
		rel := strings.TrimPrefix(c.Package, mod)
		bins := "–"
		if len(c.Binaries) > 0 {
			bins = "`" + strings.Join(c.Binaries, "`, `") + "`"
		}
		fmt.Fprintf(&b, "| `%s` | [`%s`](%s%s) | %s | %s | %d | %s |\n",
			c.ID, rel, RepoURL, rel, bins, strings.ReplaceAll(c.Summary, "|", "\\|"), c.Stage, c.Status)
	}
	return b.String()
}

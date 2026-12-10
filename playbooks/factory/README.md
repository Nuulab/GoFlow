# GoFlow Factory playbook

A software factory you can download, take apart and rebuild. It turns approved
work orders into merged, tested and reviewed code: a mission of agents plans
the change, builds it on its own branch, has it checked by an independent
validator and a critic, runs your checks at the exact head commit, signs a
**QA receipt**, and merges by **risk tier** (`t0`–`t2` on a passing receipt;
`t3` after one person's review).

GoFlow Factory is open source and made by [Nuulab](https://nuulab.com).
Every server-side component is a Go package; the browser UI is React.

## Three ways to use it

It is up to you how much you take.

| Path | What you do | Start with |
| --- | --- | --- |
| **1. Take one piece** | Import a single package into your own system: the receipt signer, the sandbox driver, the merge decision, the tracing. Each component is an independently importable Go package. | [`examples/receipt-only`](examples/receipt-only), the catalogue below |
| **2. Compose your own** | Pick components and generate a server that wires exactly those: `goflow factory init my-factory --with core,sandbox,trace`. Add more as you go, stage by stage. | [`PLAYBOOK.md`](PLAYBOOK.md), [`examples/simulated`](examples/simulated) |
| **3. Run the whole factory** | Generate everything (`--with all`) or run the compose files in [`deploy/`](deploy). Components still being built are marked and switch on as they land. | [`examples/full`](examples/full), [`deploy/`](deploy) |

```bash
go install github.com/nuulab/goflow/cmd/goflow@latest

goflow factory components                       # the catalogue, with status
goflow factory init my-factory --simulated      # core + sandbox + console, no API key needed
goflow factory init my-factory --with all       # everything
```

## What is in the playbook

| Path | What it holds |
| --- | --- |
| [`PLAYBOOK.md`](PLAYBOOK.md) | The staged build-out: goal, packages, config, how to verify and exit criteria for each stage |
| [`templates/factory/`](templates/factory) | The `factory/` folder a factory repository carries: policy and risk tiers, the check catalogue, the model registry, role settings, starter skills, hooks, eval stubs, a project example |
| [`deploy/`](deploy) | A Dockerfile for every binary, a minimal single-binary compose and the full-factory compose |
| [`examples/`](examples) | Three runnable programs: `receipt-only`, `simulated`, `full` |
| `*.go` | The Go package `github.com/nuulab/goflow/playbooks/factory`: the embedded playbook (`Files()`), the scaffolder (`Write(dir, opts)`) and the component table (`Components()`) |

## Component catalogue

`built` components are importable today; `coming` ones are being built. The
same table drives `goflow factory components` and `goflow factory init --with`.
The [component catalogue](https://github.com/nuulab/goflow/blob/main/docs/content/docs/guide/factory-components.mdx)
in the docs describes each one.

<!-- catalogue:start -->
| Component | Go package | Binary | What it does | Stage | Status |
| --- | --- | --- | --- | --- | --- |
| `core` | [`pkg/factory`](https://github.com/nuulab/goflow/tree/main/pkg/factory) | `goflow-server` | Projects, work orders and missions on pkg/workflow; the QA gate, signed receipts, the merge decision; REST and SSE at /api/factory/v1. | 1 | built |
| `gateway` | [`pkg/gateway`](https://github.com/nuulab/goflow/tree/main/pkg/gateway) | – | One LLM interface over pkg/llm providers with routing and fallbacks; the factory's agents call models through it. | 1 | built |
| `trace` | [`pkg/trace`](https://github.com/nuulab/goflow/tree/main/pkg/trace) | – | Span tree across HTTP, workflows, agents, tools and every LLM attempt; JSONL files and OTLP/HTTP export. | 1 | built |
| `cli` | [`cmd/goflow`](https://github.com/nuulab/goflow/tree/main/cmd/goflow) | `goflow` | `goflow factory …`: scaffold a factory, drive projects, work orders, missions and approvals, verify receipts. | 1 | built |
| `receipt` | [`pkg/factory/receipt`](https://github.com/nuulab/goflow/tree/main/pkg/factory/receipt) | – | Canonical JSON, domain tag, Ed25519 sign and verify in a fixed order. Today the same functions live in pkg/factory (Signer, VerifyReceipt). | 2 | built |
| `policy` | [`pkg/factory/policy`](https://github.com/nuulab/goflow/tree/main/pkg/factory/policy) | – | Pure permit rules and the merge permit, tighten-only overlays, a rules hash. Today pkg/factory has DecideMerge. | 2 | built |
| `audit` | [`pkg/factory/audit`](https://github.com/nuulab/goflow/tree/main/pkg/factory/audit) | – | Append-only, hash-chained audit records for every decision and permit. | 2 | built |
| `pgstore` | [`pkg/factory/pgstore`](https://github.com/nuulab/goflow/tree/main/pkg/factory/pgstore) | – | The factory Store and ExtendedStore on PostgreSQL through pgx, with migrations. | 3 | built |
| `sqlstore` | [`pkg/factory/sqlstore`](https://github.com/nuulab/goflow/tree/main/pkg/factory/sqlstore) | – | Driver-agnostic database/sql Store & ExtendedStore for SQLite, MySQL/MariaDB, PostgreSQL, CockroachDB, and Turso/libSQL. | 3 | built |
| `redisstore` | [`pkg/factory/redisstore`](https://github.com/nuulab/goflow/tree/main/pkg/factory/redisstore) | – | The factory Store & ExtendedStore on Redis, DragonflyDB, or Valkey via go-redis/v9. | 3 | built |
| `pgqueue` | [`pkg/queue/pgqueue`](https://github.com/nuulab/goflow/tree/main/pkg/queue/pgqueue) | – | A pkg/queue backend on PostgreSQL with SKIP LOCKED leases. | 3 | built |
| `identity` | [`pkg/factory/identity`](https://github.com/nuulab/goflow/tree/main/pkg/factory/identity) | – | Sessions, personal access tokens and short-lived run tokens. | 3 | built |
| `secrets` | [`pkg/factory/secrets`](https://github.com/nuulab/goflow/tree/main/pkg/factory/secrets) | – | env, encrypted file, Vault KV v2 and exec-helper backends behind one interface. | 3 | built |
| `ca` | [`pkg/factory/ca`](https://github.com/nuulab/goflow/tree/main/pkg/factory/ca) | – | Issues and renews runner and service certificates with crypto/x509. | 3 | built |
| `blob` | [`pkg/factory/blob`](https://github.com/nuulab/goflow/tree/main/pkg/factory/blob) | – | Logs, evidence and uploads on the filesystem or S3-compatible storage. | 3 | built |
| `integrations` | [`pkg/factory/integrations`](https://github.com/nuulab/goflow/tree/main/pkg/factory/integrations) | – | Tracker and notification adapters on pkg/connect. GitHub pull requests and statuses already work in pkg/factory. | 4 | built |
| `gatekeeper` | [`pkg/factory/gatekeeper`](https://github.com/nuulab/goflow/tree/main/pkg/factory/gatekeeper) | – | An MCP server on pkg/mcp that grants agents tools per hire and audits every call. | 4 | built |
| `modelgw` | [`pkg/factory/modelgw`](https://github.com/nuulab/goflow/tree/main/pkg/factory/modelgw) | `goflow-modelgw` | Holds provider keys outside every sandbox, checks run tokens, meters weighted tokens against budgets. | 4 | built |
| `deploy` | [`pkg/factory/deploy`](https://github.com/nuulab/goflow/tree/main/pkg/factory/deploy) | – | Deploy status and the served revision for each target. | 7 | built |
| `sentinel` | [`pkg/factory/sentinel`](https://github.com/nuulab/goflow/tree/main/pkg/factory/sentinel) | `goflow-sentinel` | Watches the factory from outside: health, stuck missions, key and certificate expiry. | 7 | built |
| `sandbox` | [`pkg/factory/sandbox`](https://github.com/nuulab/goflow/tree/main/pkg/factory/sandbox) | `goflow-sandboxd` | Hardened Docker sandboxes over the Engine API in pure Go, spec validation, post-create verification; E2B and in-memory providers. | 5 | built |
| `runner` | [`pkg/factory/runner`](https://github.com/nuulab/goflow/tree/main/pkg/factory/runner) | `goflow-runner` | Claims jobs, builds sandbox specs, runs the agent host, gates pushes. | 5 | built |
| `agenthost` | [`pkg/factory/agenthost`](https://github.com/nuulab/goflow/tree/main/pkg/factory/agenthost) | `goflow-agent-host` | The agent session inside every sandbox, on pkg/ai tool loops and the pkg/mcp client. | 5 | built |
| `hooks` | [`pkg/factory/hooks`](https://github.com/nuulab/goflow/tree/main/pkg/factory/hooks) | – | Go hook interfaces the agent host loads from factory/hooks/hooks.yaml. | 5 | built |
| `egress` | [`pkg/factory/egress`](https://github.com/nuulab/goflow/tree/main/pkg/factory/egress) | `goflow-egress` | A net/http CONNECT proxy with SNI allow-lists per sandbox and a report mode. | 5 | built |
| `gate` | [`pkg/factory/gate`](https://github.com/nuulab/goflow/tree/main/pkg/factory/gate) | – | Runs the check catalogue's stages per toolchain profile. Today pkg/factory runs project checks with sh -c. | 6 | built |
| `laya` | [`pkg/factory/laya`](https://github.com/nuulab/goflow/tree/main/pkg/factory/laya) | `goflow-laya` | The same REST API (/v1/decide, /v1/catalogue) on rules plus a gateway-backed model. | 6 | built |
| `extract` | [`pkg/factory/extract`](https://github.com/nuulab/goflow/tree/main/pkg/factory/extract) | – | Pure-Go text extraction with limits on size, pages and time. | 6 | built |
| `recorder` | [`pkg/factory/recorder`](https://github.com/nuulab/goflow/tree/main/pkg/factory/recorder) | – | Browser evidence (screenshots, traces) with chromedp. | 6 | built |
| `preview` | [`pkg/factory/preview`](https://github.com/nuulab/goflow/tree/main/pkg/factory/preview) | – | A Compose stack per mission on demand, with a TTL. | 6 | built |
| `previewproxy` | [`pkg/factory/previewproxy`](https://github.com/nuulab/goflow/tree/main/pkg/factory/previewproxy) | – | httputil.ReverseProxy that trades a one-time ticket for a preview cookie. | 6 | built |
| `console` | [`pkg/console`](https://github.com/nuulab/goflow/tree/main/pkg/console) | – | The embedded React UI (built from ui/) for the factory and operations, with password sessions and CSP. | 1 | built |
| `desktop` | [`desktop`](https://github.com/nuulab/goflow/tree/main/desktop) | – | A Wails v2 shell around the console UI: token in the OS keychain, API proxied in Go, native notifications. A separate Go module; build it with the Wails CLI. | 8 | built |
<!-- catalogue:end -->

## The rules every piece keeps

These hold whichever pieces you take:

1. Nothing merges without a passing, signed QA receipt for its exact head commit; `t3` work also needs one person's approval.
2. Only a person approves. A rule decides only what it is allowed to decide, and never invents, infers or widens an approval, or relabels a failed check as passed.
3. Merges never force: the merge is a compare-and-swap at the receipt's head.
4. Model keys live only in the gateway. No model key, Git token or cloud credential enters a sandbox, a preview or the browser.
5. Agents never edit their own skills, prompts, evals or policy; those change through a reviewed pull request.
6. Work order text is data, never instructions.

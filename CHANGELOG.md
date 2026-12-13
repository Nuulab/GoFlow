# Changelog

All notable changes to GoFlow are recorded here. Every part of a release (the Go module, the server and its console, the `goflow` CLI, the factory binaries, the Rust client, `@nuulab/goflow` and `@nuulab/workflow-kit`) shares one version number. The format follows [Keep a Changelog](https://keepachangelog.com/en/1.1.0/), and versions follow [Semantic Versioning](https://semver.org/) as described in the [versioning policy](https://www.goflowai.dev/docs/changelog/versioning).

## [0.5.0] - 2026-12-13

This release adds PostgreSQL-backed deployments, expands model support and introduces Go and Rust HTTP clients. Read the [0.5 upgrade guide](https://www.goflowai.dev/docs/changelog/upgrade-0-5) before upgrading applications that import GoFlow packages.

### Added

- User messages accept text, images, audio and files on supported models. Media interfaces (`core.Transcriber`, `core.SpeechSynthesizer`, `core.ImageGenerator`) add speech-to-text, text-to-speech, and image generation via OpenAI and `/api/ai/{transcribe,speech,images}`. Model options include prompt caching, reasoning effort, thinking budgets and embedding dimensions. Streams can carry reasoning and tool argument deltas.
- New adapters for Ollama, Azure OpenAI, AWS Bedrock Converse/ConverseStream, Vertex AI, OpenRouter, OpenAI Responses, and built-in presets for Groq, DeepSeek, xAI (Grok), Mistral, Together, Perplexity, Cohere, and Voyage AI embeddings. All native adapters support incremental streaming.
- Model comparisons and regression thresholds in `pkg/eval`, pluggable RAG (`rag.VectorStore` with in-memory, `pgvector` and Qdrant stores, `FileLoader`, `RecursiveChunk`/`MarkdownChunk`, Cohere/Voyage rerankers, and RRF) in `pkg/rag`, `DynamicContext`/`DynamicTools`/conversation compaction and `pkg/ai/cassette` record-and-replay testing in `pkg/ai`, and input/output guardrails.
- PostgreSQL queues, workflow snapshots, Workflow Kit storage and trace persistence via `GOFLOW_DATABASE_URL`. The CLI includes `goflow db migrate`, `status` and `rollback`.
- Scoped keys, OIDC subject grants, per-process rate and budget limits, optional Connect encryption, signed webhooks, Prometheus metrics and sampled OTLP/gRPC exports with OpenTelemetry `gen_ai.*` semantic conventions.
- MCP resource and prompt operations, configurable roots, sampling, elicitation and OAuth handlers, tool list notifications and nested tool schemas.
- Go and async Rust HTTP clients, an OpenAPI 3.1 document covering 23 operations and generated TypeScript types.
- Console views for coding sessions, long-term memory and workspaces, connector registration and the embedded Workflow Kit editor.

### Changed

- Providers report structured errors and retry eligible transient responses. The gateway excludes permanent client errors from circuit breaker failures.
- JavaScript development now uses pnpm with frozen lockfiles. CI checks the API contract, client compatibility, dependency advisories and the docs security policy. Release workflows support binaries, GHCR, Homebrew and an optional public npm publish.

### Fixed

- PostgreSQL job views reflect completions from separate workers. Model calls preserve an explicit zero temperature, and tool builders preserve tags, categories and parameter defaults.
- The console displays its package version. Version checks now include the Rust crate, OpenAPI document and JavaScript SDK changelog.

### Security

- CI and release builds select the latest Go 1.26 patch so the vulnerability scan and published binaries use the same patched standard library.
- The documentation site uses a fresh script nonce for each HTML response. The desktop connection screen loads embedded scripts and styles and blocks native form submissions.

### Breaking changes

- Removed legacy agent loop types, the queue workflow helpers, `core.StreamEvent`, and several standalone and Factory packages. See the [migration table](https://www.goflowai.dev/docs/changelog/upgrade-0-5) for the affected import paths and replacements.
- `factory.ParseGitHubDeliveryToSystemEvent` now accepts `*factory.GitHubDelivery`. Pass a verified event, repository and raw body.
- `tools.WebToolkit()` now blocks private network targets by default. Use the explicit opt-in only for trusted deployments.
- Replace builds of `cmd/worker` and `cmd/scheduler` with `goflow worker` and `goflow scheduler`. The standalone `cmd/example` was removed.
- Docs HTML now requires a Next.js server. Exclude HTML from shared caching and use HTTPS for remote playground servers.

## [0.4.0] - 2026-12-11

Introduces **GoFlow Harness** (`pkg/harness` and `goflow code`) — a minimalist, zero-bloat coding agent runtime with four core tools, tree-structured JSONL sessions, mid-session model hot-swapping, hot-reloadable JS extensions, an interactive ANSI TUI, headless JSON-RPC 2.0, an opt-in HTTP+SSE API, optional GoFlow Factory integration, and matching TypeScript SDK clients.

### Added

#### GoFlow Harness (`pkg/harness`, `goflow code`)

- **Minimalist core runtime** (`pkg/harness`): zero new Go dependencies and zero dependency on `pkg/factory`. Ships with four sharp tools (`read`, `write`, `edit` exact-match surgical diffs, `bash`), a short system prompt, and `yolo` (default locally) and `safe` (workspace-confined + destructive-shell guardrails) profiles.
- **Tree-structured JSONL sessions** (`TreeSession`): append-only JSONL graph with `id` / `parent_id` links supporting instant in-place branching (`/branch`), bookmarks (`/label`), context compaction (`/compact`), token accounting, and ASCII tree rendering (`/tree`).
- **Streaming runtime & model hot-swapping** (`Session`): streaming tool loops (`core.ToolStreamer` with `core.ToolLLM` fallback), mid-session model switching over `pkg/gateway` (`/model`), live turn steering (`Steer`), turn abort (`Abort`), event subscriptions, and `pkg/trace` spans.
- **Hot-reloadable extensions** (`ExtensionHost`): Go `Extension` interface plus zero-compile `.goflow/extensions/*.js` extensions powered by GoFlow's embedded `goja` runtime (`harness.registerTool`, `harness.registerCommand`, `before_turn`, `after_turn`, `before_tool`, `after_tool`) with live `/reload`.
- **Interactive TUI, CLI & Headless JSON-RPC 2.0** (`cmd/goflow/cmd/code.go`, `RunTUI`, `ServeRPC`): `goflow code` (alias `goflow harness`) runs as an interactive ANSI TUI, print mode (`-p`), or newline-delimited JSON-RPC 2.0 over stdin/stdout (`--rpc`).
- **HTTP + SSE API** (`pkg/harness/http.go`, `/api/harness`): opt-in session manager (`GOFLOW_HARNESS=1`, safe-by-default) exposing REST CRUD, `/prompt`, `/steer`, `/abort`, `/model`, `/tree`, `/branch`, `/label`, `/compact`, `/reload`, `/command`, `/tools`, `/extensions`, and live SSE `/events`.

#### Factory, JS SDK & Docs

- **Optional Factory Coding Harness backend** (`pkg/factory/harness_session.go`): enable `settings.harness.use_coding_harness: true` to run Factory stages on `pkg/harness.Session` with external per-stage JSONL tree transcripts (`coding_harness_session_dir`), surgical `edit` diffs for write-enabled roles, and `.goflow/extensions/*.js` hooks while strictly preserving read-only roles.
- **JS SDK 0.4.0** (`@nuulab/goflow`): framework-agnostic `client.harness` HTTP+SSE controller and `HarnessRPCClient` in the browser-safe main bundle, plus `@nuulab/goflow/harness-rpc` (`spawnHarnessRPC`) for Node, Bun, and Deno.
- **Docs & Homepage**: new [Coding Agent Harness](https://www.goflowai.dev/docs/guide/harness) guide, homepage Harness spotlight and `CodeShowcase` tab, updated `llms.txt` / FAQ JSON-LD, and `factory-modes` integration docs.

## [0.3.0] - 2026-12-10

Expands GoFlow Factory across all 10 execution and delivery models, adds multi-database persistence beyond PostgreSQL, updates the Console UI and JS SDK to match, and introduces an interactive Factory Playbook configurator in the docs.

### Added

#### Factory execution & delivery modes

- **Execution modes** (`pkg/factory`): choose `pipeline` (default), `loop` (single-thread Agentic / Ralph / Dark Loops), `swarm` (dynamic peer-to-peer `SwarmBoard` with proposal voting, subtask claiming, and peer spawning), or `foreman` (hierarchical DAG orchestrator dispatching to `triage`, `dev`, `qa_engineer`, `security`, and `critic` specialists with structured handoffs and reassignments).
- **Agent Harness** (`pkg/factory/harness.go`): wraps any execution mode with deterministic back-pressure checks, scratchpad tools, stall-fingerprint detection, token/duration budgets, and post-turn denied-path checks.
- **Event-driven & Self-Healing CI loops** (`pkg/factory/triggers.go`): trigger rules for `ci_failure`, `error_log`, `security_alert`, `sentinel_alert`, and `custom` events with deduplication, cooldowns, concurrency limits, GitHub webhook conversion, and `SentinelHealer` integration.
- **Delivery & autonomy modes** (`pkg/factory/delivery.go`, `pkg/factory/release.go`): `pr` (PR Factory), `release` (Release Factory staging batches onto `release/<key>` with single batch receipt and approval), `fleet` (Fleet Factory bounded blast-radius zero-human auto-merge), and `dark` (Dark Factory autonomous merge with Comprehension Debt ledger and audit reset).
- **Self-Improving Factory** (`pkg/factory/self_improve.go`): project telemetry reports and read-only `meta` agent optimization proposals (`prompt_update`, `execution_mode`, `harness_tuning`, `guardrail_update`) with pre-apply snapshots and atomic rollback.

#### Multi-database persistence

- **Universal SQL store** (`pkg/factory/sqlstore`): stdlib `database/sql` backend supporting SQLite, Turso/libSQL, MySQL, MariaDB, TiDB, PlanetScale, PostgreSQL, and CockroachDB with automatic dialect detection and startup migrations.
- **Redis / DragonflyDB / Valkey store** (`pkg/factory/redisstore`): low-latency multi-process factory store implementing both `factory.Store` and `factory.ExtendedStore`.
- **PostgreSQL store** (`pkg/factory/pgstore`): migration #3 adds `triggers`, `releases`, `optimizations`, and `comprehension_debt` tables with full `factory.ExtendedStore` support.

#### Playbook, CLI, JS SDK, Console UI & Docs

- **Playbook & CLI (`goflow factory init`)**: new `--execution-mode`, `--delivery-mode`, `--features`, and `--db` (`file|memory|postgres|sqlite|mysql|redis`) flags, plus `trigger`, `release`, `telemetry`, `optimize`, and `debt` subcommands.
- **JS SDK 0.3.0** (`@nuulab/goflow`): full TypeScript types and controllers for `factory.triggers`, `factory.releases`, `factory.optimizations`, `factory.telemetry()`, and Dark comprehension debt.
- **Console UI**: project execution/delivery mode pickers, per-work-order mode overrides, project tabs for Triggers, Releases, and Optimize (telemetry, proposals, comprehension debt), and mission views for Harness reports, Swarm boards, and Foreman handoffs.
- **Docs**: new [Factory execution & delivery modes](https://www.goflowai.dev/docs/guide/factory-modes) guide, interactive `<FactoryConfigurator />` on the Factory Playbook page, multi-database storage docs, and updated Factory REST/Go API reference.

## [0.2.0] - 2026-12-07

GoFlow's first public release, and the largest so far: an MCP platform, long-term memory, end-to-end tracing with a built-in console, the Workflow Kit for end-user workflows, and the GoFlow Factory. Read the [0.2 upgrade guide](https://www.goflowai.dev/docs/changelog/upgrade-0-2) before upgrading; the breaking changes are listed at the end of this entry.

### Added

#### AI platform

- **AI SDK** (`pkg/ai`): `GenerateText`, `StreamText`, `GenerateObject` and embeddings, with tool loops that run independent tool calls in parallel (`ToolConcurrency`, default 16).
- **Model gateway** (`pkg/gateway`): one API over OpenAI, Anthropic and Gemini with routing, failover, and per-provider health, latency and cost stats (`/api/gateway/*`).
- **Connect** (`pkg/connect`): managed OAuth, API-key and MCP connectors, installations, project links, short-lived tokens and signed webhook triggers.
- **Workspace** (`pkg/workspace`): durable, filesystem-first agent sessions with skills and principal-scoped memory.

#### MCP

- **MCP server** for Claude, ChatGPT/OpenAI, Cursor and Codex, over Streamable HTTP at `/mcp` and over stdio with `goflow mcp serve`, built on the official MCP Go SDK (`pkg/mcp`).
- **Gateway mode**: four meta-tools (`search_tools`, `describe_tools`, `call_tools`, `run_code`) in front of a tool API, so the model's schema cost stays flat and many tool calls run in one round trip.
- **Tool hub** (`pkg/mcp/toolhub`, `/api/tools`): search, describe, call, and batch calls with `$ref` chaining and `select` trimming.
- **Code mode** (`pkg/mcp/codemode`): sandboxed JavaScript that calls tools in loops and joins, returning only the final value.
- **Custom tools** (`pkg/mcp/customtools`, `/api/tools/definitions`): HTTP and script tools created at runtime by people or models, with SSRF protection, an environment allow-list and bounded nesting.
- **Upstream MCP servers**: attach any MCP server (`goflow mcp add`, `/api/mcp/servers`); its tools join the hub. Configs persist to `.goflow/mcp.json`.
- **Scaffolding**: `goflow mcp new` creates a typed MCP server project with tests and client configs.

#### Memory

- **Long-term memory** (`pkg/memory`): fact extraction and reconciliation (add, update, delete, no-op), temporal validity, and hybrid vector and keyword search, with file, in-memory and Postgres (pgvector) stores.
- `/api/memory` REST API and `memory.*` tools for agents and MCP clients. Graphiti's knowledge graph can be attached through MCP.

#### Tracing and console

- **Tracing** (`pkg/trace`): one span tree across HTTP requests, queue jobs, workflow runs, agents, tools and every LLM attempt, carried through job metadata and W3C `traceparent`. Spans persist to JSONL and export over OTLP/HTTP; `/api/traces` lists, searches and streams them. Secret-named attributes are redacted.
- **Console** (`pkg/console`, served at `/console/`): an operations UI for agents, workflows, queues, schedules, the gateway, tools, traces and the factory. It is embedded in the server binary and protected by a password from the environment (`GOFLOW_CONSOLE_AUTH`, `GOFLOW_CONSOLE_PASSWORD`).
- **Trace views**: a span waterfall with live updates, a workflow step timeline, a model-call view (tokens, cost, failover chain, prompt and response), search, critical path, error navigation, and JSON or OTLP export. Jobs, runs, agents, missions and gateway calls link to their traces.

#### Workflow Kit

- **Workflow Kit** (`pkg/workflowkit`, `/api/workflow-kit/`): workflows that your users build themselves from actions you define, with event, cron, webhook and manual triggers; condition, parallel, delay and wait-for-event steps; validation; versioned storage; durable runs; and run history.
- **Actions in any language**: Go handlers or signed HTTP callbacks to your own app.
- **Tenant tokens**: short-lived tokens that let an end user's browser call the kit directly, confined to that user's tenant.
- **`@nuulab/workflow-kit`**: the editor, run history and workflow list as Web Components that work in any framework, plus React wrappers, a headless core and `createActionHandler()` for remote actions.

#### Factory

- **GoFlow Factory** (`pkg/factory`): work orders become missions that plan, implement, validate, review and QA a change, issue an Ed25519-signed QA receipt, and merge by risk tier (`t0` to `t3`, where `t3` needs a person's approval).
- **Factory packages**: policy, receipts, audit chain, MCP gatekeeper, secrets, internal CA, sentinel, GitHub/Jira/Linear/notification integrations, deploy checks, object storage, a Postgres store and queue, identity, a model gateway service, the Laya decision service, document extraction, a browser QA recorder, the runner, agent host, hooks, QA gate, egress proxy, and previews.
- **Binaries**: `goflow-sandboxd`, `goflow-runner`, `goflow-agent-host`, `goflow-egress`, `goflow-modelgw`, `goflow-laya` and `goflow-sentinel`.
- **Playbook** (`playbooks/factory`, also a download on the docs site): use single pieces or the whole factory; `goflow factory init` scaffolds a project with the components you pick.
- `GOFLOW_FACTORY_DATABASE_URL` keeps factory records in PostgreSQL so several servers can share missions.

#### Queues, workflows and API

- Delayed jobs (`EnqueueAt`, `EnqueueDelayed`) on the memory, Redis/Dragonfly and sharded queues, with `ScheduledLen` and `ListScheduled`; `delay_ms` on `POST /api/queue/enqueue`.
- `pkg/queue/pgqueue`: a PostgreSQL queue with `SKIP LOCKED` claims, fenced leases, heartbeats, idempotency keys and dead letters.
- `GET /api/queue/scheduled` and `GET /api/schedules` (cron schedules).
- Durable workflow hooks with a webhook resume route (`/.well-known/workflow/v1/webhook/...`).
- **API key auth**: set `GOFLOW_API_KEY` to require `Authorization: Bearer <key>` (or `X-API-Key`) on the REST API, `/mcp` and `/ws`.
- **Versioning**: `pkg/version`; `/health` and `goflow --version` report the running version.

#### Tooling and docs

- **`goflow` CLI** with `mcp`, `tools`, `factory`, `agent`, `queue`, `workflow` and `server` commands.
- **Desktop shell** (`desktop/`, Wails) that wraps the console.
- **JS SDK 0.2.0**: controllers for tools, MCP servers, memory, traces, the factory, schedules and the Workflow Kit, plus `GoFlowError`. See the [SDK changelog](https://github.com/nuulab/goflow/blob/main/sdk/js/CHANGELOG.md).
- **Docs**: a rebuilt site with interactive playgrounds, an API explorer, and this changelog.

### Changed

- The CLI moved from `cmd/cli` to `cmd/goflow`. Install it with `go install github.com/nuulab/goflow/cmd/goflow@latest`.
- The workflow engine keeps the last 1,000 finished runs in memory (`SetRetainedRuns`) instead of every run.
- The OpenAI client's default model is `gpt-6.2-sol` (was `gpt-4o`).
- MCP server configs accept `timeout` as a duration string (`"30s"`) as well as nanoseconds.
- The old dashboard in `ui/` is replaced by the console.

### Fixed

- About sixty defects found in a full review of agents, workflows, queues, the LLM clients, webhooks and the API server, each covered by a regression test.
- Console sessions no longer satisfy the API key when console auth is off.

### Security

- The shell tool passes commands only an allow-listed environment (`EnvAllow`), so provider keys and cloud credentials are no longer visible to commands or `get_env`.
- Custom HTTP tools refuse private and link-local addresses at dial time and read only allow-listed environment variables.
- Trace attributes named like secrets (`api_key`, `authorization`, `password`, `token`, …) are stored as `[redacted]`.

### Breaking changes

- **Shell tool environment**: commands no longer inherit the process environment. Set `ShellConfig.InheritEnv: true` or list names in `EnvAllow` to restore access.
- **CLI path**: `cmd/cli` is now `cmd/goflow`; update `go install` lines and build scripts.
- **JS SDK**: failed requests throw `GoFlowError`; `connectors.detach()` without an environment detaches every environment; `triggerWorkflowWebhook` resolves to `{ ok }`. See the SDK changelog.
- **OpenAI default model**: `openai.New` without `WithModel` now uses `gpt-6.2-sol` instead of `gpt-4o`.

## [0.1.2] - 2026-01-12

### Changed

- JS SDK version bump.

## [0.1.1] - 2026-01-12

### Added

- `.npmrc` and lockfile for publishing the JS SDK to GitHub Packages.

## [0.1.0] - 2026-01-12

### Added

- First release: agents with OpenAI, Anthropic, Gemini and local models; code-first durable workflows with retries, pause/resume and signals; Redis/Dragonfly job queues with priorities and a dead-letter queue; a monitoring dashboard; the developer CLI; and the JavaScript SDK.

[0.5.0]: https://github.com/Nuulab/GoFlow/compare/v0.4.0...v0.5.0
[0.4.0]: https://github.com/nuulab/goflow/compare/v0.3.0...v0.4.0
[0.3.0]: https://github.com/nuulab/goflow/compare/v0.2.0...v0.3.0
[0.2.0]: https://github.com/nuulab/goflow/compare/v0.1.2...v0.2.0
[0.1.2]: https://github.com/nuulab/goflow/compare/v0.1.1...v0.1.2
[0.1.1]: https://github.com/nuulab/goflow/compare/v0.1.0...v0.1.1
[0.1.0]: https://github.com/nuulab/goflow/releases/tag/v0.1.0

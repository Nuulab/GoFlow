<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset=".github/assets/hero-dark.png">
    <source media="(prefers-color-scheme: light)" srcset=".github/assets/hero-light.png">
    <img alt="GoFlow: production AI systems in plain Go" src=".github/assets/hero-light.png" width="100%">
  </picture>
</p>

<p align="center"><strong>Agents, workflows, queues and MCP tools in one Go module, as a library or a server.</strong></p>

<p align="center">
  <a href="https://www.goflowai.dev/docs/index">Docs</a> ·
  <a href="#quick-start">Quick start</a> ·
  <a href="CHANGELOG.md">Changelog</a> ·
  <a href="LICENSE">MIT license</a>
</p>

---

## What is GoFlow

GoFlow is an open-source Go framework for building AI backends. It brings LLM clients, tool-using agents, an AI SDK, a model gateway, durable workflows, background job queues, an MCP server and end-to-end tracing together in one module, `github.com/nuulab/goflow`, so the agent that answers a request and the job that retries it later share the same code and types.

Use it two ways:

- **As a library.** Import only the packages you need (`pkg/agent`, `pkg/workflow`, `pkg/queue`, ...) into your own service.
- **As a server.** Run `goflow server` and drive agents, workflows, jobs and tools over REST, WebSocket, MCP, the `goflow` CLI or the JavaScript SDK, and operate it all from the built-in console.

See the [platform setup guide](PLATFORM.md) for model configuration, PostgreSQL, signed webhooks, access controls, metrics and SDK examples.

## Features

### AI platform

| | |
| --- | --- |
| [Agents](https://www.goflowai.dev/docs/guide/agents) | ReAct-style agents that call tools from a registry, with lifecycle hooks, memory, streaming steps and plan-and-execute. |
| [Tools](https://www.goflowai.dev/docs/guide/tools) | Typed Go tools and ready-made toolkits (web, data, math, file, shell, git), with a filesystem toolkit confined to allowed directories and a shell toolkit that runs commands with an allow-listed environment. |
| [AI SDK](https://www.goflowai.dev/docs/guide/ai-sdk) | `pkg/ai`: `GenerateText`, `StreamText`, `GenerateObject`, embeddings, media (`Transcriber`/`SpeechSynthesizer`/`ImageGenerator`), `ToolLoopAgent` with `DynamicContext` (auto-RAG), `DynamicTools`, conversation compaction, guardrails, and `pkg/ai/cassette` record/replay testing. |
| [RAG & Evals](https://www.goflowai.dev/docs/guide/ai-sdk) | `pkg/rag` (pluggable `VectorStore` with in-memory, `pgvector` and Qdrant stores, `FileLoader`, `RecursiveChunk`/`MarkdownChunk`, Cohere/Voyage rerankers, RRF) and `pkg/eval` (dataset comparisons, exact & LLM-judge graders, cost/latency gates). |
| [Model gateway](https://www.goflowai.dev/docs/guide/gateway) | `pkg/gateway`: one API over OpenAI, Anthropic, Gemini and the Vercel AI Gateway, with `provider/model` routing, ordered failover, bring-your-own-key and per-provider health, token and cost stats. |
| [Connect](https://www.goflowai.dev/docs/guide/connect) | `pkg/connect`: managed OAuth, API-key and MCP connectors, installations, project links, short-lived tokens and signed webhook triggers. |
| [Workspace](https://www.goflowai.dev/docs/guide/workspace) | `pkg/workspace`: durable, filesystem-first agent sessions with markdown instructions, skills and principal-scoped memory slots. |
| [Coding Agent Harness](https://www.goflowai.dev/docs/guide/harness) | `pkg/harness` & `goflow code`: minimalist coding agent with 4 core tools (`read`, `write`, `edit`, `bash`), tree-structured JSONL sessions, mid-session model hot-swapping, hot-reloadable `.goflow/extensions/*.js` extensions, interactive ANSI TUI, JSON-RPC 2.0 (`--rpc`), and `/api/harness` HTTP+SSE API. |
| [Long-term memory](https://www.goflowai.dev/docs/guide/memory) | `pkg/memory`: fact extraction and reconciliation, temporal history and hybrid vector and keyword search, on in-memory, file or Postgres (pgvector) stores, or a Mem0 server. Exposed at `/api/memory` and as `memory.*` tools. |

### MCP

| | |
| --- | --- |
| [MCP server](https://www.goflowai.dev/docs/guide/mcp) | Serve GoFlow to Claude, ChatGPT/OpenAI, Cursor and Codex over Streamable HTTP at `/mcp` or over stdio with `goflow mcp serve`. Built on the official MCP Go SDK. |
| [Gateway mode](https://www.goflowai.dev/docs/guide/mcp#gateway-mode-why-the-mcp-server-talks-to-a-tool-api) | Four meta-tools (`search_tools`, `describe_tools`, `call_tools`, `run_code`) in front of the tool API, so the model's schema cost stays flat as the catalog grows and many calls run in one round trip. |
| [Tool hub](https://www.goflowai.dev/docs/guide/tool-hub) | `pkg/mcp/toolhub`, `/api/tools`: search, describe, call, and batch calls with `$ref` chaining and `select` trimming. |
| [Code mode](https://www.goflowai.dev/docs/guide/tool-hub#code-mode) | `pkg/mcp/codemode`: sandboxed JavaScript that calls tools in loops and joins and returns only the final value. |
| [Custom tools](https://www.goflowai.dev/docs/guide/tool-hub#custom-tools) | `pkg/mcp/customtools`: HTTP and script tools created at runtime, with SSRF protection and an environment allow-list. |
| [Upstream servers](https://www.goflowai.dev/docs/guide/mcp#aggregate-other-mcp-servers) | Attach any MCP server with `goflow mcp add`; its tools join the hub. Configs persist to `.goflow/mcp.json`. |
| [Scaffolding](https://www.goflowai.dev/docs/guide/mcp#build-your-own-mcp-server) | `goflow mcp new` creates a typed MCP server project with tests and client configs. |

### Execution

| | |
| --- | --- |
| [Workflows](https://www.goflowai.dev/docs/guide/workflows) | `pkg/workflow`: steps with branches, loops, parallelism, retries, sagas, human approval, signals and cron schedules. |
| [Durable workflows](https://www.goflowai.dev/docs/guide/durable-workflows) | Run handles, steps that suspend on typed hooks or HTTP webhooks, streamed step output, fatal and retryable errors, and Redis persistence with resume. |
| [Queues](https://www.goflowai.dev/docs/guide/queues) | `pkg/queue`: jobs on Redis or DragonflyDB (or in memory) with priorities, retries, batch workers, delayed jobs (`EnqueueAt`, `EnqueueDelayed`) and a dead-letter queue. |
| [Postgres queue](https://www.goflowai.dev/docs/guide/factory-integrations#postgresql-job-queue) | `pkg/queue/pgqueue`: a PostgreSQL queue with `SKIP LOCKED` claims, fenced leases, heartbeats, idempotency keys and dead letters. |
| [Workflow Kit](https://www.goflowai.dev/docs/guide/workflow-kit) | `pkg/workflowkit`: let your users build their own workflows from actions you define in Go or behind signed HTTP callbacks, with event, cron, webhook and manual triggers, versioned storage, durable runs and run history. `@nuulab/workflow-kit` ships the editor, run history and workflow list as Web Components, plus React wrappers and a headless core. |

### Observability

| | |
| --- | --- |
| [Tracing](https://www.goflowai.dev/docs/guide/tracing) | `pkg/trace`: one span tree across HTTP requests, queue jobs, workflow runs, agents, tools and every LLM attempt, carried through job metadata and W3C `traceparent`. Persists to JSONL, exports over OTLP/HTTP and redacts secret-named attributes. |
| [Console](https://www.goflowai.dev/docs/guide/console) | `pkg/console`, served at `/console/`: an operations UI for agents, workflows, queues, schedules, the gateway, tools, traces and the factory, embedded in the server binary and protected by a password. |

### GoFlow Factory

| | |
| --- | --- |
| [Factory](https://www.goflowai.dev/docs/guide/factory) | `pkg/factory`: work orders become missions that plan, implement, validate, review and QA a change, issue an Ed25519-signed QA receipt and merge by risk tier (`t0` to `t3`, where `t3` needs a person's approval). |
| [Playbook](https://www.goflowai.dev/docs/guide/factory-playbook) | `playbooks/factory`: take one component, compose your own factory, or run all of it. `goflow factory init` scaffolds a project with the components you pick. |
| [Sandbox](https://www.goflowai.dev/docs/guide/sandbox) | `pkg/factory/sandbox`: hardened Docker containers for unattended agents, with an allow-list policy checked before any Docker call. |

### Clients

| | |
| --- | --- |
| [`goflow` CLI](https://www.goflowai.dev/docs/cli) | Run the server, workers and scheduler; run agents locally; manage jobs, queues, the DLQ, workflows, tools, MCP servers, Connect, workspaces and the factory. |
| [JavaScript SDK](https://www.goflowai.dev/docs/sdk) | `@nuulab/goflow`: a zero-dependency TypeScript client for the REST, SSE and WebSocket APIs, with reactive stores for chat UIs and dashboards. |
| [Rust SDK](sdk/rust/README.md) | Async JSON client for model calls, jobs, coding sessions, memory and workspaces. |
| [Go SDK](sdk/go/client.go) | Typed Go HTTP client with a generic JSON request method. |

## Architecture

<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/assets/architecture-dark.png">
  <source media="(prefers-color-scheme: light)" srcset=".github/assets/architecture-light.png">
  <img alt="GoFlow architecture" src=".github/assets/architecture-light.png" width="100%">
</picture>

One binary runs every role. `goflow server` (mode `all`) serves the REST and WebSocket API, the MCP endpoint, the AI gateway, Connect, the workspace agent and the console, and also runs queue workers and the cron scheduler in the same process. To split roles, run `goflow server --mode api`, `goflow worker` and `goflow scheduler` as separate processes, or use `cmd/server` with `-mode all|api|worker|scheduler`.

- **Queue.** API calls, webhooks and the CLI enqueue jobs; workers dequeue them. Built-in job types are `agent_task`, `ai_generate` and `workflow_start`. Separate workers share a PostgreSQL, Redis or DragonflyDB queue. The default queue runs in memory.
- **Workflows.** The workflow engine runs multi-step runs started by the API, by jobs or by cron. With PostgreSQL or Redis configured, run state is saved before every step so a run can resume after a restart.
- **Gateway.** The gateway registers every provider with an API key in the environment, routes each `provider/model` name and fails over to the next candidate on error. A gateway-routed model works anywhere a model does (agents, the AI SDK, workflows), and the server exposes it at `/api/gateway/*`.
- **MCP hub.** `/mcp` puts the tool hub behind gateway mode. The hub combines GoFlow's own tools, custom HTTP and script tools, and every attached upstream MCP server into one searchable tool API, which `/api/tools` and the CLI use too.
- **Traces.** Every request, job, workflow step, agent iteration, tool call and LLM attempt lands in one span tree. The server keeps recent traces in memory (served at `/api/traces`), writes them to JSONL under `.goflow/traces/`, exports them over OTLP when `OTEL_EXPORTER_OTLP_ENDPOINT` is set, and shows them in the console. Set `GOFLOW_TRACING=off` to turn tracing off.

## Quick start

### 1. Install

GoFlow requires Go 1.26 or later (the version in `go.mod`).

```bash
go install github.com/nuulab/goflow/cmd/goflow@latest
goflow --version
```

From a clone, `go install ./cmd/goflow` does the same. To use GoFlow as a library, run `go get github.com/nuulab/goflow`.

### 2. Run the server

```bash
export OPENAI_API_KEY=sk-...                  # or ANTHROPIC_API_KEY / GEMINI_API_KEY
export GOFLOW_API_KEY=$(openssl rand -hex 24) # clients send it as a Bearer token
export GOFLOW_CONSOLE_PASSWORD=$(openssl rand -base64 24)
goflow server                                 # API, MCP, console, workers and cron on :8080
```

Open the console at `http://localhost:8080/console/` and sign in with the password. For a durable queue, set `GOFLOW_DATABASE_URL` for PostgreSQL or pass `--redis localhost:6379` for Redis or DragonflyDB. Or run the stack with Docker Compose, which starts DragonflyDB alongside the server:

```bash
export GOFLOW_API_KEY=$(openssl rand -hex 24)
export OPENAI_API_KEY=sk-...
docker compose up --build
```

### 3. Use the CLI

The CLI reads `GOFLOW_API_KEY` and talks to `http://localhost:8080` unless you pass `--url` or set `GOFLOW_URL`. Copy `config.example.yaml` to `goflow.yaml` for persistent settings.

```bash
goflow agent "What is 17% of 2340?" --tools math   # local agent
goflow job enqueue -t agent_task -d '{"task":"Summarize https://example.com","tools":["web"]}'
goflow queue stats
goflow tools search "queue"
goflow tools call goflow.queue_stats
```

### 4. Connect an AI client over MCP

The server serves MCP over Streamable HTTP at `http://localhost:8080/mcp`. For stdio clients, `goflow mcp serve` bridges to it.

```bash
# Claude Code, via the stdio bridge
claude mcp add goflow -e GOFLOW_URL=http://localhost:8080 -e GOFLOW_API_KEY=$GOFLOW_API_KEY -- goflow mcp serve

# Ready-to-paste config for claude, claude-code, cursor, codex or openai
goflow mcp config cursor
```

### 5. Write an agent in Go

```go
package main

import (
	"context"
	"fmt"
	"log"

	"github.com/nuulab/goflow/pkg/agent"
	"github.com/nuulab/goflow/pkg/llm/openai"
	"github.com/nuulab/goflow/pkg/tools"
)

func main() {
	llm := openai.New("") // an empty key reads OPENAI_API_KEY

	registry := tools.NewRegistry()
	if err := registry.Register(tools.CalculatorTool()); err != nil {
		log.Fatal(err)
	}

	a := agent.New(llm, registry, agent.WithMaxIterations(10))

	result, err := a.Run(context.Background(), "What is 25 * 4? Use the calculator.")
	if err != nil {
		log.Fatal(err)
	}
	fmt.Println(result.Output, "after", result.Iterations, "iterations")
}
```

Swap in `pkg/llm/anthropic` or `pkg/llm/gemini` to use another provider; see [LLM providers](https://www.goflowai.dev/docs/guide/llms).

### 6. Use the JavaScript SDK

`@nuulab/goflow` is published to GitHub Packages. Point the scope at it in `.npmrc` (`@nuulab:registry=https://npm.pkg.github.com`), then `npm install @nuulab/goflow`. See the [SDK docs](https://www.goflowai.dev/docs/sdk) for authentication.

```ts
import { GoFlowClient } from '@nuulab/goflow';

const client = new GoFlowClient({
  baseUrl: 'http://localhost:8080',
  apiKey: process.env.GOFLOW_API_KEY,
});

const { text } = await client.ai.generateText({
  model: 'openai/gpt-4o',
  prompt: 'Explain durable workflows in two sentences.',
});

const result = await client.agent('support').run('Summarize ticket #4821');
console.log(text, result.output);
```

## Packages

| Path | What it provides |
| --- | --- |
| `pkg/agent` | Agent runtime: tool loop, hooks, memory, multi-agent patterns |
| `pkg/tools` | Tool registry, toolkits, sandboxed filesystem and shell tools |
| `pkg/llm/openai`, `pkg/llm/anthropic`, `pkg/llm/gemini` | Provider clients with native tool calling, streaming, embeddings, and OpenAI media APIs (transcription, TTS, images) |
| `pkg/llm` | Ollama, Bedrock `ConverseStream`, OpenAI Responses (all with true streaming), Voyage AI embeddings, and presets (Groq, DeepSeek, xAI, Mistral, Together, Perplexity, Cohere) |
| `pkg/eval`, `pkg/rag` | Model comparisons, regression thresholds, pluggable `VectorStore` (`MemoryStore`, `PGVectorStore`, `QdrantStore`), `FileLoader`, smart chunkers, rerankers, and RRF |
| `pkg/postgres` | PostgreSQL state storage and schema migrations |
| `pkg/core` | The `LLM`, `ToolLLM`, `Embedder`, `Transcriber`, `SpeechSynthesizer`, `ImageGenerator`, and multimodal message interfaces |
| `pkg/ai`, `pkg/ai/cassette` | `GenerateText`, `StreamText`, `GenerateObject`, embeddings, `ToolLoopAgent` (`DynamicContext`, `DynamicTools`, compaction, guardrails), and record/replay cassette testing |
| `pkg/gateway` | `provider/model` routing, failover, BYOK and usage stats |
| `pkg/connect` | Connectors, installations, scoped tokens and webhook triggers |
| `pkg/workspace` | Filesystem-first durable agent sessions, skills and memory slots |
| `pkg/harness` | Coding agent harness: 4 core tools, JSONL session trees, JS extensions, RPC & SSE |
| `pkg/mcp` | MCP servers and clients, gateway mode |
| `pkg/mcp/toolhub`, `pkg/mcp/codemode`, `pkg/mcp/customtools` | Tool hub, sandboxed code mode, runtime custom tools |
| `pkg/memory` | Long-term memory engine, stores and REST handler |
| `pkg/trace` | Span recording, JSONL persistence, OTLP export, `/api/traces` |
| `pkg/console` | The embedded operations console |
| `pkg/workflow` | Workflow engine and durable runs, hooks and webhooks |
| `pkg/workflowkit` | Workflow Kit: actions, definitions, runs, tenant tokens, `/api/workflow-kit` |
| `pkg/queue`, `pkg/queue/pgqueue` | Redis/Dragonfly, in-memory, sharded and PostgreSQL job queues |
| `pkg/webhook` | Incoming webhooks that enqueue jobs or start workflows |
| `pkg/api` | HTTP and WebSocket server |
| `pkg/factory` | GoFlow Factory: missions, receipts, policy, sandbox and integrations |
| `pkg/version` | The running version, reported by `/health` and `goflow --version` |
| `cmd/goflow` | The `goflow` CLI and server (`goflow server`, `goflow worker`, `goflow scheduler`) |
| `cmd/server` | Standalone server configured by flags and env (`-mode all\|api\|worker\|scheduler`); the Docker entrypoint |
| `cmd/goflow-sandboxd`, `cmd/goflow-runner`, `cmd/goflow-agent-host`, `cmd/goflow-egress`, `cmd/goflow-modelgw`, `cmd/goflow-laya`, `cmd/goflow-sentinel` | Factory binaries |
| `playbooks/factory` | The factory playbook: stages, templates, deploy files, examples and scaffolder |
| `sdk/go`, `sdk/rust` | Go and async Rust HTTP clients |
| `sdk/js` | `@nuulab/goflow`, the TypeScript/JavaScript client |
| `sdk/workflow-kit` | `@nuulab/workflow-kit`, the embeddable Workflow Kit editor |
| `desktop` | Desktop shell (Wails) that wraps the console |

## Documentation

The docs site source lives in [`docs/`](docs/README.md); run it locally with `cd docs && pnpm install && pnpm dev`. The pages render on GitHub too:

- **Start:** [What is GoFlow](https://www.goflowai.dev/docs/guide/what-is-goflow) · [Getting started](https://www.goflowai.dev/docs/guide/getting-started) · [Installation](https://www.goflowai.dev/docs/guide/installation)
- **AI platform:** [Agents](https://www.goflowai.dev/docs/guide/agents) · [Tools](https://www.goflowai.dev/docs/guide/tools) · [AI SDK](https://www.goflowai.dev/docs/guide/ai-sdk) · [Gateway](https://www.goflowai.dev/docs/guide/gateway) · [Connect](https://www.goflowai.dev/docs/guide/connect) · [Workspace](https://www.goflowai.dev/docs/guide/workspace) · [Memory](https://www.goflowai.dev/docs/guide/memory)
- **MCP:** [MCP](https://www.goflowai.dev/docs/guide/mcp) · [Tool hub and code mode](https://www.goflowai.dev/docs/guide/tool-hub)
- **Execution:** [Workflows](https://www.goflowai.dev/docs/guide/workflows) · [Durable workflows](https://www.goflowai.dev/docs/guide/durable-workflows) · [Queues](https://www.goflowai.dev/docs/guide/queues) · [Workflow Kit](https://www.goflowai.dev/docs/guide/workflow-kit)
- **Observability:** [Tracing](https://www.goflowai.dev/docs/guide/tracing) · [Console](https://www.goflowai.dev/docs/guide/console)
- **Factory:** [GoFlow Factory](https://www.goflowai.dev/docs/guide/factory) · [Playbook](https://www.goflowai.dev/docs/guide/factory-playbook)
- **Production:** [Deployment](https://www.goflowai.dev/docs/guide/deployment)
- **Reference:** [CLI](https://www.goflowai.dev/docs/cli) · [JavaScript SDK](https://www.goflowai.dev/docs/sdk) · [REST API](https://www.goflowai.dev/docs/api/rest)

## Changelog and versioning

See [CHANGELOG.md](CHANGELOG.md) for what changed in each release. The Go module, server, console, CLI and SDKs share one version number. The [versioning policy](https://www.goflowai.dev/docs/changelog/versioning) explains how releases are numbered. Check the [0.5 upgrade guide](https://www.goflowai.dev/docs/changelog/upgrade-0-5) for breaking changes and migration steps.

## Contributing

Bug reports, questions and pull requests are welcome on [GitHub](https://github.com/nuulab/goflow). Before opening a pull request, run `go build ./...` and `go test ./...` (tests that need Redis or API keys skip themselves).

## License

[MIT](LICENSE) © 2026 Nuulab

<p align="center">
  <img src=".github/assets/gopher-run.svg" alt="The GoFlow pixel gopher, running" width="96"><br>
  <sub>Built and maintained by <a href="https://nuulab.com">Nuulab</a>.</sub>
</p>

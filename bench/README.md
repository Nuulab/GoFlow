# GoFlow framework benchmarks

Reproducible measurements of **framework overhead** for GoFlow and other AI
agent/workflow frameworks. They feed the "How GoFlow compares" section of the
docs homepage. Only numbers measured here are published. Nothing is estimated,
and no vendor numbers are quoted.

```bash
./run.sh            # build/install everything, run, write results/<date>-<os>-<cpu>.json
./run.sh --quick    # smoke run: 30 iterations, 1 repetition
./run.sh --only goflow,eino
./export-docs.sh    # copy the newest results file to docs/lib/bench-results.json
```

Requirements: Go 1.26+, Node.js 20+ with npm, and Python 3.11+ (`python3.14` is
used if present; override with `PYTHON=/path/to/python`). Nothing is installed
globally. Each runner has its own environment inside its directory:

| Runner | Directory | Environment | Pinned versions (all released on or before 2026-11-23) |
| --- | --- | --- | --- |
| GoFlow | `goflow/` | own `go.mod`, `replace` to the repo root (benchmarks the working tree) | n/a (working tree; commit recorded in results) |
| Eino | `eino/` | own `go.mod` / `go.sum` | `github.com/cloudwego/eino v0.9.23` (2026-11-09) |
| langchaingo | `langchaingo/` | own `go.mod` / `go.sum` | `github.com/tmc/langchaingo v0.1.15` (2026-10-05) |
| Vercel AI SDK | `vercel-ai/` | `node_modules/` from `package-lock.json` (`npm ci`) | `ai 7.0.179` (2026-11-20), `zod 4.6.7` |
| LangChain v1 / LangGraph | `langgraph/` | `.venv/` from hash-locked `requirements.txt` | `langgraph 1.2.24`, `langchain 1.5.2`, `langchain-core 1.8.4` (full lock generated with `uv pip compile --exclude-newer 2026-11-23`) |

## What is measured

Every runner implements the same tasks with the framework's own idiomatic API
and an **in-process mocked model**: no network, no tokens, zero model latency.
The mock decides its reply from the conversation it receives (it counts the tool
results it already holds), so every framework runs the same conversation and
the framework does all of its normal work: building requests, validating tool
input, executing tools, appending messages, and checking stop conditions.

| Task | What it does | GoFlow | Eino | langchaingo | Vercel AI SDK | LangChain / LangGraph |
| --- | --- | --- | --- | --- | --- | --- |
| `agent_loop` | One prompt; the model asks for one tool call per turn for 10 turns, then answers (11 model calls, 10 tool runs). | `ai.GenerateText` | `flow/agent/react` | `agents.Executor` + OneShot agent | `generateText` + `MockLanguageModelV4` | `langchain.agents.create_agent` + fake `BaseChatModel` |
| `fanout_0ms` | One model turn returns **100 tool calls**; the framework runs them, joins the results, and the model answers. Tools return immediately. | same | same | n/a¹ | same | same |
| `fanout_10ms` | Same, but each tool waits 10 ms (simulated I/O). Concurrent execution takes about 10 ms; one call at a time takes about 1 s. | same | same | n/a¹ | same | same |
| `workflow` | 10-step sequential pipeline; each step increments a counter. In memory, no persistence. | `workflow.Engine` | `compose.Chain` | n/a² | n/a³ | `StateGraph` (no checkpointer) |
| `queue` | Enqueue 10,000 no-op jobs on an in-memory queue and drain them with `GOMAXPROCS` workers. | `queue.MemoryQueue` + `Worker` | n/a | n/a | n/a | n/a⁴ |
| cold start | Fresh process until it prints the result of one `agent_loop`. Median of 15 launches after one discarded launch (warm OS file cache). | binary | binary | binary | `node bench.mjs` | `python -I bench.py` |
| memory | `rss_after_warmup_kb`: RSS from `ps` right after `agent_loop`. `peak_rss_kb`: max RSS from `getrusage` over the whole run. | | | | | |
| footprint | Go: size of the benchmark binary (`-trimpath`, and stripped with `-ldflags='-s -w'`). Node/Python: apparent size of the installed dependencies (`node_modules`, venv `lib/`). | | | | | |

¹ langchaingo's `agents.Executor` runs one action per model turn; there is no
parallel tool fan-out. ² langchaingo has no workflow engine. ³ The `ai` package
has no workflow primitive. Vercel's durable workflows are a separate product
(Workflow SDK) and are not benchmarked. ⁴ LangGraph's background runs are a
feature of the commercial Agent Server, not the open-source library.

**Timing.** Each runner times every complete task run with the runtime's
monotonic clock (`time.Now`, `performance.now`, `perf_counter_ns`). Per
repetition: `warmup` untimed runs (50 by default; this also lets V8 JIT-compile
the hot path), then `iterations` timed runs (200 by default). The harness runs
each runner 3 times, and the results file reports the median across repetitions
of each statistic (median, p95, mean, min). `fanout_10ms` uses
`max(5, iterations/20)` runs and 1 warm-up because each run sleeps.

## Fairness notes: what these numbers do and don't mean

- **This is overhead, not end-to-end latency.** A real model call takes hundreds
  of milliseconds to seconds, which dwarfs every number here. Overhead matters
  for throughput per instance, for fan-out, for tight loops (evals, simulations)
  and for cold start on serverless.
- **Runtimes differ.** Go is compiled; Node and Python are not. Much of the gap
  between the Go frameworks and the others is the language runtime, not the
  framework design. The comparison is still useful, because the runtime comes
  with the framework you pick.
- **Fan-out concurrency.** GoFlow bounds a step's parallel tool calls
  (`ToolConcurrency`, default 16) to protect rate-limited tools. The other
  harnesses run all calls at once (`Promise.all`, `asyncio.gather`), so the
  GoFlow runner sets `ToolConcurrency` to the call count for `fanout_*`. With
  the default, 100 calls × 10 ms take about 70 ms (7 waves).
- **Idiomatic, not tuned.** Each runner uses the API the framework's docs lead
  with, with default settings. No framework was tuned, and none was put at a
  disadvantage on purpose. For example, LangGraph runs synchronously (`invoke`
  with sync tools); its async API may behave differently, especially in
  `fanout_10ms`, where sync tools share a thread pool.
- **Different amounts of work.** The frameworks don't do identical work per
  step. The Vercel AI SDK validates tool input with Zod and keeps rich step
  objects. LangChain runs middleware and callback machinery. langchaingo's agent
  formats and parses a text (ReAct) prompt, while GoFlow, Eino, Vercel and
  LangChain use native tool-call messages. Those costs are part of each
  framework, so they are included.
- **`fanout_10ms` tests concurrency.** It shows whether a framework runs one
  turn's tool calls concurrently. On the run committed here, GoFlow's
  `ai.GenerateText` ran them one at a time (about 100 × 10 ms). That is a real
  limitation of the GoFlow code that was measured, not a harness artifact.
- **Workflow tasks compare different kinds of tool.** GoFlow's workflow engine
  tracks run state, status, compensation and signal bookkeeping even without
  persistence. Eino's `compose.Chain` is a compiled function graph. LangGraph
  merges channel state on every step. None of them write to disk in this task.
- **Memory and footprint are coarse.** RSS includes the runtime itself, and
  `peak_rss_kb` covers the whole run, including the fan-out tasks.
  Node/Python "footprint" is installed dependency size, not a deployable bundle.
  Tree-shaking or bundling would shrink the Node number.
- **Machine noise.** Close other work before running. The harness records CPU,
  RAM, OS, runtime versions and the load average at the start and end of the
  run, so readers can judge.

## Not measured (and why)

| Framework | Reason |
| --- | --- |
| Langflow | A visual-builder server (FastAPI + UI); flows run over HTTP, so an in-process mocked-model loop would not measure the same thing. |
| Temporal | Needs a server (or the dev server) and has no in-process agent loop; overhead is dominated by server round-trips. |
| Inngest | Functions run through the Inngest server (dev server or cloud) over HTTP; no in-process equivalent of these tasks. |
| Genkit, Mastra | No runner written yet. Contributions welcome: add `bench/<name>/` that prints the same JSON schema and register it in `harness.py`. |
| LangChain.js | The Python runner covers LangChain/LangGraph; a JS runner would need its own fake model. |

## Output schema

Each runner prints one JSON object:

```jsonc
{
  "framework": "goflow", "name": "GoFlow", "version": "…", "runtime": "go1.26.1",
  "tasks": {
    "agent_loop": { "unit": "us", "n": 200, "median": 0, "p95": 0, "mean": 0, "min": 0, "max": 0 },
    "workflow":   { "skipped": "reason" }          // when a framework has no equivalent
  },
  "memory": { "rss_after_warmup_kb": 0, "peak_rss_kb": 0 }
}
```

With `--coldstart`, a runner does one `agent_loop` and prints `{"coldstart": true, …}`.
`harness.py` combines the runners' output, the machine specs and the methodology
into `results/<date>-<os>-<cpu>.json`. The raw per-repetition output is kept in
`raw_runs`. `export-docs.sh` writes a trimmed copy to
`docs/lib/bench-results.json` for the homepage.

## Running a single runner

```bash
cd goflow && go test -bench . -benchmem     # standard Go benchmarks for the same tasks
cd goflow && go build -o bin/goflow-bench . && ./bin/goflow-bench -iters 200
cd vercel-ai && npm ci && node bench.mjs --iters 200
cd langgraph && python3 -m venv .venv && .venv/bin/pip install --no-deps --require-hashes -r requirements.txt && .venv/bin/python -I bench.py
```

On macOS external drives formatted as exFAT, `._*` AppleDouble files can break
Go, npm and pip metadata. `run.sh` deletes them after each install step.

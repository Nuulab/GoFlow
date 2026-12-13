# Running the GoFlow platform

## Start a local server

Use Go 1.26 or newer. From this checkout, build the CLI and start it in a directory you intend to use as the agent workspace. The server can listen on all interfaces. Keep the credentials private.

```sh
go install ./cmd/goflow
export GOFLOW_API_KEY="$(openssl rand -hex 32)"
export GOFLOW_CONSOLE_PASSWORD="$(openssl rand -hex 24)"
export GOFLOW_HARNESS=1
goflow server
```

Open [the console](http://localhost:8080/console/) and use the generated console password. Harness is opt-in and defaults to the safe profile. The console supports coding prompts, saved workspace conversations, memory by user ID, connector registration and the Workflow Kit editor. The coding view shows new replies for the current visit.

With no provider credentials, the server uses a stub that can exercise the API. To use a running Ollama instance, set the following before starting GoFlow. Substitute a model you have installed.

```sh
export GOFLOW_LLM_PROVIDER=ollama
export GOFLOW_LLM_MODEL=llama3.2
export GOFLOW_LLM_BASE_URL=http://localhost:11434
```

In a shell with the same API key, try a generation and check readiness.

```sh
curl -fsS http://localhost:8080/ready
curl -fsS -H "Authorization: Bearer $GOFLOW_API_KEY" \
  -H 'Content-Type: application/json' -d '{"prompt":"What is 2 + 2?"}' \
  http://localhost:8080/api/ai/generate
```

## Models and data

Set `GOFLOW_LLM_PROVIDER` and `GOFLOW_LLM_MODEL` or the corresponding `llm.provider` and `llm.model` in [the configuration file](config.example.yaml). `GOFLOW_LLM_BASE_URL` and `GOFLOW_LLM_API_KEY` override provider defaults where supported.

| Provider | Configuration |
| --- | --- |
| `openai`, `anthropic`, `gemini` | The server checks `OPENAI_API_KEY`, `ANTHROPIC_API_KEY`, then `GEMINI_API_KEY` or `GOOGLE_API_KEY` when no provider is selected. |
| `azure` | Set the model to the deployment name. Set `AZURE_OPENAI_ENDPOINT`, `AZURE_OPENAI_API_KEY` and optionally `AZURE_OPENAI_API_VERSION`. |
| `vertex` | Supply the publisher URL ending in `/publishers/google` as the base URL and provide `GOOGLE_OAUTH_ACCESS_TOKEN`. The caller manages token renewal. |
| `openrouter` | Set the model and `OPENROUTER_API_KEY`. |
| `ollama` | Supply a local model name. The client appends `/api/chat` to the base URL. |
| `bedrock` | Supply a model ID, AWS region and credentials through the AWS SDK configuration chain. Requests use signed Converse calls. |
| `responses` | Set the model and `OPENAI_API_KEY` for the OpenAI Responses endpoint. |
| `groq`, `deepseek`, `xai`, `mistral`, `together`, `perplexity`, `cohere` | OpenAI-compatible presets with provider defaults (`GROQ_API_KEY`, `DEEPSEEK_API_KEY`, `XAI_API_KEY`, `MISTRAL_API_KEY`, `TOGETHER_API_KEY`, `PERPLEXITY_API_KEY`, `COHERE_API_KEY`). Use `llm.NewVoyageEmbedder` for Voyage AI embeddings. |

All native adapters — including Ollama (`/api/chat` NDJSON), AWS Bedrock (`ConverseStream`), and OpenAI Responses (SSE) — support incremental streaming via `StreamWithTools` and `StreamChat`, emitting text, reasoning, and tool-argument deltas where supported by the provider. Replayable provider requests can retry twice on HTTP 408, 429 and 5xx before a stream begins. A Retry-After beyond 30 seconds returns control to the caller. Go callers can inspect `*core.ProviderError` with `errors.As`.

Media generation and speech interfaces live in [pkg/core/media.go](pkg/core/media.go) (`core.Transcriber`, `core.SpeechSynthesizer`, `core.ImageGenerator`), implemented on `pkg/llm/openai` and exposed at `POST /api/ai/transcribe`, `POST /api/ai/speech`, and `POST /api/ai/images`.

Use `messages` in place of a simple prompt for multimodal input. A user message can include ordered `parts` of type `text`, `image`, `audio` or `file`. Use a provider-supported URL or supply `mime` and base64 `data` without a data URI prefix. Model support varies.

```json
{
  "messages": [{
    "role": "user",
    "content": "Describe this chart.",
    "parts": [{"type": "image", "url": "https://example.org/chart.png"}]
  }]
}
```

Model-specific controls include `prompt_cache`, `thinking_budget` and `reasoning_effort`. Embedding requests accept `dimensions`. In Go, use keyed literals for the expanded message and usage structs.

- [Guardrails](pkg/ai/guardrails.go) run on generation text. Set `GOFLOW_MASK_PII=1` for email and US SSN patterns or supply a Go regular expression in `GOFLOW_BLOCK_PATTERN`. Output checks buffer streamed text before release. Binary attachments and arbitrary application data require separate handling.
- [Evaluations](pkg/eval/eval.go) compare a dataset against model variants using `eval.Exact`, `eval.Judge` or a custom grader. `eval.Compare` reports scores, latency and estimated token costs and returns an error below the requested mean score.
- [Retrieval](pkg/rag/rag.go) uses a pluggable `rag.VectorStore` (in-memory default, [PGVectorStore](pkg/rag/pgvector.go), or HTTP [QdrantStore](pkg/rag/qdrant.go)) with `core.Embedder`. Load local files via [FileLoader](pkg/rag/loaders.go) (`LoadGlob` with `**`, Markdown, HTML, CSV), split with `RecursiveChunk` or `MarkdownChunk`, fuse lists with `ReciprocalRankFusion`, and rerank with `CohereReranker` or `VoyageReranker`.
- [Dynamic agent primitives](pkg/ai/dynamic.go) add `DynamicContext` (auto-RAG via `rag.Index.AsContextRetriever`), `DynamicTools` (embedding-based top-K tool selection with pinned tools), and token-budgeted conversation `Compaction` to `ai.ToolLoopAgent`.
- [Cassette testing](pkg/ai/cassette/cassette.go) records and replays LLM HTTP traffic (scrubbing secret headers) and `core.ToolLLM` turns offline for deterministic CI tests.
- [MCP](pkg/mcp/client.go) exposes resources, prompts and tool notifications. Use `ConnectWithOptions` for roots, SDK sampling and elicitation callbacks, and an OAuth handler. HTTP notifications use the SDK's stream transport. A terminated stdio process requires a new connection.

## Share jobs and state with PostgreSQL

Point each process at the same existing database. PostgreSQL takes precedence over Redis. The server initializes the schemas at startup, or you can run migrations explicitly.

```sh
export GOFLOW_DATABASE_URL='postgres://localhost/goflow'
goflow db migrate
goflow db status
goflow server --mode api
# In a second shell with the same database and model settings
goflow worker
```

The API reads PostgreSQL job status directly, including completions by separate workers. Workflow snapshots, Workflow Kit state and traces also use PostgreSQL. Run a single active Workflow Kit instance because its index loads at startup. Agent and workflow list views support `q`, `status`, `offset` and `limit`. Their in-process registries remain local. Trace files also remain on disk.

`goflow db status` reports the state table version. Stop writers before running `goflow db rollback`. It removes only an empty state table, refuses to discard saved state and leaves queue tables intact.

**Connect encryption is opt-in.** Generate a key once with `openssl rand -base64 32`. Save it in your secret manager and supply the same value as `GOFLOW_CONNECT_KEY` to every server and CLI process. Losing it prevents decryption. With a key, Connect uses AES-256-GCM for its PostgreSQL snapshot or, without PostgreSQL, its local file on the next write. Without a key, Connect keeps using its existing file storage. The database snapshot is independent of the file. Back up existing installations before switching stores.

## Access and monitoring

`GOFLOW_API_KEY` and authenticated console sessions have administrative access. Add scoped bearer keys by setting `GOFLOW_API_KEYS` to a JSON object. For example, generate a separate key for a client before starting the server.

```sh
client_key="$(openssl rand -hex 32)"
export GOFLOW_API_KEYS="{\"$client_key\":{\"routes\":[\"GET /api/agents\",\"POST /api/ai/generate\"],\"rpm\":30,\"tokens_per_day\":100000}}"
```

Use exact method and path pairs or a path ending in `/*`. For OIDC, set an HTTPS `GOFLOW_OIDC_ISSUER`, `GOFLOW_OIDC_AUDIENCE` and `GOFLOW_OIDC_SUBJECTS` with the same grant format keyed by subject ID.

Rate and budget counters are per process. Daily accounting uses UTC and provider-reported usage on POST requests to `/api/ai/generate`, `/api/ai/stream`, `/api/ai/embed` and `/api/gateway/generate`. Set both `usd_per_day` and `usd_per_1k` for an estimated spend limit. A metered principal can run one such request at a time. The last request can exceed the limit. Restarting the process or replacing grants resets counters. Use external accounting for shared or strict billing limits.

For tenant isolation, embed [api.Access](pkg/api/access.go) with a separately provisioned handler and storage for each tenant. Pass the handlers to `api.NewAccess`, assign `Grant.Tenant` in `ReplaceKeys`, then configure shared limits with `SetTenantLimits`. The stock server denies named tenants without configured handlers.

Set `GOFLOW_WEBHOOKS` to a JSON array before startup. Each entry needs a unique path, secret and action. For example, use the following shape with a private random secret.

```json
[{"id":"summary","path":"/summary","secret":"REPLACE_ME","action":"enqueue_job","job_type":"ai_generate"}]
```

POST a JSON body such as `{"prompt":"Summarize the release"}` to `/webhooks/summary`. Send `X-Webhook-Signature` containing `sha256=` followed by the hex HMAC-SHA256 of the exact body bytes using the configured secret. This endpoint accepts signed requests without the administrator key. For a workflow, use `start_workflow` with `workflow_id`. The authenticated `GET /api/webhooks` omits secrets.

Scrape `GET /metrics` with a bearer key that grants access to it. `/health` and `/ready` are public. For OTLP/gRPC, set `OTEL_EXPORTER_OTLP_ENDPOINT` to a collector URL and `OTEL_EXPORTER_OTLP_PROTOCOL=grpc`. Set `GOFLOW_TRACE_SAMPLE_RATE` between 0 and 1 to sample exports. Optional `GOFLOW_TRACE_KEEP_ERRORS=1` and `GOFLOW_TRACE_KEEP_SLOW=2s` retain additional spans using bounded buffers.

## Clients and releases

- Follow the [async Rust example](sdk/rust/README.md) or import `github.com/nuulab/goflow/sdk/go` and call `goflow.New(baseURL, key)`. Both clients expose typed JSON methods and generic requests. Use the JavaScript SDK for SSE.
- [OpenAPI 3.1](sdk/openapi.json) covers 23 JSON operations and is served at `/openapi.json`. After installing dependencies with `pnpm --dir sdk/js install --frozen-lockfile`, run `make openapi` to regenerate the document and TypeScript types. The Rust and Go clients are maintained by hand.
- Run `make ui` to build Workflow Kit before the embedded console. Run `make rust` for Rust unit tests. CI also exercises the Rust client against a disposable Go server with the stub provider.
- [Distribution](.github/workflows/distribution.yml) defaults to a snapshot. Publishing requires an explicit selection and a version tag. GitHub Releases and GHCR use the workflow token. Homebrew additionally needs `HOMEBREW_TAP_TOKEN` for the configured tap.
- [Package publishing](.github/workflows/publish.yml) retains GitHub Packages on release creation. Public npm publishing requires a manual run with `publish_public`, a tag matching both package versions and `NPM_TOKEN`. The Rust crate is available locally by path.

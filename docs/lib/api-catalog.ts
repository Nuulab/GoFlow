// Catalog of every HTTP endpoint exposed by the GoFlow API server
// (pkg/api/server.go `Handler()` and pkg/api/mcp.go). Shapes mirror the Go
// handlers and the JSON tags of the structs they serialize. Used by
// <ApiPlayground />.
import { BUILD_VERSION } from './version';
import type { ApiEndpoint, ApiGroup } from './api-types';

export const apiGroups: ApiGroup[] = [
  {
    id: 'health',
    title: 'Health',
    description: 'Liveness probe for load balancers and orchestrators.',
  },
  {
    id: 'agents',
    title: 'Agents',
    description: 'Create, run, stream, stop, and reset managed ReAct agents.',
  },
  {
    id: 'workflows',
    title: 'Workflows',
    description: 'Start workflow runs, pause and resume them, send signals, resume hooks, and stream step output.',
  },
  {
    id: 'ai',
    title: 'AI SDK',
    description: 'Text generation, structured output, streaming, and embeddings via pkg/ai.',
  },
  {
    id: 'gateway',
    title: 'AI Gateway',
    description: 'Multi-provider routing with failover, per-provider health, latency, and cost stats.',
  },
  {
    id: 'connect',
    title: 'Connect',
    description: 'Managed OAuth / API-key / MCP connectors, installations, project links, tokens, and triggers.',
  },
  {
    id: 'workspace',
    title: 'Workspace',
    description: 'Durable filesystem-first agent sessions, skills, and principal-scoped memory.',
  },
  {
    id: 'queue',
    title: 'Queue & Jobs',
    description: 'Enqueue jobs (optionally delayed), inspect them, retry them, and read queue and worker statistics.',
  },
  {
    id: 'dlq',
    title: 'Dead-Letter Queue',
    description: 'Inspect, retry, and purge jobs that exhausted their retries.',
  },
  {
    id: 'events',
    title: 'Events',
    description: 'Execution event feed for jobs and workflows.',
  },
  {
    id: 'settings',
    title: 'Settings & Channels',
    description: 'Runtime server settings and pub/sub channel publishing.',
  },
  {
    id: 'tools',
    title: 'Tools',
    description: 'Search, describe, call, batch, and script every tool the server exposes, and manage custom tool definitions.',
  },
  {
    id: 'mcp',
    title: 'MCP',
    description: 'The Streamable HTTP MCP endpoint and the upstream MCP servers whose tools the server re-exports.',
  },
  {
    id: 'memory',
    title: 'Memory',
    description: 'Long-term fact extraction, hybrid vector/keyword recall, and temporal history via pkg/memory.',
  },
  {
    id: 'traces',
    title: 'Traces',
    description: 'Search traces and spans, inspect full span trees, export OTLP, and subscribe over SSE.',
  },
  {
    id: 'workflow-kit',
    title: 'Workflow Kit',
    description: 'Multi-tenant user-defined workflows, action catalogs, durable runs, webhooks, and tenant tokens.',
  },
  {
    id: 'factory',
    title: 'Factory',
    description: 'Software factory projects, work orders, autonomous missions, Ed25519 receipts, and human approvals.',
  },
  {
    id: 'harness',
    title: 'Coding Harness',
    description: 'Minimalist coding-agent sessions with 4 core tools, JSONL session trees, model hot-swap, and SSE.',
  },
];

// ---------------------------------------------------------------------------
// Shared example values
// ---------------------------------------------------------------------------

const TS = '2026-12-07T10:15:00Z';
const TS1 = '2026-12-07T10:15:01.120Z';
const TS2 = '2026-12-07T10:15:02.418Z';
const JOB_ID = '9f2c4e1ab7d34c0f8e6a1b2c3d4e5f60';
const WF_RUN = 'order-process-1765102500000000000-1';

const jobRecord = {
  id: JOB_ID,
  type: 'send_email',
  name: 'send_email',
  payload: { to: 'ada@example.com', subject: 'Welcome' },
  priority: 5,
  created_at: TS,
  attempts: 0,
  max_retries: 3,
  metadata: { tenant: 'acme' },
  status: 'pending',
};

const completedJob = {
  ...jobRecord,
  status: 'completed',
  started_at: TS1,
  completed_at: TS2,
  updated_at: TS2,
  duration_ms: 1298,
  worker_id: 'worker-1',
};

const workflowRecord = {
  id: WF_RUN,
  name: 'order-process',
  status: 'running',
  current_state: 'started',
  current_step: 0,
  states: ['started', 'running', 'completed'],
  started_at: TS,
  created_at: TS,
  input: { orderId: 42 },
};

const usage = { input_tokens: 18, output_tokens: 42, total_tokens: 60 };

const generateText = 'GoFlow is a Go framework for building AI agents, durable workflows, and job queues.';

const generateResponse = {
  text: generateText,
  output: null,
  raw_json: null,
  steps: [
    {
      step_number: 1,
      text: generateText,
      finish_reason: 'stop',
      usage,
    },
  ],
  tool_calls: null,
  tool_results: null,
  usage,
  finish_reason: 'stop',
  stopped_by: 'completed',
  pending_approvals: null,
  model: 'openai/gpt-4o-mini',
};

const providerStats = {
  requests: 12,
  successes: 11,
  failures: 1,
  avg_latency_ms: 842.5,
  total_tokens: 9312,
  estimated_cost_usd: 0.04656,
  cooldown_until: '0001-01-01T00:00:00Z',
  last_error: 'openai: 429 Too Many Requests',
  last_updated: TS,
};

const connector = {
  ref: 'github/gh-app',
  id: 'conn_3f9a1c27b84e5d60',
  name: 'gh-app',
  provider: 'github',
  auth_type: 'oauth2',
  default_scopes: ['repo', 'read:org'],
  created_at: TS,
};

// Triggers are always returned redacted: signing_secret is never sent back.
const trigger = {
  id: 'trig_a41c9e07d2b35f18',
  connector_ref: 'github/gh-app',
  event: 'push',
  environment: 'production',
  path: '/hooks/gh',
  has_signing_secret: true,
};

const installation = {
  id: 'inst_7c1e0a93f25b4d68',
  connector_ref: 'github/gh-app',
  subject: { type: 'user', id: 'user-7' },
  access_token: '',
  token_type: 'Bearer',
  scopes: ['repo'],
  expires_at: '2026-12-07T18:15:00Z',
};

const turnRecord = {
  index: 0,
  principal: 'user-7',
  user_message: 'Remember that I prefer concise answers.',
  assistant: 'Noted. I will keep answers concise.',
  steps: [
    {
      step_number: 1,
      text: 'Noted. I will keep answers concise.',
      finish_reason: 'stop',
      usage: { input_tokens: 220, output_tokens: 12, total_tokens: 232 },
    },
  ],
  usage: { input_tokens: 220, output_tokens: 12, total_tokens: 232 },
  started_at: TS,
  completed_at: TS2,
};

const agentInfo = {
  id: 'assistant',
  status: 'idle',
  max_iterations: 10,
  created_at: TS,
  last_run_at: TS2,
};

const agentIdParam = {
  name: 'id',
  in: 'path' as const,
  required: true,
  description: 'Agent ID. Unknown IDs are auto-created by /run and /stream.',
  example: 'assistant',
};

const workflowRunParam = {
  name: 'id',
  in: 'path' as const,
  required: true,
  description: 'Workflow run (instance) ID returned by the start endpoint.',
  example: WF_RUN,
};

const jobIdParam = {
  name: 'id',
  in: 'path' as const,
  required: true,
  description: 'Job ID.',
  example: JOB_ID,
};

const toolNameParam = {
  name: 'name',
  in: 'path' as const,
  required: true,
  description: 'Qualified tool name, `<source>.<tool>` (for example `goflow.queue_stats` or `custom.weather`).',
  example: 'goflow.queue_stats',
};

const definitionNameParam = {
  name: 'name',
  in: 'path' as const,
  required: true,
  description: 'Custom tool name (lowercase snake_case, without the `custom.` prefix).',
  example: 'weather',
};

const weatherDefinition = {
  name: 'weather',
  description: 'Current weather for a city.',
  kind: 'http',
  input_schema: {
    type: 'object',
    properties: { city: { type: 'string' } },
    required: ['city'],
  },
  read_only: true,
  http: {
    method: 'GET',
    url: 'https://api.weather.example.com/v1/current',
    query: { q: '{{city}}' },
    headers: { Authorization: 'Bearer {{env.WEATHER_API_KEY}}' },
    select: ['temp_c', 'condition.text'],
  },
};

const upstreamStatus = {
  config: {
    name: 'github',
    command: 'npx',
    args: ['-y', '@modelcontextprotocol/server-github'],
    env: { GITHUB_PERSONAL_ACCESS_TOKEN: '••••' },
  },
  connected: true,
  server: 'github-mcp-server 0.6.0',
  tools: 26,
};

// ---------------------------------------------------------------------------
// Endpoints
// ---------------------------------------------------------------------------

export const apiEndpoints: ApiEndpoint[] = [
  // ===== Health =====
  {
    id: 'health.check',
    group: 'health',
    method: 'GET',
    path: '/health',
    summary: 'Health check',
    description:
      'Returns `{"status":"ok"}` whenever the HTTP server is up. Never requires the API key. Does not check Redis, the LLM, or the queue.',
    response: { status: 'ok' },
  },

  // ===== Agents =====
  {
    id: 'agents.list',
    group: 'agents',
    method: 'GET',
    path: '/api/agents',
    summary: 'List agents',
    description:
      'Lists all managed agents held in server memory, oldest first. `last_run_at` is omitted for agents that have never run.',
    response: { agents: [agentInfo] },
    sdk: 'const agents = await client.listAgents();',
  },
  {
    id: 'agents.create',
    group: 'agents',
    method: 'POST',
    path: '/api/agents',
    summary: 'Create an agent',
    description:
      'Creates a managed agent using the server LLM, tool registry, and `verbose_logging` setting. `max_iterations` overrides the server `max_iterations` setting for this agent. If `id` is omitted an ID like `agent-<nanos>-<seq>` is generated; an empty body is accepted. Returns 201 with the agent, 409 if the ID already exists, and 400 for a negative `max_iterations` or an ID containing `/`.',
    body: { id: 'assistant', max_iterations: 8 },
    response: { id: 'assistant', status: 'idle', max_iterations: 8, created_at: TS },
    sdk: "const agent = await client.createAgent('assistant');",
  },
  {
    id: 'agents.get',
    group: 'agents',
    method: 'GET',
    path: '/api/agents/:id',
    summary: 'Get an agent',
    description: 'Returns the agent status. `last_run_at` is omitted until the first run. 404 if the agent does not exist.',
    params: [agentIdParam],
    response: agentInfo,
    sdk: "const info = await client.agent('assistant').status();",
  },
  {
    id: 'agents.delete',
    group: 'agents',
    method: 'DELETE',
    path: '/api/agents/:id',
    summary: 'Delete an agent',
    description:
      'Removes the agent from server memory and cancels its in-flight run, if any (that run then fails with 409). 404 if the agent does not exist.',
    params: [agentIdParam],
    response: { deleted: 'assistant' },
    sdk: "await client.agent('assistant').delete();",
  },
  {
    id: 'agents.run',
    group: 'agents',
    method: 'POST',
    path: '/api/agents/:id/run',
    summary: 'Run a task',
    description:
      'Runs a task synchronously and returns when the agent finishes. Auto-creates the agent if it does not exist. `timeout` is in seconds; when omitted, the `default_timeout` setting applies (300 seconds by default). 400 without `task` or with a negative `timeout`; 409 while the agent is already running. A failed run returns the same body with `success: false`, `error`, and any partial `output` / `iterations`, with status 504 when the run timed out, 409 when it was stopped (`/stop`, DELETE) or the client disconnected, and 502 for every other failure (LLM or tool error, or `max_iterations` reached without a final answer).',
    params: [agentIdParam],
    body: { task: 'What is 15% of 240?', timeout: 60 },
    response: {
      output: '15% of 240 is 36.',
      iterations: 2,
      success: true,
    },
    sdk: "const result = await client.agent('assistant').run('What is 15% of 240?', 60);",
  },
  {
    id: 'agents.stream',
    group: 'agents',
    method: 'POST',
    path: '/api/agents/:id/stream',
    summary: 'Run a task (SSE)',
    description:
      'Same request as /run, streamed as Server-Sent Events while the agent works. Each frame is an agent `RunEvent`: `start` (`content` = task), `token` (LLM output chunks, raw ReAct JSON included), `thought`, `tool_call` (`tool`, `input`), `tool_result` (`tool`, `output`, `error`), `step` (`content` = observation), then exactly one terminal frame: `done` (adds `output` and `iterations`) or `error` (adds `status`, the HTTP status /run would have returned, and `iterations`). Every frame carries `iteration` (omitted before the first step) and `time`. Validation errors and 409 (already running) are returned as JSON before the stream starts. The SDK `runStream` yields the final answer; `streamEvents` yields every frame.',
    params: [agentIdParam],
    body: { task: 'Summarize the GoFlow README in one sentence.' },
    stream: 'sse',
    streamEvents: [
      { type: 'start', content: 'Summarize the GoFlow README in one sentence.', time: TS },
      { type: 'token', iteration: 1, content: '{"action":"final_answer",', time: '2026-12-07T10:15:00.412Z' },
      {
        type: 'token',
        iteration: 1,
        content: '"action_input":"GoFlow is a Go framework for building AI agents, workflows, and job queues."}',
        time: '2026-12-07T10:15:00.533Z',
      },
      {
        type: 'step',
        iteration: 1,
        content: 'GoFlow is a Go framework for building AI agents, workflows, and job queues.',
        time: '2026-12-07T10:15:00.534Z',
      },
      {
        type: 'done',
        content: 'GoFlow is a Go framework for building AI agents, workflows, and job queues.',
        output: 'GoFlow is a Go framework for building AI agents, workflows, and job queues.',
        iterations: 1,
        time: '2026-12-07T10:15:00.534Z',
      },
    ],
    response: {
      type: 'done',
      content: 'GoFlow is a Go framework for building AI agents, workflows, and job queues.',
      output: 'GoFlow is a Go framework for building AI agents, workflows, and job queues.',
      iterations: 1,
      time: '2026-12-07T10:15:00.534Z',
    },
    sdk: "for await (const text of client.agent('assistant').runStream('Summarize the GoFlow README in one sentence.')) {\n  process.stdout.write(text);\n}",
  },
  {
    id: 'agents.stop',
    group: 'agents',
    method: 'POST',
    path: '/api/agents/:id/stop',
    summary: 'Stop an agent',
    description:
      'Cancels the running task, if any, and sets the status to `stopped`. `was_running` reports whether a run was cancelled. 404 if the agent does not exist.',
    params: [agentIdParam],
    response: { status: 'stopped', was_running: true },
    sdk: "await client.agent('assistant').stop();",
  },
  {
    id: 'agents.reset',
    group: 'agents',
    method: 'POST',
    path: '/api/agents/:id/reset',
    summary: 'Reset an agent',
    description:
      'Clears the agent memory and sets its status back to `idle`. 404 if the agent does not exist; 409 while it is running (stop it first).',
    params: [agentIdParam],
    response: { status: 'reset' },
    sdk: "await client.agent('assistant').reset();",
  },

  // ===== Workflows =====
  {
    id: 'workflows.list',
    group: 'workflows',
    method: 'GET',
    path: '/api/workflows',
    summary: 'List workflow runs',
    description:
      'Lists workflow runs started through this API, newest first. `status`, `current_state`, `current_step`, `completed_at`, and the last `error` are read from the engine (live, finished, or persisted runs) on every request.',
    response: [workflowRecord],
    sdk: 'const runs = await client.listWorkflows();',
    cli: 'goflow workflow list',
  },
  {
    id: 'workflows.get',
    group: 'workflows',
    method: 'GET',
    path: '/api/workflows/:id',
    summary: 'Get a workflow run',
    description:
      'Returns one workflow run record with its state synced from the engine. Runs the engine knows about but that were not started through this API (Go code, cron, resumed from persistence) are returned too. 404 if neither the server nor the engine knows the run.',
    params: [workflowRunParam],
    response: {
      ...workflowRecord,
      status: 'completed',
      current_state: 'completed',
      current_step: 3,
      completed_at: TS2,
    },
    sdk: `const run = await client.workflow('${WF_RUN}').status();`,
    cli: `goflow workflow status ${WF_RUN}`,
  },
  {
    id: 'workflows.start',
    group: 'workflows',
    method: 'POST',
    path: '/api/workflows/:name/start',
    summary: 'Start a workflow',
    description:
      'Starts a run of a workflow registered on the server engine and returns the run record with HTTP 201. Use the returned `id` for every other workflow endpoint. The run continues after the request ends. `input` must be a JSON object (or omitted, which means `{}`). 400 for a non-object `input` or invalid JSON, 404 if no workflow with that name is registered, 503 if no engine is configured.',
    params: [
      {
        name: 'name',
        in: 'path',
        required: true,
        description: 'Name of a workflow registered with the engine.',
        example: 'order-process',
      },
    ],
    body: { input: { orderId: 42 } },
    response: workflowRecord,
    sdk: "const run = await client.workflow('order-process').start({ orderId: 42 });",
    cli: `goflow workflow start order-process -i '{"orderId":42}'`,
  },
  {
    id: 'workflows.pause',
    group: 'workflows',
    method: 'POST',
    path: '/api/workflows/:id/pause',
    summary: 'Pause a workflow run',
    description:
      'Asks a live run to pause (`engine.Pause`). Pausing is cooperative: the current step finishes, then the run status becomes `paused` (and is persisted when persistence is configured) until it is resumed. Pausing a paused run is a no-op. Records a `workflow.paused` event. 404 for an unknown run; 409 when the run exists but is not executing in this engine (finished, or persisted and not resumed).',
    params: [workflowRunParam],
    response: { status: 'paused', id: WF_RUN },
    sdk: `await client.workflow('${WF_RUN}').pause();`,
    cli: `goflow workflow pause ${WF_RUN}`,
  },
  {
    id: 'workflows.resume',
    group: 'workflows',
    method: 'POST',
    path: '/api/workflows/:id/resume',
    summary: 'Resume a workflow run',
    description:
      'Calls `engine.Resume`: a paused live run continues; a persisted run that is not live is reloaded and re-executed from its saved step in the background (failed runs retry the step that failed). Records a `workflow.resumed` event. 404 for an unknown run; 409 when the run is already running (not paused) or already finished (completed or compensated).',
    params: [workflowRunParam],
    response: { status: 'running', id: WF_RUN },
    sdk: `await client.workflow('${WF_RUN}').resume();`,
    cli: `goflow workflow resume ${WF_RUN}`,
  },
  {
    id: 'workflows.signal',
    group: 'workflows',
    method: 'POST',
    path: '/api/workflows/:id/signal',
    summary: 'Send a signal',
    description:
      'Delivers a named signal to this run only (`engine.SendSignalTo`). If the run is waiting on that signal the await step resumes with `data`; otherwise the signal is buffered (FIFO, up to 64 per run and name) for the run\'s next await on that name. Records a `workflow.signal` event. 400 if `signal` is missing, 404 for an unknown run, 409 when the run is not executing in this engine, 429 when the buffer is full.',
    params: [workflowRunParam],
    body: { signal: 'approved', data: { approver: 'ops@example.com' } },
    response: { status: 'signaled', signal: 'approved', id: WF_RUN },
    sdk: `await client.workflow('${WF_RUN}').signal('approved', { approver: 'ops@example.com' });`,
    cli: `goflow workflow signal ${WF_RUN} approved -d '{"approver":"ops@example.com"}'`,
  },
  {
    id: 'workflows.stream',
    group: 'workflows',
    method: 'GET',
    path: '/api/workflows/:id/stream',
    summary: 'Stream step output (SSE)',
    description:
      'Streams chunks written by workflow steps via `workflow.GetWritable(state).Write(...)`. Each event is a `StreamChunk`: the retained history first (up to 1024 chunks per run), then live chunks. When the run ends the stream sends a literal `data: [DONE]` line and closes; there is no server-side timeout. Unknown runs get 404 immediately; 503 if no workflow engine is configured.',
    params: [workflowRunParam],
    stream: 'sse',
    streamEvents: [
      { run_id: WF_RUN, step_name: 'validate', data: { progress: 25 }, timestamp: TS },
      { run_id: WF_RUN, step_name: 'charge', data: { progress: 60, amount: 4999 }, timestamp: TS1 },
      { run_id: WF_RUN, step_name: 'ship', data: { progress: 100, tracking: '1Z999AA10123456784' }, timestamp: TS2 },
      '[DONE]',
    ],
    response: { run_id: WF_RUN, step_name: 'ship', data: { progress: 100 }, timestamp: TS2 },
    sdk: `for await (const chunk of client.workflow('${WF_RUN}').stream()) {\n  console.log(chunk.step_name, chunk.data);\n}`,
  },
  {
    id: 'workflows.hookResume',
    group: 'workflows',
    method: 'POST',
    path: '/api/workflows/hooks/:token',
    summary: 'Resume a hook',
    description:
      'Resumes a workflow suspended on a hook (`DefineHook` / `HookManager`). The raw JSON body is the payload: typed hooks decode it into their type and run their validator; untyped hooks receive the decoded JSON. An empty body is a nil payload. 400 for invalid JSON or a payload that fails validation (the hook stays open, so you can retry), 404 if the token is unknown or already resumed, 413 above 1 MiB, 503 if no engine is configured.',
    params: [
      {
        name: 'token',
        in: 'path',
        required: true,
        description: 'Hook token created inside the workflow.',
        example: 'approval-42',
      },
    ],
    body: { approved: true, comment: 'LGTM' },
    response: { status: 'resumed' },
    sdk: "await client.resumeWorkflowHook('approval-42', { approved: true, comment: 'LGTM' });",
  },
  {
    id: 'workflows.webhook',
    group: 'workflows',
    method: 'POST',
    path: '/.well-known/workflow/v1/webhook/:token',
    summary: 'Deliver a webhook',
    description:
      'Public webhook endpoint for workflows suspended on a webhook token (`engine.CreateWebhook`). The raw request (method, headers, query, body up to 1 MiB) is handed to the run. Accepts any HTTP method, has CORS headers, and never requires the API key (the unguessable token is the credential). Errors are JSON `{ "error" }`: 400 missing token or payload validation failure, 404 unknown or already used token, 413 body too large, 503 when no engine is configured.',
    params: [
      {
        name: 'token',
        in: 'path',
        required: true,
        description: 'Webhook token created inside the workflow.',
        example: 'wh_payment_42',
      },
    ],
    body: { event: 'payment.succeeded', amount: 4999 },
    response: { ok: true },
    sdk: "await client.triggerWorkflowWebhook('wh_payment_42', { event: 'payment.succeeded', amount: 4999 });",
  },

  // ===== AI SDK =====
  {
    id: 'ai.generate',
    group: 'ai',
    method: 'POST',
    path: '/api/ai/generate',
    summary: 'Generate text',
    description:
      'Runs `ai.GenerateText`. Provide `prompt` or `messages`. With an AI Gateway configured, a `model` spec or a routing block (`gateway` or `routing`) routes the request through the gateway (`""` and `"default"` mean the gateway default); without them the server LLM is used, falling back to the gateway default when there is no server LLM. `model` in the response is the `provider/model` the gateway tries first, or the requested spec (`"default"` when none) for the server LLM. `tools` names tools from the server registry. Set `output` for structured output (`kind`: text, object, array, choice, json). 400 without `prompt`/`messages` or with a negative `max_steps`; 502 when the model call fails; 503 when no model is configured.',
    body: {
      model: 'openai/gpt-4o-mini',
      system: 'You are concise.',
      prompt: 'What is GoFlow in one sentence?',
      max_steps: 1,
    },
    response: generateResponse,
    sdk: "const res = await client.ai.generateText({\n  model: 'openai/gpt-4o-mini',\n  system: 'You are concise.',\n  prompt: 'What is GoFlow in one sentence?',\n});",
  },
  {
    id: 'ai.generateObject',
    group: 'ai',
    method: 'POST',
    path: '/api/ai/generate',
    summary: 'Generate a structured object',
    description:
      'The same endpoint as `ai.generate` with an `output` spec. The parsed value is returned in `output` and the raw JSON in `raw_json`. The SDK `generateObject` helper sends `kind: "object"` and `strict: true`.',
    body: {
      model: 'openai/gpt-4o-mini',
      prompt: 'Extract the city and country from: "Ada lives in Lyon."',
      output: {
        kind: 'object',
        name: 'location',
        schema: {
          type: 'object',
          properties: { city: { type: 'string' }, country: { type: 'string' } },
          required: ['city', 'country'],
        },
        strict: true,
      },
    },
    response: {
      ...generateResponse,
      text: '{"city":"Lyon","country":"France"}',
      output: { city: 'Lyon', country: 'France' },
      raw_json: { city: 'Lyon', country: 'France' },
      steps: [{ ...generateResponse.steps[0], text: '{"city":"Lyon","country":"France"}' }],
    },
    sdk: "const { object } = await client.ai.generateObject<{ city: string; country: string }>({\n  model: 'openai/gpt-4o-mini',\n  prompt: 'Extract the city and country from: \"Ada lives in Lyon.\"',\n  schemaName: 'location',\n  schema: {\n    type: 'object',\n    properties: { city: { type: 'string' }, country: { type: 'string' } },\n    required: ['city', 'country'],\n  },\n});",
  },
  {
    id: 'ai.stream',
    group: 'ai',
    method: 'POST',
    path: '/api/ai/stream',
    summary: 'Stream text (SSE)',
    description:
      'Runs `ai.StreamText` and emits every stream part as an SSE frame: `text-delta` (`text`), `object-delta` (`object`), `tool-call` (`tool_call`: `id`, `name`, `arguments`), `tool-result` (`tool_name`, `tool_result`: `tool_call_id`, `content`, `error`), `tool-approval-request` (`approval`), `step-finish` (`step`), `finish` (`finish_reason`, `stopped_by`, `usage`), and `error` (`error` as a string). After the parts, a `result` frame carries the same body as `/api/ai/generate` (including `model`), then the stream ends with `data: [DONE]`. If the run fails without an error part, an `error` frame is sent instead of `result`. Same request body and pre-stream errors as /api/ai/generate.',
    body: {
      model: 'anthropic/claude-sonnet-4-5',
      prompt: 'Write a haiku about Go channels.',
    },
    stream: 'sse',
    streamEvents: [
      { type: 'text-delta', text: 'Goroutines whisper' },
      { type: 'text-delta', text: '\nvalues slip through buffered pipes' },
      { type: 'text-delta', text: '\nselect waits, then wakes' },
      {
        type: 'step-finish',
        step: {
          step_number: 1,
          text: 'Goroutines whisper\nvalues slip through buffered pipes\nselect waits, then wakes',
          finish_reason: 'stop',
          usage: { input_tokens: 14, output_tokens: 19, total_tokens: 33 },
        },
      },
      {
        type: 'finish',
        finish_reason: 'stop',
        stopped_by: 'completed',
        usage: { input_tokens: 14, output_tokens: 19, total_tokens: 33 },
      },
      {
        type: 'result',
        text: 'Goroutines whisper\nvalues slip through buffered pipes\nselect waits, then wakes',
        output: null,
        raw_json: null,
        steps: [
          {
            step_number: 1,
            text: 'Goroutines whisper\nvalues slip through buffered pipes\nselect waits, then wakes',
            finish_reason: 'stop',
            usage: { input_tokens: 14, output_tokens: 19, total_tokens: 33 },
          },
        ],
        tool_calls: null,
        tool_results: null,
        usage: { input_tokens: 14, output_tokens: 19, total_tokens: 33 },
        finish_reason: 'stop',
        stopped_by: 'completed',
        pending_approvals: null,
        model: 'anthropic/claude-sonnet-4-5',
      },
      '[DONE]',
    ],
    response: {
      type: 'result',
      text: 'Goroutines whisper\nvalues slip through buffered pipes\nselect waits, then wakes',
      usage: { input_tokens: 14, output_tokens: 19, total_tokens: 33 },
      finish_reason: 'stop',
      stopped_by: 'completed',
      model: 'anthropic/claude-sonnet-4-5',
    },
    sdk: "for await (const part of client.ai.streamText({\n  model: 'anthropic/claude-sonnet-4-5',\n  prompt: 'Write a haiku about Go channels.',\n})) {\n  if (part.type === 'text-delta') process.stdout.write(part.text ?? '');\n}",
  },
  {
    id: 'ai.embed',
    group: 'ai',
    method: 'POST',
    path: '/api/ai/embed',
    summary: 'Embed one value',
    description:
      'Embeds a single string. With an AI Gateway configured, the request uses `gateway.EmbeddingModel(model, routing)`, which fails over across providers with embedding support (`model` empty or `"default"` uses each provider\'s default embedding model). Without a gateway (or when no gateway provider can embed), the server LLM is used if it implements embeddings. 501 when no embedding model is available; 502 when the call fails. `usage`, `model`, and `provider` are reported when the embedder supports usage (gateway models do). Vectors are truncated in this example.',
    body: { model: 'openai/text-embedding-3-small', value: 'durable workflows in Go' },
    response: {
      value: 'durable workflows in Go',
      embedding: [0.0123, -0.0456, 0.0789, 0.0012, -0.0331],
      usage: { input_tokens: 5, output_tokens: 0, total_tokens: 5 },
      model: 'text-embedding-3-small',
      provider: 'openai',
    },
    sdk: "const { embedding } = await client.ai.embed('durable workflows in Go');",
  },
  {
    id: 'ai.embedMany',
    group: 'ai',
    method: 'POST',
    path: '/api/ai/embed',
    summary: 'Embed many values',
    description:
      'Same endpoint as `ai.embed`. When `values` is non-empty it takes precedence over `value` and returns one embedding per input, in order. `gateway` (or `routing`) controls provider order and fallbacks like for text generation.',
    body: { values: ['agents', 'workflows', 'queues'], gateway: { order: ['openai', 'google'] } },
    response: {
      values: ['agents', 'workflows', 'queues'],
      embeddings: [
        [0.021, -0.013, 0.044],
        [0.017, 0.032, -0.008],
        [-0.005, 0.027, 0.019],
      ],
      usage: { input_tokens: 3, output_tokens: 0, total_tokens: 3 },
      model: 'text-embedding-3-small',
      provider: 'openai',
    },
    sdk: "const { embeddings } = await client.ai.embedMany(['agents', 'workflows', 'queues']);",
  },

  // ===== Gateway =====
  {
    id: 'gateway.stats',
    group: 'gateway',
    method: 'GET',
    path: '/api/gateway/stats',
    summary: 'Provider stats',
    description:
      'Live per-provider metrics keyed by provider name. Returns `{}` when no gateway is configured. Zero timestamps serialize as `0001-01-01T00:00:00Z`.',
    response: {
      openai: providerStats,
      anthropic: {
        requests: 4,
        successes: 4,
        failures: 0,
        avg_latency_ms: 1210.25,
        total_tokens: 3820,
        estimated_cost_usd: 0.03056,
        cooldown_until: '0001-01-01T00:00:00Z',
        last_updated: TS2,
      },
    },
    sdk: 'const stats = await client.gateway.stats();',
  },
  {
    id: 'gateway.providers',
    group: 'gateway',
    method: 'GET',
    path: '/api/gateway/providers',
    summary: 'List providers',
    description:
      'Registered providers sorted by name, with cost, priority, BYOK flag, default chat and embedding models, and stats. API keys are never returned. Returns `[]` when no gateway is configured.',
    response: [
      {
        name: 'anthropic',
        cost_per_1k: 0.008,
        priority: 0,
        has_byok: false,
        default_model: 'claude-sonnet-4-5',
        stats: {
          requests: 4,
          successes: 4,
          failures: 0,
          avg_latency_ms: 1210.25,
          total_tokens: 3820,
          estimated_cost_usd: 0.03056,
          cooldown_until: '0001-01-01T00:00:00Z',
          last_updated: TS2,
        },
      },
      {
        name: 'openai',
        cost_per_1k: 0.005,
        priority: 0,
        has_byok: false,
        default_model: 'gpt-4o-mini',
        default_embedding_model: 'text-embedding-3-small',
        stats: providerStats,
      },
    ],
    sdk: 'const providers = await client.gateway.providers();',
  },
  {
    id: 'gateway.generate',
    group: 'gateway',
    method: 'POST',
    path: '/api/gateway/generate',
    summary: 'Generate via gateway',
    description:
      'Identical to /api/ai/generate but returns 503 when no AI Gateway is configured. Use `gateway` (or `routing`) to control provider order, filtering, sort strategy (`default`, `latency`, `cost`, `uptime`), fallbacks, and BYOK fallback.',
    body: {
      model: 'openai/gpt-4o-mini',
      prompt: 'Name three Go concurrency primitives.',
      gateway: {
        order: ['openai', 'anthropic'],
        sort: 'latency',
        fallbacks: ['anthropic/claude-haiku-4-5'],
        allow_byok_fallback: true,
      },
    },
    response: {
      ...generateResponse,
      text: 'Goroutines, channels, and the sync package (Mutex, WaitGroup).',
      steps: [
        {
          ...generateResponse.steps[0],
          text: 'Goroutines, channels, and the sync package (Mutex, WaitGroup).',
        },
      ],
    },
    sdk: "const res = await client.gateway.generate({\n  model: 'openai/gpt-4o-mini',\n  prompt: 'Name three Go concurrency primitives.',\n  gateway: { order: ['openai', 'anthropic'], sort: 'latency' },\n});",
  },

  // ===== Connect =====
  {
    id: 'connect.discover',
    group: 'connect',
    method: 'GET',
    path: '/api/connect/discover',
    summary: 'Discover providers',
    description:
      'Searches the built-in connector catalog (github, slack, linear, notion, stripe, snowflake, salesforce, mcp) by provider, display name, or category. Returns the full catalog when `q` is empty and `[]` when nothing matches.',
    params: [
      {
        name: 'q',
        in: 'query',
        description: 'Case-insensitive search text.',
        example: 'git',
      },
    ],
    response: [
      {
        provider: 'github',
        display_name: 'GitHub',
        category: 'code',
        auth_type: 'oauth2',
        default_scopes: ['repo', 'read:org'],
      },
    ],
    sdk: "const entries = await client.connectors.discover('git');",
    cli: 'goflow connect discover git',
  },
  {
    id: 'connect.list',
    group: 'connect',
    method: 'GET',
    path: '/api/connect/connectors',
    summary: 'List connectors',
    description: 'All connectors, sorted by `ref` (`<provider>/<name>`). Each connector includes its computed `ref`.',
    response: [connector],
    sdk: 'const connectors = await client.connectors.list();',
    cli: 'goflow connect list',
  },
  {
    id: 'connect.create',
    group: 'connect',
    method: 'POST',
    path: '/api/connect/connectors',
    summary: 'Create a connector',
    description:
      'Registers a connector. Its ref is `<provider>/<name>` (provider lowercased). `auth_type` defaults to `oauth2`; `scopes` become `default_scopes`. 400 if provider or name is empty; 409 if the ref already exists.',
    body: { provider: 'github', name: 'gh-app', auth_type: 'oauth2', scopes: ['repo', 'read:org'] },
    response: connector,
    sdk: "const conn = await client.connectors.create({\n  provider: 'github',\n  name: 'gh-app',\n  auth_type: 'oauth2',\n  scopes: ['repo', 'read:org'],\n});",
    cli: 'goflow connect create github --name gh-app',
  },
  {
    id: 'connect.get',
    group: 'connect',
    method: 'GET',
    path: '/api/connect/connectors/:ref',
    summary: 'Get a connector',
    description:
      'Looks up a connector by exact ref (`github/gh-app`), connector ID, or bare name. The ref contains a slash; send it unencoded as two path segments. 404 if nothing matches; 409 if a bare name matches connectors of several providers (use the full ref).',
    params: [
      {
        name: 'ref',
        in: 'path',
        required: true,
        description: 'Connector ref, ID, or name.',
        example: 'github/gh-app',
      },
    ],
    response: connector,
    sdk: "const conn = await client.connectors.get('github/gh-app');",
  },
  {
    id: 'connect.delete',
    group: 'connect',
    method: 'DELETE',
    path: '/api/connect/connectors/:ref',
    summary: 'Delete a connector',
    description:
      'Deletes a connector together with its installations, links, and triggers. Accepts the same references as GET (ref, ID, or bare name); `deleted` is the canonical ref. 404 if not found; 409 if the reference is ambiguous.',
    params: [
      {
        name: 'ref',
        in: 'path',
        required: true,
        description: 'Connector ref, ID, or name.',
        example: 'github/gh-app',
      },
    ],
    response: { deleted: 'github/gh-app' },
    sdk: "await client.connectors.delete('github/gh-app');",
    cli: 'goflow connect delete github/gh-app',
  },
  {
    id: 'connect.installations.list',
    group: 'connect',
    method: 'GET',
    path: '/api/connect/installations',
    summary: 'List installations',
    description:
      'Installations with `access_token` blanked and `refresh_token` removed. Omit `connector` to list installations of every connector. `expires_at` is omitted for tokens that do not expire. 404 for an unknown connector; 409 for an ambiguous reference.',
    params: [
      {
        name: 'connector',
        in: 'query',
        description: 'Connector ref, ID, or name. All connectors when omitted.',
        example: 'github/gh-app',
      },
    ],
    response: [installation],
    sdk: "const installs = await client.connectors.listInstallations('github/gh-app');",
  },
  {
    id: 'connect.installations.create',
    group: 'connect',
    method: 'POST',
    path: '/api/connect/installations',
    summary: 'Install credentials',
    description:
      'Stores (or replaces, per subject type + ID) an access token for a connector. `token_type` defaults to `Bearer`. `expires_at` (RFC 3339) marks when the access token expires; after that, token requests call the refresher configured in Go. Returns 201 with the canonical connector ref and the redacted installation. 400 if `connector` or `access_token` is missing or `expires_at` is not RFC 3339; 404 unknown connector; 409 ambiguous reference.',
    body: {
      connector: 'github/gh-app',
      subject: { type: 'user', id: 'user-7' },
      access_token: 'gho_exampletoken',
      refresh_token: 'ghr_examplerefresh',
      token_type: 'Bearer',
      scopes: ['repo'],
      expires_at: '2026-12-07T18:15:00Z',
    },
    response: { status: 'installed', connector: 'github/gh-app', installation },
    sdk: "await client.connectors.install({\n  connector: 'github/gh-app',\n  subject: { type: 'user', id: 'user-7' },\n  access_token: 'gho_exampletoken',\n  scopes: ['repo'],\n});",
  },
  {
    id: 'connect.links.list',
    group: 'connect',
    method: 'GET',
    path: '/api/connect/links',
    summary: 'List project links',
    description:
      'Project/environment links. Omit `connector` to list links of every connector. Always an array. 404 for an unknown connector; 409 for an ambiguous reference.',
    params: [
      {
        name: 'connector',
        in: 'query',
        description: 'Connector ref, ID, or name. All connectors when omitted.',
        example: 'github/gh-app',
      },
    ],
    response: [
      {
        connector_ref: 'github/gh-app',
        project_id: 'web-app',
        environment: 'production',
        linked_at: TS,
      },
    ],
    sdk: "const links = await client.connectors.listLinks('github/gh-app');",
  },
  {
    id: 'connect.links.attach',
    group: 'connect',
    method: 'POST',
    path: '/api/connect/links',
    summary: 'Attach to a project',
    description:
      'Links a connector to a project and environment (default `production`). Idempotent. Once a token request names a `project_id`, a matching link is required. 400 without `connector` and `project_id`; 404 unknown connector; 409 ambiguous reference.',
    body: { connector: 'github/gh-app', project_id: 'web-app', environment: 'production' },
    response: { status: 'attached' },
    sdk: "await client.connectors.attach('github/gh-app', 'web-app', 'production');",
    cli: 'goflow connect attach github/gh-app --project web-app --env production',
  },
  {
    id: 'connect.links.detach',
    group: 'connect',
    method: 'DELETE',
    path: '/api/connect/links',
    summary: 'Detach from a project',
    description:
      'Removes links matching the project. When `environment` is omitted, links in every environment are removed. Succeeds even if nothing matched. 400 without `connector` and `project_id`; 404 unknown connector; 409 ambiguous reference.',
    params: [
      { name: 'connector', in: 'query', required: true, description: 'Connector ref, ID, or name.', example: 'github/gh-app' },
      { name: 'project_id', in: 'query', required: true, description: 'Project ID.', example: 'web-app' },
      { name: 'environment', in: 'query', description: 'Environment to detach; all when omitted.', example: 'production' },
    ],
    response: { status: 'detached' },
    sdk: "await client.connectors.detach('github/gh-app', 'web-app', 'production');",
    cli: 'goflow connect detach github/gh-app --project web-app --env production',
  },
  {
    id: 'connect.tokens',
    group: 'connect',
    method: 'POST',
    path: '/api/connect/tokens',
    summary: 'Get a runtime token',
    description:
      'Resolves the installation for a subject and returns its token. If `subject.type` is empty, the first installation is used. If `project_id` is set, the connector must be attached to that project/environment. Expired tokens (past the installation `expires_at`) are refreshed only when a refresher is configured in Go. Scopes fall back to the installation, then connector defaults. Without an expiry, `expires_at` is now + 15 minutes. 400 without `connector`, 404 unknown connector, 409 ambiguous reference, 403 for every other refusal (not installed, not attached, expired without a refresher).',
    body: {
      connector: 'github/gh-app',
      subject: { type: 'user', id: 'user-7' },
      project_id: 'web-app',
      environment: 'production',
    },
    response: {
      token: 'gho_exampletoken',
      token_type: 'Bearer',
      expires_at: '2026-12-07T10:30:00Z',
      scopes: ['repo'],
      connector: 'github/gh-app',
    },
    sdk: "const tok = await client.connectors.getToken({\n  connector: 'github/gh-app',\n  subject: { type: 'user', id: 'user-7' },\n  project_id: 'web-app',\n});",
    cli: 'goflow connect token github/gh-app --subject-type user --subject-id user-7 --project web-app',
  },
  {
    id: 'connect.triggers.list',
    group: 'connect',
    method: 'GET',
    path: '/api/connect/triggers',
    summary: 'List triggers',
    description:
      'Registered inbound webhook triggers. Omit `connector` to list the triggers of every connector. Signing secrets are never returned: `has_signing_secret` reports whether one is set. Always an array. 404 for an unknown connector; 409 for an ambiguous reference.',
    params: [
      {
        name: 'connector',
        in: 'query',
        description: 'Connector ref, ID, or name. All connectors when omitted.',
        example: 'github/gh-app',
      },
    ],
    response: [trigger],
    sdk: "const triggers = await client.connectors.listTriggers('github/gh-app');",
  },
  {
    id: 'connect.triggers.create',
    group: 'connect',
    method: 'POST',
    path: '/api/connect/triggers',
    summary: 'Register a trigger',
    description:
      'Registers an inbound webhook trigger. `event` and `environment` may be a name, `*`, or empty (match anything). When `signing_secret` is set, dispatches must carry a valid HMAC-SHA256 signature. The response is redacted (`has_signing_secret` instead of the secret), so keep your copy of the secret. 400 without `connector`, 404 unknown connector, 409 ambiguous reference or when the connector already has the maximum of 3 triggers.',
    body: {
      connector: 'github/gh-app',
      event: 'push',
      environment: 'production',
      path: '/hooks/gh',
      signing_secret: 'whsec_example',
    },
    response: trigger,
    sdk: "const trig = await client.connectors.registerTrigger({\n  connector: 'github/gh-app',\n  event: 'push',\n  path: '/hooks/gh',\n  signing_secret: 'whsec_example',\n});",
  },
  {
    id: 'connect.triggers.dispatch',
    group: 'connect',
    method: 'POST',
    path: '/api/connect/triggers/:ref',
    summary: 'Dispatch a trigger',
    description:
      'Delivers an inbound event (raw body, up to 1 MiB) to every matching trigger of the connector. Headers: `X-Connect-Event` (event name), `X-Connect-Signature: sha256=<hex HMAC-SHA256 of the raw body>` (required for signed triggers), and optional `X-Connect-Environment` (or `?environment=`), which only dispatches to triggers whose environment is empty, `*`, or equal. Returns how many triggers matched. 401 invalid signature, 404 unknown connector or no triggers registered, 409 ambiguous reference, 502 `{ error, dispatched }` when a trigger handler fails.',
    params: [
      {
        name: 'ref',
        in: 'path',
        required: true,
        description: 'Connector ref, ID, or name.',
        example: 'github/gh-app',
      },
    ],
    body: { ref: 'refs/heads/main', after: 'a1b2c3d' },
    response: { dispatched: 1 },
    sdk: "await client.connectors.dispatchTrigger(\n  'github/gh-app',\n  'push',\n  { ref: 'refs/heads/main', after: 'a1b2c3d' },\n  'sha256=<hex-hmac>',\n  'production',\n);",
  },
  {
    id: 'connect.triggers.delete',
    group: 'connect',
    method: 'DELETE',
    path: '/api/connect/triggers/:id',
    summary: 'Delete a trigger',
    description: 'Removes one trigger by its ID (`trig_...`, from the list or register response). 404 if no trigger has that ID.',
    params: [
      {
        name: 'id',
        in: 'path',
        required: true,
        description: 'Trigger ID.',
        example: 'trig_a41c9e07d2b35f18',
      },
    ],
    response: { deleted: 'trig_a41c9e07d2b35f18' },
    sdk: "await client.connectors.deleteTrigger('trig_a41c9e07d2b35f18');",
  },

  // ===== Workspace =====
  {
    id: 'workspace.run',
    group: 'workspace',
    method: 'POST',
    path: '/api/workspace/run',
    summary: 'Run a turn',
    description:
      'Runs one durable turn on a session: loads or creates the session, recalls memory, runs the tool loop, and persists history. A `sess-<nanos>-<seq>` ID is generated when `session_id` is omitted. 400 without `message`; 503 when the workspace runtime is not configured; 502 when the turn fails.',
    body: {
      session_id: 'sess-1',
      principal: 'user-7',
      message: 'Remember that I prefer concise answers.',
    },
    response: { session_id: 'sess-1', turn: turnRecord },
    sdk: "const { session_id, turn } = await client.workspace.run({\n  session_id: 'sess-1',\n  principal: 'user-7',\n  message: 'Remember that I prefer concise answers.',\n});",
  },
  {
    id: 'workspace.sessions.list',
    group: 'workspace',
    method: 'GET',
    path: '/api/workspace/sessions',
    summary: 'List sessions',
    description: 'IDs of all persisted sessions. Returns an empty list when the workspace runtime is not configured.',
    response: { sessions: ['sess-1', 'sess-2'] },
    sdk: 'const ids = await client.workspace.listSessions();',
  },
  {
    id: 'workspace.sessions.get',
    group: 'workspace',
    method: 'GET',
    path: '/api/workspace/sessions/:id',
    summary: 'Get a session',
    description: 'Full durable session: chat history, optional summary, turn records, and state slots. 404 if not found.',
    params: [
      {
        name: 'id',
        in: 'path',
        required: true,
        description: 'Session ID.',
        example: 'sess-1',
      },
    ],
    response: {
      id: 'sess-1',
      principal: 'user-7',
      history: [
        { role: 'user', content: 'Remember that I prefer concise answers.' },
        { role: 'assistant', content: 'Noted. I will keep answers concise.' },
      ],
      turns: [turnRecord],
      state: {},
      created_at: TS,
      updated_at: TS2,
    },
    sdk: "const session = await client.workspace.getSession('sess-1');",
  },
  {
    id: 'workspace.skills',
    group: 'workspace',
    method: 'GET',
    path: '/api/workspace/skills',
    summary: 'List skills',
    description:
      'Skills loaded from the workspace (`agent/skills/*.md`), keyed by name with their markdown content. Returns `{}` when the runtime is not configured.',
    response: {
      research: '# Research Skill\n\n1. Break questions into verifiable sub-queries.\n2. Cite sources and tool outputs accurately.\n',
    },
    sdk: 'const skills = await client.workspace.listSkills();',
  },
  {
    id: 'workspace.memory.recall',
    group: 'workspace',
    method: 'GET',
    path: '/api/workspace/memory',
    summary: 'Recall memory',
    description: 'Queries a memory slot for a principal. `slot` defaults to `default`. 503 when the runtime is not configured.',
    params: [
      { name: 'slot', in: 'query', description: 'Memory slot name. Default `default`.', example: 'default' },
      { name: 'principal', in: 'query', description: 'Principal the memory is scoped to.', example: 'user-7' },
      { name: 'q', in: 'query', description: 'Optional search text.', example: 'tone' },
    ],
    response: [{ key: 'tone', value: 'concise', updated_at: TS }],
    sdk: "const entries = await client.workspace.recallMemory('default', 'user-7', 'tone');",
  },
  {
    id: 'workspace.memory.save',
    group: 'workspace',
    method: 'POST',
    path: '/api/workspace/memory',
    summary: 'Save memory',
    description: 'Upserts a key/value entry. `slot` defaults to `default`; `key` is required.',
    body: { slot: 'default', principal: 'user-7', key: 'tone', value: 'concise' },
    response: { status: 'saved', key: 'tone' },
    sdk: "await client.workspace.saveMemory({ slot: 'default', principal: 'user-7', key: 'tone', value: 'concise' });",
  },
  {
    id: 'workspace.memory.remove',
    group: 'workspace',
    method: 'DELETE',
    path: '/api/workspace/memory',
    summary: 'Remove memory',
    description: 'Removes a key from a memory slot. `key` is required.',
    params: [
      { name: 'key', in: 'query', required: true, description: 'Key to remove.', example: 'tone' },
      { name: 'slot', in: 'query', description: 'Memory slot name. Default `default`.', example: 'default' },
      { name: 'principal', in: 'query', description: 'Principal the memory is scoped to.', example: 'user-7' },
    ],
    response: { status: 'removed', key: 'tone' },
    sdk: "await client.workspace.removeMemory('tone', 'default', 'user-7');",
  },

  // ===== Queue & Jobs =====
  {
    id: 'queue.stats',
    group: 'queue',
    method: 'GET',
    path: '/api/queue/stats',
    summary: 'Queue stats',
    description:
      '`pending` is the queue length and `scheduled` the number of delayed jobs not yet due (from the configured queue, else from job records); `dlq_size` comes from the Redis DLQ when configured, else the in-memory DLQ. With workers attached to the server (`Server.AttachWorker`), `running`/`processing` (jobs in progress), `completed`, `failed`, `retried`, the `completed_24h`/`failed_24h` windows, `workers_active` (worker goroutines), and `throughput` (finished jobs per second over the last minute) are summed from the workers. Without an attached worker they are counted from the job records and `workers_active`, `throughput`, and `retried` are 0. Also served at `/api/stats`.',
    response: {
      pending: 3,
      scheduled: 1,
      running: 2,
      processing: 2,
      completed: 1284,
      completed_24h: 412,
      failed: 7,
      failed_24h: 2,
      retried: 15,
      dlq_size: 1,
      workers_active: 5,
      throughput: 1.35,
    },
    sdk: 'const stats = await client.queue.stats();',
    cli: 'goflow queue stats',
  },
  {
    id: 'queue.scheduled',
    group: 'queue',
    method: 'GET',
    path: '/api/queue/scheduled',
    summary: 'List delayed jobs',
    description:
      'Jobs waiting for their `run_at` time, soonest first, with status `scheduled`. Read from the configured queue when it can list delayed jobs (memory, Redis/Dragonfly, sharded), otherwise from the server\'s job records.',
    params: [
      { name: 'limit', in: 'query', description: 'Maximum jobs to return (default 100, max 1000).', example: '20' },
    ],
    response: {
      jobs: [{ ...jobRecord, status: 'scheduled', run_at: '2026-12-07T09:00:00Z' }],
    },
    sdk: 'const jobs = await client.queue.scheduled(20);',
  },
  {
    id: 'schedules.list',
    group: 'queue',
    method: 'GET',
    path: '/api/schedules',
    summary: 'List cron schedules',
    description:
      'Cron schedules registered on the server\'s workflow scheduler, sorted by id. `next_run` is omitted for disabled schedules. 404 when the process runs no cron scheduler.',
    response: {
      schedules: [
        {
          id: 'nightly',
          name: 'nightly',
          spec: '0 2 * * *',
          target: 'workflow report',
          workflow: 'report',
          enabled: true,
          next_run: '2026-12-08T02:00:00Z',
          last_run: '2026-12-07T02:00:00Z',
        },
      ],
    },
    sdk: 'const schedules = await client.schedules.list();',
  },
  {
    id: 'queue.enqueue',
    group: 'queue',
    method: 'POST',
    path: '/api/queue/enqueue',
    summary: 'Enqueue a job',
    description:
      'Creates a job and returns its record with HTTP 201. The job type is `name` (or `type`); the payload is `data` (or `payload`, default `{}`). `max_retries` defaults to 3. `delay_ms` holds the job for that many milliseconds: the record is `scheduled` with `run_at` set. Jobs go to the configured queue, or to an in-memory queue when the server has none (attach a worker to `Server.Queue()` to process them). Emits a `job.queued` event. 400 for a missing type or a negative `delay_ms`, 501 when the configured queue cannot delay jobs, 500 when the queue rejects the job. Also accepted as `POST /api/jobs` and `POST /api/queue/jobs`.',
    body: {
      name: 'send_email',
      data: { to: 'ada@example.com', subject: 'Welcome' },
      priority: 5,
      max_retries: 3,
      metadata: { tenant: 'acme' },
      delay_ms: 30000,
    },
    response: { ...jobRecord, status: 'scheduled', run_at: '2026-12-07T10:15:30Z' },
    sdk: "const job = await client.queue.enqueue('send_email', { to: 'ada@example.com', subject: 'Welcome' }, { priority: 5, delay: 30_000 });",
    cli: `goflow job enqueue -t send_email -d '{"to":"ada@example.com","subject":"Welcome"}' -p 5`,
  },
  {
    id: 'queue.jobs.list',
    group: 'queue',
    method: 'GET',
    path: '/api/jobs',
    summary: 'List jobs',
    description:
      'Job records, newest first: jobs enqueued through this API plus jobs reported by attached workers, whose status updates (running, completed, retried, failed) are applied as they happen. The server keeps the latest 10,000. Filter with `status` (`all` or empty disables the filter) and cap with `limit`. Also served at `/api/queue/jobs`.',
    params: [
      { name: 'status', in: 'query', description: 'pending, scheduled, running, completed, failed, or all.', example: 'completed' },
      { name: 'limit', in: 'query', description: 'Maximum number of jobs (no limit when omitted).', example: '20' },
    ],
    response: [completedJob],
    sdk: "const jobs = await client.queue.list('completed');",
    cli: 'goflow job list -s completed -n 20',
  },
  {
    id: 'queue.jobs.get',
    group: 'queue',
    method: 'GET',
    path: '/api/jobs/:id',
    summary: 'Get a job',
    description:
      'One job record. `started_at`, `completed_at`, `updated_at`, `duration_ms` (last handler run), and `worker_id` appear once a worker reports on the job. 404 if unknown. Also served at `/api/queue/jobs/:id`.',
    params: [jobIdParam],
    response: completedJob,
    sdk: `const job = await client.queue.get('${JOB_ID}');`,
    cli: `goflow job status ${JOB_ID}`,
  },
  {
    id: 'queue.jobs.retry',
    group: 'queue',
    method: 'POST',
    path: '/api/jobs/:id/retry',
    summary: 'Retry a job',
    description:
      'Re-enqueues a finished job with the same ID and attempts reset. The job is looked up in the Redis DLQ (also for jobs this server never recorded), the in-memory DLQ, then the job records. The record becomes `pending` and a `job.retried` event is emitted. 404 if the job is found nowhere; 409 while the job is pending, scheduled, or running (it would run twice); 500 if the queue or DLQ fails. Also served at `/api/queue/jobs/:id/retry`.',
    params: [jobIdParam],
    response: {
      status: 'retried',
      id: JOB_ID,
      job: { ...jobRecord, attempts: 0, updated_at: TS2 },
    },
    sdk: `await client.queue.retry('${JOB_ID}');`,
    cli: `goflow job retry ${JOB_ID}`,
  },

  // ===== DLQ =====
  {
    id: 'dlq.list',
    group: 'dlq',
    method: 'GET',
    path: '/api/dlq',
    summary: 'List DLQ entries',
    description:
      'Dead-letter entries. With a Redis DLQ configured, returns up to `limit` entries from it (502 if Redis fails); otherwise the in-memory DLQ, which attached workers fill with jobs that ran out of attempts, newest first. Also served at `/api/queue/dlq`.',
    params: [{ name: 'limit', in: 'query', description: 'Maximum entries. Default 100.', example: '50' }],
    response: [
      {
        id: JOB_ID,
        name: 'send_email',
        job: { ...jobRecord, attempts: 3, status: 'failed', error: 'smtp: connection refused' },
        error: 'smtp: connection refused',
        failed_at: TS2,
        attempts: 3,
        worker_id: 'worker-1',
      },
    ],
    sdk: 'const entries = await client.dlq.list();',
    cli: 'goflow dlq list',
  },
  {
    id: 'dlq.retry',
    group: 'dlq',
    method: 'POST',
    path: '/api/dlq/:id/retry',
    summary: 'Retry one entry',
    description:
      'Retries a DLQ entry by job ID with the same logic as `POST /api/jobs/:id/retry`: entries that exist only in the Redis DLQ are found and moved back to the queue. 404 if not found. Also served at `/api/queue/dlq/:id/retry`.',
    params: [jobIdParam],
    response: {
      status: 'retried',
      id: JOB_ID,
      job: { ...jobRecord, attempts: 0, updated_at: TS2 },
    },
    sdk: `await client.dlq.retry('${JOB_ID}');`,
    cli: `goflow dlq retry ${JOB_ID}`,
  },
  {
    id: 'dlq.retryAll',
    group: 'dlq',
    method: 'POST',
    path: '/api/dlq/retry-all',
    summary: 'Retry all entries',
    description:
      'Moves every DLQ entry (Redis and in-memory) back to the queue, resets the matching job records to `pending`, and emits `job.retried` for each. On failure returns 500 with `{ error, count }`, where `count` is how many were retried before the error. Also served at `/api/queue/dlq/retry-all`.',
    response: { status: 'retried', count: 4 },
    sdk: 'const { count } = await client.dlq.retryAll();',
    cli: 'goflow dlq retry-all',
  },
  {
    id: 'dlq.purgePost',
    group: 'dlq',
    method: 'POST',
    path: '/api/dlq/purge',
    summary: 'Purge (POST)',
    description: 'Deletes every DLQ entry (Redis and in-memory). 500 if Redis fails. Also served at `/api/queue/dlq/purge`.',
    response: { status: 'purged' },
    cli: 'goflow dlq purge',
  },
  {
    id: 'dlq.purge',
    group: 'dlq',
    method: 'DELETE',
    path: '/api/dlq',
    summary: 'Purge (DELETE)',
    description: 'Same as `POST /api/dlq/purge`. Also served at `DELETE /api/queue/dlq`.',
    response: { status: 'purged' },
    sdk: 'await client.dlq.purge();',
  },

  // ===== Events =====
  {
    id: 'events.list',
    group: 'events',
    method: 'GET',
    path: '/api/events',
    summary: 'List events',
    description:
      'Recent execution events. With Redis configured, events come from the Redis event store; otherwise from the last 1000 in-memory events, newest first. `job_id` filters to one job or workflow run. API events: `job.queued`, `job.retried`, `workflow.started`, `workflow.paused`, `workflow.resumed`, `workflow.signal`; attached workers add `job.started`, `job.completed`, `job.retried` (failed attempt re-enqueued), and `job.dlq` with `worker_id`, `error`, and `duration_ms` (handler time in milliseconds).',
    params: [
      { name: 'job_id', in: 'query', description: 'Only events for this job or workflow run.', example: JOB_ID },
      { name: 'limit', in: 'query', description: 'Maximum events. Default 50.', example: '20' },
    ],
    response: [
      {
        id: 'evt-1765102502418000000-9',
        type: 'job.completed',
        job_id: JOB_ID,
        job_type: 'send_email',
        timestamp: TS2,
        data: { status: 'completed', attempts: 0, retrying: false },
        worker_id: 'worker-1',
        duration_ms: 1298,
      },
      {
        id: 'evt-1765102501120000000-8',
        type: 'job.started',
        job_id: JOB_ID,
        job_type: 'send_email',
        timestamp: TS1,
        data: { status: 'running', attempts: 0, retrying: false },
        worker_id: 'worker-1',
      },
      {
        id: 'evt-1765102500000000000-3',
        type: 'job.queued',
        job_id: JOB_ID,
        job_type: 'send_email',
        timestamp: TS,
        data: { priority: 5 },
      },
    ],
    sdk: `const events = await client.events.list({ jobId: '${JOB_ID}', limit: 20 });`,
    cli: `goflow events -j ${JOB_ID} -n 20`,
  },

  // ===== Settings & Channels =====
  {
    id: 'settings.get',
    group: 'settings',
    method: 'GET',
    path: '/api/settings',
    summary: 'Get settings',
    description: 'Current runtime settings. `default_timeout` is in seconds.',
    response: {
      max_iterations: 10,
      default_timeout: 300,
      verbose_logging: false,
      allowed_origins: ['*'],
    },
    sdk: 'const settings = await client.settings.get();',
  },
  {
    id: 'settings.update',
    group: 'settings',
    method: 'PUT',
    path: '/api/settings',
    summary: 'Update settings',
    description:
      'Partial update held in memory: only the fields you send change. `default_timeout` accepts seconds (`120`, `1.5`) or a Go duration string (`"90s"`, `"5m"`). `allowed_origins` replaces the list (also used for `/ws` origin checks). Returns the full settings. 400 for invalid JSON, `max_iterations` ≤ 0, or `default_timeout` ≤ 0. `PATCH` is accepted too. `max_iterations` and `verbose_logging` apply to agents created afterwards; `default_timeout` to runs started afterwards.',
    body: {
      default_timeout: '2m',
      allowed_origins: ['https://app.example.com'],
    },
    response: {
      max_iterations: 10,
      default_timeout: 120,
      verbose_logging: false,
      allowed_origins: ['https://app.example.com'],
    },
    sdk: "await client.settings.update({\n  default_timeout: 120,\n  allowed_origins: ['https://app.example.com'],\n});",
  },
  {
    id: 'channels.publish',
    group: 'settings',
    method: 'POST',
    path: '/api/channels',
    summary: 'Publish to a channel',
    description:
      'Broadcasts a `channel.message` event on the topics `channel:<channel>`, `channel:<channel>:<topic>`, and `channels` to WebSocket clients subscribed to one of them (and to clients without subscriptions). Equivalent to sending a `publish` message over /ws. 400 without `channel`.',
    body: { channel: 'orders', topic: 'created', data: { orderId: 42 } },
    response: { status: 'published' },
    sdk: "// WebSocket equivalent (no REST helper in the SDK):\nclient.channel('orders').publish('created', { orderId: 42 });",
  },

  // ===== Tools =====
  {
    id: 'tools.search',
    group: 'tools',
    method: 'GET',
    path: '/api/tools',
    summary: 'Search tools',
    description:
      'Searches every tool the server exposes: `goflow.*` (this API as tools), `server.*` (the Go tool registry), `custom.*` (custom definitions), and one namespace per upstream MCP server. Results are compact summaries; `args` lists argument names with required ones ending in `*`. An empty `q` lists all tools. Only mounted when MCP is enabled (`Config.MCP`).',
    params: [
      { name: 'q', in: 'query', description: 'Search text. Empty lists every tool.', example: 'queue' },
      { name: 'limit', in: 'query', description: 'Maximum results.', example: '5' },
    ],
    response: {
      tools: [
        {
          name: 'goflow.queue_stats',
          description: 'Queue statistics: pending, running, completed, failed, DLQ size.',
          read_only: true,
          score: 3.2,
        },
        {
          name: 'goflow.queue_enqueue',
          description: 'Enqueue a background job.',
          args: ['name*', 'data', 'priority', 'delay_ms'],
          score: 2.7,
        },
      ],
    },
  },
  {
    id: 'tools.describe',
    group: 'tools',
    method: 'GET',
    path: '/api/tools/:name',
    summary: 'Describe a tool',
    description: 'Full description of one tool, including its JSON Schema `input_schema`. 404 if no tool has that name.',
    params: [toolNameParam],
    response: {
      name: 'goflow.queue_stats',
      source: 'goflow',
      description: 'Queue statistics: pending, running, completed, failed, DLQ size.',
      input_schema: { type: 'object', properties: {} },
      read_only: true,
    },
  },
  {
    id: 'tools.call',
    group: 'tools',
    method: 'POST',
    path: '/api/tools/:name/call',
    summary: 'Call a tool',
    description:
      'Calls one tool. The body is the arguments object (an empty body means `{}`, up to 4 MiB); the response wraps the tool output. 400 if the body is not JSON, 404 unknown tool, 504 on timeout, 502 when the tool fails.',
    params: [toolNameParam],
    body: {},
    response: {
      output: {
        pending: 3,
        scheduled: 1,
        running: 2,
        processing: 2,
        completed: 1284,
        completed_24h: 412,
        failed: 7,
        failed_24h: 2,
        retried: 15,
        dlq_size: 1,
        workers_active: 5,
        throughput: 1.35,
      },
    },
  },
  {
    id: 'tools.batch',
    group: 'tools',
    method: 'POST',
    path: '/api/tools/batch',
    summary: 'Batch tool calls',
    description:
      'Runs several calls in one request, in parallel where possible. A call can reference an earlier call\'s output with `{"$ref": "<id>.<path>"}` (the value) or `"${<id>.<path>}"` inside a string (its text); paths use dots, numeric indexes, and `*`. `select` projects each output to the paths you need. Options: `concurrency`, `max_output_bytes` (larger outputs are shrunk and marked `truncated`), `stop_on_error` (skip calls not yet started after a failure), and `return` (only these call IDs appear in `results`). 400 for an invalid request.',
    body: {
      calls: [
        { id: 'jobs', tool: 'goflow.jobs_list', args: { status: 'failed' }, select: ['*.id'] },
        { id: 'retry', tool: 'goflow.job_retry', args: { id: { $ref: 'jobs.0' } } },
      ],
      stop_on_error: true,
    },
    response: {
      results: [
        { id: 'jobs', tool: 'goflow.jobs_list', ok: true, output: [JOB_ID], duration_ms: 3 },
        {
          id: 'retry',
          tool: 'goflow.job_retry',
          ok: true,
          output: { status: 'retried', id: JOB_ID },
          duration_ms: 5,
        },
      ],
      duration_ms: 9,
    },
  },
  {
    id: 'tools.run',
    group: 'tools',
    method: 'POST',
    path: '/api/tools/run',
    summary: 'Run a code-mode script',
    description:
      'Runs JavaScript in an isolated sandbox (no filesystem, network, timers, or modules) with the tool API as globals: `tools.<source>.<tool>(args)`, `call(name, args)`, `parallel(calls)`, `parallelSettled(calls)`, `search(query, limit)`, `describe(name)`, and `console.log`. Only the script\'s return value and logs come back. Options: `timeout_ms`, `max_calls`, `max_output_bytes`. Script errors are reported in `error` with HTTP 200. 400 without `code`; 501 when code mode is disabled (`DisableCodeMode`).',
    body: {
      code: "const stats = await tools.goflow.queue_stats({});\nconst failed = await call('goflow.jobs_list', { status: 'failed' });\nconsole.log('failed jobs', failed.length);\nreturn { pending: stats.pending, failed: failed.map(j => j.id) };",
      timeout_ms: 10000,
      max_calls: 20,
    },
    response: {
      result: { pending: 3, failed: [JOB_ID] },
      logs: ['failed jobs 1'],
      calls: 2,
      duration_ms: 14,
    },
  },
  {
    id: 'tools.definitions.list',
    group: 'tools',
    method: 'GET',
    path: '/api/tools/definitions',
    summary: 'List custom tools',
    description:
      'Custom tool definitions stored by the server (persisted to `.goflow/tools.json` by default). Each one is exposed as `custom.<name>` in the tool API and over MCP. Only mounted when the custom tool store is available.',
    response: {
      tools: [{ ...weatherDefinition, created_at: TS, updated_at: TS }],
    },
  },
  {
    id: 'tools.definitions.create',
    group: 'tools',
    method: 'POST',
    path: '/api/tools/definitions',
    summary: 'Create a custom tool',
    description:
      'Creates an `http` tool (a templated HTTP request: `{{field}}` inserts an argument, `{{env.NAME}}` an allow-listed environment variable; in `body`, a string that is exactly `{{field}}` keeps the argument\'s JSON type; `select` projects the JSON response) or a `script` tool (`script.code` runs in the code-mode sandbox with `args` bound). `input_schema` is inferred from placeholders when omitted. Names are lowercase snake_case. Unknown fields are rejected. Returns 201. 400 invalid definition, 409 name taken.',
    body: weatherDefinition,
    response: { ...weatherDefinition, created_at: TS, updated_at: TS },
  },
  {
    id: 'tools.definitions.get',
    group: 'tools',
    method: 'GET',
    path: '/api/tools/definitions/:name',
    summary: 'Get a custom tool',
    description: 'One custom tool definition. 404 if it does not exist.',
    params: [definitionNameParam],
    response: { ...weatherDefinition, created_at: TS, updated_at: TS },
  },
  {
    id: 'tools.definitions.update',
    group: 'tools',
    method: 'PUT',
    path: '/api/tools/definitions/:name',
    summary: 'Replace a custom tool',
    description: 'Replaces a custom tool definition (send the whole definition). 400 invalid definition, 404 if it does not exist.',
    params: [definitionNameParam],
    body: {
      ...weatherDefinition,
      http: { ...weatherDefinition.http, select: ['temp_c', 'wind_kph', 'condition.text'] },
    },
    response: {
      ...weatherDefinition,
      http: { ...weatherDefinition.http, select: ['temp_c', 'wind_kph', 'condition.text'] },
      created_at: TS,
      updated_at: TS2,
    },
  },
  {
    id: 'tools.definitions.delete',
    group: 'tools',
    method: 'DELETE',
    path: '/api/tools/definitions/:name',
    summary: 'Delete a custom tool',
    description: 'Deletes a custom tool definition. 404 if it does not exist.',
    params: [definitionNameParam],
    response: { status: 'deleted' },
  },
  {
    id: 'tools.definitions.test',
    group: 'tools',
    method: 'POST',
    path: '/api/tools/definitions/:name/test',
    summary: 'Test a custom tool',
    description: 'Calls a custom tool with the body as its arguments and returns the output. 400 if the body is not JSON; 502 when the call fails.',
    params: [definitionNameParam],
    body: { city: 'Lyon' },
    response: { output: { temp_c: 7.5, 'condition.text': 'Light rain' } },
  },

  // ===== MCP =====
  {
    id: 'mcp.endpoint',
    group: 'mcp',
    method: 'POST',
    path: '/mcp',
    summary: 'MCP endpoint (Streamable HTTP)',
    description:
      'Model Context Protocol server over Streamable HTTP (JSON-RPC 2.0; `POST` carries requests, `GET` opens the server event stream, `DELETE` ends a session). Point an MCP client (Claude Code, Cursor, the MCP inspector) at `http://localhost:8080/mcp` with the API key as a Bearer token. In `gateway` mode (default) clients see `search_tools`, `describe_tools`, `call_tools`, and `run_code` (unless code mode is disabled); in `direct` mode every tool is its own MCP tool. Only mounted when MCP is enabled. The example shows a `tools/list` result in gateway mode (input schemas and long descriptions trimmed); use an MCP client rather than this playground.',
    response: {
      jsonrpc: '2.0',
      id: 2,
      result: {
        tools: [
          {
            name: 'search_tools',
            description:
              'Search available tools by keyword. Returns names, one-line descriptions and argument names (required args end with *).',
          },
          { name: 'describe_tools', description: 'Get full input schemas for specific tools before calling them.' },
          { name: 'call_tools', description: 'Call one or more tools in a single request; independent calls run in parallel. …' },
          { name: 'run_code', description: 'Run JavaScript that calls tools and returns only the final result. …' },
        ],
      },
    },
  },
  {
    id: 'mcp.servers.list',
    group: 'mcp',
    method: 'GET',
    path: '/api/mcp/servers',
    summary: 'List upstream MCP servers',
    description:
      'Upstream MCP servers whose tools are re-exported under their `name` namespace. `env` and `headers` values are masked. `tools` is the number of tools the server lists; `error` is set when listing fails.',
    response: { servers: [upstreamStatus] },
  },
  {
    id: 'mcp.servers.add',
    group: 'mcp',
    method: 'POST',
    path: '/api/mcp/servers',
    summary: 'Attach an MCP server',
    description:
      'Connects an upstream MCP server and adds its tools; persisted to `.goflow/mcp.json` by default. Give exactly one transport: `command` (+ `args`, `env`, `dir`) for stdio, or `url` (+ `headers`) for Streamable HTTP. `timeout` (nanoseconds) bounds connecting and each call (default 60 s). `name` may not contain `.`. Unknown fields are rejected. Returns 201 with the server status. 400 invalid config, 409 name taken, 502 when the server cannot be reached.',
    body: {
      name: 'github',
      command: 'npx',
      args: ['-y', '@modelcontextprotocol/server-github'],
      env: { GITHUB_PERSONAL_ACCESS_TOKEN: 'ghp_example' },
    },
    response: upstreamStatus,
  },
  {
    id: 'mcp.servers.remove',
    group: 'mcp',
    method: 'DELETE',
    path: '/api/mcp/servers/:name',
    summary: 'Detach an MCP server',
    description: 'Disconnects an upstream MCP server and removes its tools. 404 if no server has that name.',
    params: [
      {
        name: 'name',
        in: 'path',
        required: true,
        description: 'Upstream server name.',
        example: 'github',
      },
    ],
    response: { status: 'removed', name: 'github' },
  },
  {
    id: 'health.ready',
    group: 'health',
    method: 'GET',
    path: '/ready',
    summary: 'Readiness probe',
    description: 'Returns 200 when the workflow engine and queue are initialized, or 503 if any core subsystem is unavailable.',
    response: { status: 'ready', version: `v${BUILD_VERSION}`, checks: { engine: 'ok', queue: 'ok' } },
  },
  {
    id: 'memory.add',
    group: 'memory',
    method: 'POST',
    path: '/api/memory/memories',
    summary: 'Add memories',
    description: 'Extracts and reconciles long-term facts from messages or text, scoped by user, agent, or run.',
    body: { user_id: 'ada', messages: [{ role: 'user', content: 'Prefer pnpm over npm.' }] },
    response: { results: [{ id: 'mem_1', memory: 'Prefers pnpm over npm', event: 'ADD' }] },
  },
  {
    id: 'memory.search',
    group: 'memory',
    method: 'POST',
    path: '/api/memory/memories/search',
    summary: 'Search memories',
    description: 'Hybrid vector and keyword recall across stored long-term memories.',
    body: { user_id: 'ada', query: 'package manager preference', limit: 5 },
    response: { results: [{ id: 'mem_1', memory: 'Prefers pnpm over npm', score: 0.94 }] },
  },
  {
    id: 'traces.list',
    group: 'traces',
    method: 'GET',
    path: '/api/traces',
    summary: 'List recent traces',
    description: 'Query recent trace summaries with optional kind, status, text, and time-range filters.',
    response: { traces: [{ trace_id: '4bf92f3577b34da6a3ce929d0e0e4736', name: 'POST /api/ai/generate', status: 'ok', duration_ms: 412 }] },
  },
  {
    id: 'workflowkit.workflows.list',
    group: 'workflow-kit',
    method: 'GET',
    path: '/api/workflow-kit/workflows',
    summary: 'List Workflow Kit workflows',
    description: 'Returns tenant-scoped end-user workflow definitions.',
    response: { workflows: [{ id: 'wf_1', name: 'New signup onboarding', enabled: true, version: 2 }] },
  },
  {
    id: 'factory.projects.list',
    group: 'factory',
    method: 'GET',
    path: '/api/factory/v1/projects',
    summary: 'List Factory projects',
    description: 'Returns configured software factory projects, execution modes, and delivery policies.',
    response: { projects: [{ id: 'proj_1', key: 'GF', name: 'GoFlow', execution_mode: 'pipeline' }] },
  },
  {
    id: 'harness.sessions.create',
    group: 'harness',
    method: 'POST',
    path: '/api/harness/sessions',
    summary: 'Create coding harness session',
    description: 'Creates a new coding-agent harness session (requires GOFLOW_HARNESS=1).',
    body: { model: 'anthropic/claude-sonnet-4-5', work_dir: '.' },
    response: { id: 'sess_1', model: 'anthropic/claude-sonnet-4-5', profile: 'safe' },
  },
  {
    id: 'harness.sessions.prompt',
    group: 'harness',
    method: 'POST',
    path: '/api/harness/sessions/:id/prompt',
    summary: 'Stream a prompt to a harness session',
    description: 'Runs a turn in the coding-agent session and streams tool calls and text deltas over SSE.',
    params: [{ name: 'id', in: 'path', required: true, description: 'Session ID.', example: 'sess_1' }],
    body: { prompt: 'Run go test ./... and summarize failures.' },
    stream: 'sse',
    response: { type: 'done', text: 'All tests passed.' },
  },
  {
    id: 'ai.transcribe',
    group: 'ai',
    method: 'POST',
    path: '/api/ai/transcribe',
    summary: 'Transcribe audio to text',
    description:
      'Speech-to-text transcription using a configured core.Transcriber provider (e.g. OpenAI Whisper or Groq Whisper). Accepts base64-encoded audio bytes.',
    body: { audio: 'UklGRiQAAABXQVZF', filename: 'clip.wav', language: 'en', model: 'whisper-1' },
    response: { text: 'Hello from GoFlow.', language: 'en', duration: 1.4, model: 'whisper-1', provider: 'openai' },
  },
  {
    id: 'ai.speech',
    group: 'ai',
    method: 'POST',
    path: '/api/ai/speech',
    summary: 'Synthesize speech from text',
    description:
      'Text-to-speech synthesis using a configured core.SpeechSynthesizer provider. Returns base64-encoded audio bytes and MIME type.',
    body: { text: 'Welcome to GoFlow.', voice: 'alloy', format: 'mp3', model: 'tts-1' },
    response: { audio: 'SUQzAwAAAA==', mime: 'audio/mpeg', format: 'mp3', model: 'tts-1', provider: 'openai' },
  },
  {
    id: 'ai.images',
    group: 'ai',
    method: 'POST',
    path: '/api/ai/images',
    summary: 'Generate images from text',
    description: 'Text-to-image generation using a configured core.ImageGenerator provider (e.g. OpenAI gpt-image-1).',
    body: { prompt: 'A minimalist gopher running through a workflow graph', size: '1024x1024', n: 1 },
    response: { images: [{ data: 'iVBORw0KGgo=', mime: 'image/png' }], model: 'gpt-image-1', provider: 'openai' },
  },
];

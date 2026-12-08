# @nuulab/goflow

JavaScript/TypeScript SDK for the GoFlow AI orchestration framework.

## Installation

```bash
npm install @nuulab/goflow
# or: bun add @nuulab/goflow | pnpm add @nuulab/goflow | yarn add @nuulab/goflow
```

## Quick Start

```typescript
import { GoFlowClient } from '@nuulab/goflow';

const client = new GoFlowClient({
  baseUrl: 'http://localhost:8080',
  apiKey: process.env.GOFLOW_API_KEY, // optional Bearer token
});

await client.connect();

// Run an AI agent
const agent = client.agent('my-agent');
const result = await agent.run('What is the weather in NYC?');
console.log(result.output);

// Stream agent output
for await (const chunk of agent.runStream('Write a poem about AI')) {
  process.stdout.write(chunk);
}

client.disconnect();
```

## AI SDK (`client.ai`)

```typescript
// Text generation (supports unified "provider/model" + Gateway routing)
const gen = await client.ai.generateText({
  model: 'openai/gpt-4o',
  instructions: 'You are concise.',
  prompt: 'Summarize durable workflows.',
  gateway: { sort: 'cost', fallbacks: ['anthropic/claude-3-7-sonnet'] },
});

// Typed structured object output
const structured = await client.ai.generateObject<{ priority: string; tags: string[] }>({
  model: 'openai/gpt-4o',
  prompt: 'Classify: Checkout fails with 502',
  schema: {
    type: 'object',
    properties: {
      priority: { type: 'string', enum: ['low', 'medium', 'high'] },
      tags: { type: 'array', items: { type: 'string' } },
    },
    required: ['priority', 'tags'],
  },
});

// Stream SSE parts
for await (const part of client.ai.streamText({ prompt: 'Hello' })) {
  if (part.type === 'text-delta' && part.text) {
    process.stdout.write(part.text);
  }
}

// Embeddings
const { embedding } = await client.ai.embed('semantic query');
const { embeddings } = await client.ai.embedMany(['doc 1', 'doc 2']);
```

## AI Gateway (`client.gateway`)

```typescript
const providers = await client.gateway.providers();
const stats = await client.gateway.stats();
const routed = await client.gateway.generate({
  model: 'openai/gpt-4o',
  prompt: 'Hello via gateway',
  routing: { order: ['anthropic', 'openai'], allow_byok_fallback: true },
});
```

## Managed Connect (`client.connectors`)

```typescript
const catalog = await client.connectors.discover('github');
await client.connectors.create({ provider: 'github', name: 'acme-gh', auth_type: 'oauth2' });
await client.connectors.attach('github/acme-gh', 'proj-1', 'production');
const token = await client.connectors.getToken({
  connector: 'github/acme-gh',
  subject: { type: 'user', id: 'user-1' },
  project_id: 'proj-1',
});

// Inbound HMAC webhook triggers
await client.connectors.registerTrigger({ connector: 'github/acme-gh', event: 'push' });
await client.connectors.dispatchTrigger('github/acme-gh', 'push', { ref: 'main' });
```

## Durable Agent Workspace (`client.workspace`)

```typescript
const turn = await client.workspace.run({
  session_id: 'ops-session-1',
  principal: 'user-1',
  message: 'Deploy staging and remember my preference for canary rollouts.',
});

const sessions = await client.workspace.listSessions();
const skills = await client.workspace.listSkills();
await client.workspace.saveMemory({ slot: 'default', principal: 'user-1', key: 'deploy', value: 'canary' });
```

## Workflows, Hooks, Webhooks & Step Streams

```typescript
const wf = client.workflow('order-process');
const run = await wf.start({ orderId: 123 });

await client.workflow(run.id).pause();
await client.workflow(run.id).resume();
await client.workflow(run.id).signal('approval', { approved: true });

// Durable hooks & webhooks
await client.resumeWorkflowHook('hook-token', { approved: true });
await client.triggerWorkflowWebhook('webhook-token', { event: 'paid' });

// Stream workflow step chunks via SSE
for await (const chunk of client.workflow(run.id).stream()) {
  console.log(chunk.step_name, chunk.data);
}
```

## Queues, DLQ, Events, Settings & Channels

```typescript
const job = await client.queue.enqueue('email', { to: 'user@example.com' }, { priority: 10 });
const stats = await client.queue.stats();
const upcoming = await client.queue.scheduled(20); // delayed jobs, soonest first
const schedules = await client.schedules.list(); // cron schedules (404 GoFlowError without a cron scheduler)
const dlqEntries = await client.dlq.list();
await client.dlq.retryAll();
const recentEvents = await client.events.list({ limit: 20 });

const currentSettings = await client.settings.get();
await client.settings.update({ max_iterations: 20 });

const channel = client.channel('updates');
channel.subscribe('status', (data) => console.log(data));
channel.publish('status', { ok: true });
```

## Tools, MCP, Memory, Traces & Factory

Each needs the matching feature enabled on the server; otherwise its routes answer 404.

```typescript
// Tool hub (/api/tools) and custom tools (/api/tools/definitions)
const tools = await client.tools.search('failed jobs', 5);
const jobs = await client.tools.call('goflow.jobs_list', { status: 'failed' });
await client.tools.batch({ calls: [{ id: 'a', tool: 'goflow.queue_stats' }] });
await client.tools.definitions.create({ name: 'weather', description: 'Weather', kind: 'http', http: { method: 'GET', url: 'https://api.example.com/{{city}}' } });

// Upstream MCP servers (/api/mcp/servers)
await client.mcp.addServer({ name: 'docs', url: 'https://mcp.example.com/mcp' });

// Long-term memory (/api/memory)
await client.memory.add({ user_id: 'u1', text: 'I am vegetarian' });
const hits = await client.memory.search({ user_id: 'u1', query: 'dinner' });

// Traces (/api/traces)
const failing = await client.traces.list({ status: 'error', since: '1h' });
for await (const span of client.traces.stream({ trace_id: failing[0].trace_id })) console.log(span.name);

// Software factory (/api/factory/v1)
const wo = await client.factory.workOrders.create(projectId, { title: 'Add password reset', risk_tier: 't2' });
const mission = await client.factory.workOrders.start(wo.id);
for await (const ev of client.factory.events({ mission_id: mission.id })) console.log(ev.type);
```

## Errors

Every failed request rejects with a `GoFlowError` carrying the HTTP `status`, an optional `code`, the response `body`, and the server's `{ error }` message:

```typescript
import { GoFlowError } from '@nuulab/goflow';

try {
  await client.agent('support').run('hello');
} catch (err) {
  if (err instanceof GoFlowError && err.status === 409) {
    // agent is already running
  }
}
```

Leaving a stream loop early (`break`) cancels the response body and aborts the HTTP request.

## Framework-Agnostic UI Client (`createChat`, `createMonitor`, `@nuulab/goflow/ui`)

Zero runtime dependencies, SSR-safe (`WebSocket` guarded, optional `baseUrl: ''` for same-origin proxies, and custom `fetch` injection for SvelteKit/Next.js):

```typescript
// React 18+ (useSyncExternalStore)
const chat = client.createChat({ model: 'openai/gpt-4o', mode: 'ai' }); // or mode: 'agent' | 'workspace'
const state = useSyncExternalStore(chat.subscribe, chat.getSnapshot, chat.getSnapshot);

// Svelte ($store syntax via asSvelteStore)
const chatStore = client.createChat({ model: 'openai/gpt-4o' }).asSvelteStore();
// template uses $chatStore.messages

// Vue / Solid / Vanilla JS
const stopWatching = chat.watch((state) => {
  console.log(state.status, state.messages);
});

// Live dashboard telemetry monitor
const monitor = client.createMonitor({ pollIntervalMs: 5000, autoStart: true });
```

## License

MIT © Nuulab

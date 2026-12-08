/**
 * What the "See it flow" explorer shows: four modes, each a small model of a
 * real GoFlow concept, with the docs page that explains it. Shared by the 3D
 * scene (flow-scene.ts) and the React shell (components/home/system-explorer.tsx),
 * which also uses it for the 2D fallback.
 */

export type ModeId = 'queue' | 'workflow' | 'mcp' | 'trace';

export interface NodeInfo {
  id: string;
  /** Short label drawn next to the node. */
  label: string;
  /** Tooltip / detail title. */
  title: string;
  body: string;
  href: string;
}

export interface ActionInfo {
  id: string;
  label: string;
  /** What the 2D fallback logs when this action runs. */
  fallback: string[];
}

export interface ModeInfo {
  id: ModeId;
  tab: string;
  title: string;
  blurb: string;
  href: string;
  hrefLabel: string;
  actions: ActionInfo[];
  nodes: NodeInfo[];
  /** Node ids per column, for the 2D fallback diagram. */
  columns: string[][];
}

export const MODES: ModeInfo[] = [
  {
    id: 'queue',
    tab: 'Queues',
    title: 'Jobs through a queue into workers',
    blurb:
      'Enqueue a job and watch a free worker claim it. A failed job goes back on the queue until it has used its attempts, then lands in the dead-letter queue.',
    href: '/docs/guide/queues',
    hrefLabel: 'Queues & workers guide',
    actions: [
      { id: 'send', label: 'Send a job', fallback: ['job enqueued', 'worker claimed the job', 'job completed'] },
      { id: 'priority', label: 'Priority job', fallback: ['priority job enqueued at the head of the queue', 'worker claimed it first'] },
      { id: 'burst', label: 'Burst ×8', fallback: ['8 jobs enqueued', '3 workers drain the queue in parallel'] },
    ],
    nodes: [
      {
        id: 'producer',
        label: 'API · enqueue',
        title: 'Producer',
        body: 'Your code or POST /api/queue/enqueue adds typed jobs with a priority, attempts and optional delay.',
        href: '/docs/guide/queues',
      },
      {
        id: 'queue',
        label: 'queue',
        title: 'Queue',
        body: 'Redis, DragonflyDB, PostgreSQL or in-memory. Higher priority jobs are claimed first.',
        href: '/docs/guide/queues',
      },
      {
        id: 'w1',
        label: 'worker 1',
        title: 'Workers',
        body: 'goflow worker processes claim jobs concurrently and run your handler for each job type.',
        href: '/docs/guide/scaling',
      },
      { id: 'w2', label: 'worker 2', title: 'Workers', body: 'Run as many as you need; each claims one job at a time per slot.', href: '/docs/guide/scaling' },
      { id: 'w3', label: 'worker 3', title: 'Workers', body: 'Scale workers separately from the API with server, worker and scheduler modes.', href: '/docs/guide/scaling' },
      { id: 'done', label: 'completed', title: 'Completed', body: 'Finished jobs, with their result and trace.', href: '/docs/guide/queues' },
      {
        id: 'dlq',
        label: 'dead letters',
        title: 'Dead-letter queue',
        body: 'Jobs that used every attempt wait here for inspection and a manual retry (goflow dlq).',
        href: '/docs/guide/queues',
      },
    ],
    columns: [['producer'], ['queue'], ['w1', 'w2', 'w3'], ['done', 'dlq']],
  },
  {
    id: 'workflow',
    tab: 'Workflows',
    title: 'A durable workflow, step by step',
    blurb:
      'Run an order workflow: a retried step, two steps in parallel, then a human approval that can wait as long as it needs. Reject it to see the compensation path.',
    href: '/docs/guide/workflows',
    hrefLabel: 'Workflows guide',
    actions: [
      { id: 'run', label: 'Run workflow', fallback: ['run started', 'charge retried and succeeded', 'fraud check and reserve ran in parallel', 'waiting for approval'] },
      { id: 'approve', label: 'Approve', fallback: ['approved', 'order shipped', 'customer notified, run completed'] },
      { id: 'reject', label: 'Reject', fallback: ['rejected', 'compensation: charge refunded', 'customer notified, run compensated'] },
    ],
    nodes: [
      { id: 'trigger', label: 'webhook', title: 'Trigger', body: 'Start runs from code, the REST API, cron schedules or signed webhooks.', href: '/docs/guide/workflows' },
      { id: 'charge', label: 'charge card', title: 'Step with retries', body: 'Each step can set retries and a timeout. State is saved before every step.', href: '/docs/guide/durable-workflows' },
      { id: 'fraud', label: 'fraud check', title: 'Parallel step', body: 'workflow.Parallel runs branches together and waits for all, any or a count.', href: '/docs/guide/workflows' },
      { id: 'reserve', label: 'reserve stock', title: 'Parallel step', body: 'Branches share run state through concurrency-safe accessors.', href: '/docs/guide/workflows' },
      { id: 'approve', label: 'approval', title: 'Human approval', body: 'A hook pauses the run until someone resumes it over the API or a webhook URL.', href: '/docs/guide/durable-workflows' },
      { id: 'ship', label: 'ship order', title: 'Happy path', body: 'Runs once the approval hook resumes with an approval.', href: '/docs/guide/workflows' },
      { id: 'refund', label: 'refund', title: 'Compensation', body: 'Compensate handlers undo earlier steps when a run fails or is rejected.', href: '/docs/guide/workflows' },
      { id: 'notify', label: 'notify', title: 'Final step', body: 'Every step streams over SSE and appears in the console timeline.', href: '/docs/guide/console' },
    ],
    columns: [['trigger'], ['charge'], ['fraud', 'reserve'], ['approve'], ['ship', 'refund'], ['notify']],
  },
  {
    id: 'mcp',
    tab: 'MCP hub',
    title: 'Tools fanning out from the MCP gateway',
    blurb:
      'In gateway mode a client sees four meta-tools instead of every schema. Search the catalog, batch calls in one round trip, or loop over tools in a sandbox and return only the answer.',
    href: '/docs/guide/tool-hub',
    hrefLabel: 'Tool hub guide',
    actions: [
      { id: 'search', label: 'search_tools', fallback: ['search_tools("open issues") matched 2 tools'] },
      { id: 'batch', label: 'call_tools', fallback: ['call_tools: 3 calls in one round trip', 'results joined with $ref and trimmed with select'] },
      { id: 'code', label: 'run_code', fallback: ['run_code: a sandboxed loop called a tool 4 times', 'only the final value returned'] },
    ],
    nodes: [
      { id: 'claude', label: 'Claude', title: 'MCP clients', body: 'Claude, ChatGPT, Cursor and Codex connect over Streamable HTTP at /mcp or stdio (goflow mcp serve).', href: '/docs/guide/mcp' },
      { id: 'cursor', label: 'Cursor', title: 'MCP clients', body: 'goflow mcp config prints a ready-made client config.', href: '/docs/guide/mcp' },
      { id: 'agent', label: 'your agent', title: 'GoFlow agents', body: 'Agents and the AI SDK call the same hub as tools.', href: '/docs/guide/agents' },
      { id: 'hub', label: 'MCP gateway', title: 'Tool hub', body: 'search_tools, describe_tools, call_tools and run_code in front of every tool.', href: '/docs/guide/tool-hub' },
      { id: 'sandbox', label: 'code mode', title: 'Code mode', body: 'Sandboxed JavaScript calls tools in loops and joins and returns only the final value.', href: '/docs/guide/tool-hub' },
      { id: 'github', label: 'github', title: 'Upstream MCP server', body: 'Attach any MCP server with goflow mcp add; its tools join the hub.', href: '/docs/guide/mcp' },
      { id: 'slack', label: 'slack', title: 'Connector', body: 'Connect manages OAuth, API-key and MCP connectors with short-lived tokens.', href: '/docs/guide/connect' },
      { id: 'linear', label: 'linear', title: 'Connector', body: 'Installations and project links are scoped per user or tenant.', href: '/docs/guide/connect' },
      { id: 'postgres', label: 'postgres', title: 'Custom tool', body: 'HTTP and script tools created at runtime, with SSRF protection and an env allow-list.', href: '/docs/guide/tools' },
      { id: 'browser', label: 'browser', title: 'Built-in toolkit', body: 'Web, file, shell, git, data and math toolkits, sandboxed.', href: '/docs/guide/tools' },
      { id: 'memory', label: 'memory', title: 'Memory tools', body: 'memory.* tools give agents and MCP clients long-term memory.', href: '/docs/guide/memory' },
      { id: 'queue', label: 'goflow.*', title: 'GoFlow itself', body: 'Queues, workflows and agents are tools too, so clients can drive GoFlow.', href: '/docs/guide/mcp' },
    ],
    columns: [['claude', 'cursor', 'agent'], ['hub', 'sandbox'], ['github', 'slack', 'linear', 'postgres', 'browser', 'memory', 'queue']],
  },
  {
    id: 'trace',
    tab: 'Tracing',
    title: 'One request as a span tree',
    blurb:
      'One trace follows a request across HTTP, the workflow, the agent, every model attempt, tools and queue jobs. Replay it, or outline the critical path like the console does.',
    href: '/docs/guide/tracing',
    hrefLabel: 'Tracing guide',
    actions: [
      { id: 'trace', label: 'Trace a request', fallback: ['trace started', '9 spans recorded across 4 services', 'trace completed'] },
      { id: 'critical', label: 'Critical path', fallback: ['critical path: request → workflow → approval → send_email'] },
    ],
    nodes: [
      { id: 'http', label: 'POST /api/refunds', title: 'HTTP span', body: 'The root span. W3C traceparent headers join traces across services.', href: '/docs/guide/tracing' },
      { id: 'wf', label: 'workflow refund-request', title: 'Workflow span', body: 'One span per run execution, with run_id, status and step events.', href: '/docs/guide/tracing' },
      { id: 'agent', label: 'agent support-agent', title: 'Agent span', body: 'Iterations, tool calls and the final answer.', href: '/docs/guide/agents' },
      { id: 'llm1', label: 'llm anthropic · 503', title: 'Model attempt (failed)', body: 'Every LLM attempt is a span, so failover is visible.', href: '/docs/guide/gateway' },
      { id: 'llm2', label: 'llm openai · fallback', title: 'Model attempt', body: 'Tokens, cost and the failover chain, in the console model-call view.', href: '/docs/guide/gateway' },
      { id: 'tool', label: 'tool stripe.lookup', title: 'Tool span', body: 'Arguments and results; attributes named like secrets are redacted.', href: '/docs/guide/tracing' },
      { id: 'wait', label: 'await approval', title: 'Hook wait', body: 'The run paused on a hook until a person approved it.', href: '/docs/guide/durable-workflows' },
      { id: 'job', label: 'queue send_email', title: 'Queue job span', body: 'Trace context travels in job metadata, so the worker continues the same trace.', href: '/docs/guide/queues' },
      { id: 'mail', label: 'smtp send', title: 'Worker span', body: 'Spans persist to JSONL and export over OTLP/HTTP.', href: '/docs/guide/console' },
    ],
    columns: [['http'], ['wf'], ['agent', 'wait', 'job'], ['llm1', 'llm2', 'tool', 'mail']],
  },
];

export const MODE_BY_ID = Object.fromEntries(MODES.map((m) => [m.id, m])) as Record<ModeId, ModeInfo>;

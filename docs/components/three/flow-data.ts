/**
 * What the "See it flow" explorer shows: four modes, each a small model of a
 * real GoFlow concept, with the docs page that explains it. Shared by the 3D
 * scene (flow-scene.ts) and the React shell (components/home/system-explorer.tsx),
 * which also uses it for the 2D fallback.
 */

export type ModeId = 'queue' | 'workflow' | 'mcp' | 'trace' | 'factory';

export type FactoryExecId = 'pipeline' | 'loop' | 'swarm' | 'foreman' | 'self_healing';
export type FactoryDeliveryId = 'tiered' | 'pr' | 'release' | 'fleet' | 'dark';

export interface FactoryOption<T extends string> {
  id: T;
  label: string;
  short: string;
  blurb: string;
}

export const FACTORY_EXECS: FactoryOption<FactoryExecId>[] = [
  {
    id: 'pipeline',
    label: 'Pipeline',
    short: 'plan → build → validate → critic',
    blurb: 'Structured stage pipeline with separate SA planner, dev/fixer builder, independent validator, and critic.',
  },
  {
    id: 'loop',
    label: 'Agentic Loop',
    short: 'Ralph / dark loop + harness',
    blurb: 'Single-thread continuous plan → act → observe loop wrapped in an Agent Harness with back-pressure checks and stall detection.',
  },
  {
    id: 'swarm',
    label: 'Agent Swarm',
    short: 'peer SwarmBoard + voting',
    blurb: 'Decentralized peers share a SwarmBoard, run read-only research in parallel, debate proposals, vote, and spawn specialists.',
  },
  {
    id: 'foreman',
    label: 'Foreman DAG',
    short: 'tech lead → specialists',
    blurb: 'A central Foreman decomposes the spec into a subtask DAG and routes handoffs to triage, dev, QA, security, and critic workers.',
  },
  {
    id: 'self_healing',
    label: 'Self-Healing CI',
    short: 'CI / Sentinel → auto-fix',
    blurb: 'Inbound CI failures, error logs, or Sentinel alerts deduplicate through trigger rules and spin up autonomous repair loops.',
  },
];

export const FACTORY_DELIVERIES: FactoryOption<FactoryDeliveryId>[] = [
  {
    id: 'tiered',
    label: 'Tiered',
    short: 't0–t2 auto · t3 human',
    blurb: 'Auto-merges t0–t2 on a verified Ed25519 receipt; t3 work stops for one person to approve.',
  },
  {
    id: 'pr',
    label: 'PR Factory',
    short: 'human review per PR',
    blurb: 'Runs missions in parallel with signed QA receipts, but always pauses on human review before merging any PR.',
  },
  {
    id: 'release',
    label: 'Release Factory',
    short: 'batched release/<key>',
    blurb: 'Assembles multiple missions onto a release/<key> staging branch, signs one batch receipt, and promotes on one approval.',
  },
  {
    id: 'fleet',
    label: 'Fleet Factory',
    short: 'bounded blast-radius auto',
    blurb: 'Zero-human merge strictly within FleetPolicy label, path, and diff-size guardrails; out-of-scope work defers to review.',
  },
  {
    id: 'dark',
    label: 'Dark Factory',
    short: 'autonomous + debt ledger',
    blurb: 'Ships verified passing receipts straight to main while recording unreviewed lines in the Comprehension Debt ledger.',
  },
];

const FACTORY_NODE_CONFIGS: Record<
  FactoryExecId,
  {
    intake: Pick<NodeInfo, 'label' | 'title' | 'body' | 'href'>;
    lead: Pick<NodeInfo, 'label' | 'title' | 'body' | 'href'>;
    workerA: Pick<NodeInfo, 'label' | 'title' | 'body' | 'href'>;
    workerB: Pick<NodeInfo, 'label' | 'title' | 'body' | 'href'>;
    workerC: Pick<NodeInfo, 'label' | 'title' | 'body' | 'href'>;
  }
> = {
  pipeline: {
    intake: {
      label: 'work order',
      title: 'Work order',
      body: 'A scoped task (keyed like GF-12) with acceptance criteria, risk tier (t0–t3) and labels.',
      href: '/docs/guide/factory',
    },
    lead: {
      label: 'plan · SA',
      title: 'Solution architect (read-only)',
      body: 'Reads the repository and emits a structured plan of steps and files before any edit starts.',
      href: '/docs/guide/factory',
    },
    workerA: {
      label: 'implement',
      title: 'Dev / Fixer agent',
      body: 'Edits code inside an isolated git worktree; later attempts switch to the Fixer role with failure findings.',
      href: '/docs/guide/factory',
    },
    workerB: {
      label: 'validate',
      title: 'Acceptance validator',
      body: 'Independently checks every acceptance criterion against the diff and workspace files.',
      href: '/docs/guide/factory',
    },
    workerC: {
      label: 'critic',
      title: 'Code-standard critic',
      body: 'Reviews code quality, edge cases and policy rules; blocking findings loop back to the Fixer.',
      href: '/docs/guide/factory',
    },
  },
  loop: {
    intake: {
      label: 'work order',
      title: 'Work order (loop mode)',
      body: 'Dispatched with execution_mode: "loop" for continuous single-thread iteration.',
      href: '/docs/guide/factory-modes',
    },
    lead: {
      label: 'agent harness',
      title: 'Deterministic Agent Harness',
      body: 'Wraps the loop with token/duration budgets, scratchpad tools, denied paths and stall detection.',
      href: '/docs/guide/factory-modes#agent-harness-cross-cutting-wrapper',
    },
    workerA: {
      label: 'loop turn',
      title: 'Ralph / dark loop agent',
      body: 'Runs a continuous plan → act → observe cycle in the worktree until exit criteria pass.',
      href: '/docs/guide/factory-modes',
    },
    workerB: {
      label: 'back-pressure',
      title: 'Back-pressure checks',
      body: 'Runs deterministic project tests after each turn and feeds failing output directly back into the loop.',
      href: '/docs/guide/factory-modes#agent-harness-cross-cutting-wrapper',
    },
    workerC: {
      label: 'stall guard',
      title: 'Stall & path guard',
      body: 'Hashes failure fingerprints to halt repeated stalls early and blocks writes to denied paths.',
      href: '/docs/guide/factory-modes#agent-harness-cross-cutting-wrapper',
    },
  },
  swarm: {
    intake: {
      label: 'work order',
      title: 'Work order (swarm mode)',
      body: 'Dispatched with execution_mode: "swarm" for decentralized peer-to-peer problem solving.',
      href: '/docs/guide/factory-modes',
    },
    lead: {
      label: 'SwarmBoard',
      title: 'Shared SwarmBoard',
      body: 'Thread-safe board for peer messages, approach proposals, votes, subtasks and dynamic spawn_peer calls.',
      href: '/docs/guide/factory-modes',
    },
    workerA: {
      label: 'explorer',
      title: 'Explorer peer (parallel)',
      body: 'Maps the codebase concurrently with other read-only peers and posts findings to the SwarmBoard.',
      href: '/docs/guide/factory-modes',
    },
    workerB: {
      label: 'architect',
      title: 'Architect peer (parallel)',
      body: 'Proposes approaches, critiques trade-offs and votes until consensus_threshold is reached.',
      href: '/docs/guide/factory-modes',
    },
    workerC: {
      label: 'implementer',
      title: 'Implementer peer (serialized)',
      body: 'Claims subtasks and applies the winning proposal to the git workspace without conflicting writes.',
      href: '/docs/guide/factory-modes',
    },
  },
  foreman: {
    intake: {
      label: 'work order',
      title: 'Work order (foreman mode)',
      body: 'Dispatched with execution_mode: "foreman" for hierarchical specialist orchestration.',
      href: '/docs/guide/factory-modes',
    },
    lead: {
      label: 'Foreman DAG',
      title: 'Foreman / Tech Lead',
      body: 'Decomposes the work order into a dependency DAG of subtasks and coordinates specialist handoffs.',
      href: '/docs/guide/factory-modes',
    },
    workerA: {
      label: 'triage',
      title: 'Triage specialist',
      body: 'Scopes affected packages, reproduces issues and hands structured findings to downstream workers.',
      href: '/docs/guide/factory-modes',
    },
    workerB: {
      label: 'dev + qa',
      title: 'Coder & QA specialists',
      body: 'Builds the fix and writes targeted tests; re-dispatched automatically on blocking reviews.',
      href: '/docs/guide/factory-modes',
    },
    workerC: {
      label: 'security',
      title: 'Security & critic review',
      body: 'Audits diffs for unsafe patterns and passes structured ForemanHandoff results before the QA gate.',
      href: '/docs/guide/factory-modes',
    },
  },
  self_healing: {
    intake: {
      label: 'CI failure',
      title: 'Inbound system event',
      body: 'CI build failure, error log spike, security alert or goflow-sentinel watchdog incident.',
      href: '/docs/guide/factory-modes#event-driven--self-healing-ci-loops',
    },
    lead: {
      label: 'dedup trigger',
      title: 'Trigger rule & cooldown',
      body: 'Matches branch and severity filters, deduplicates failure fingerprints, enforces concurrency caps and creates a work order.',
      href: '/docs/guide/factory-modes#event-driven--self-healing-ci-loops',
    },
    workerA: {
      label: 'loop fixer',
      title: 'Autonomous repair loop',
      body: 'Inspects failure logs and stack traces in a fresh worktree and iterates on a minimal fix.',
      href: '/docs/guide/factory-modes#event-driven--self-healing-ci-loops',
    },
    workerB: {
      label: 'harness check',
      title: 'Back-pressure test suite',
      body: 'Re-runs the failing build/test commands locally until the exact failure is resolved.',
      href: '/docs/guide/factory-modes#agent-harness-cross-cutting-wrapper',
    },
    workerC: {
      label: 'diff guard',
      title: 'Scope & path guard',
      body: 'Ensures the self-healing patch stays bounded and never touches denied paths or secrets.',
      href: '/docs/guide/factory-modes#agent-harness-cross-cutting-wrapper',
    },
  },
};

const FACTORY_DELIVERY_NODES: Record<
  FactoryDeliveryId,
  {
    gate: Pick<NodeInfo, 'label' | 'title' | 'body' | 'href'>;
    ship: Pick<NodeInfo, 'label' | 'title' | 'body' | 'href'>;
    meta: Pick<NodeInfo, 'label' | 'title' | 'body' | 'href'>;
  }
> = {
  tiered: {
    gate: {
      label: 'merge policy',
      title: 'Tiered merge decision',
      body: 'Pure decision function: t0–t2 auto-merge on a verified passing receipt; t3 waits for one human approval.',
      href: '/docs/guide/factory#risk-tiers',
    },
    ship: {
      label: 'main branch',
      title: 'Default branch',
      body: 'Compare-and-swap merge at the exact receipt head_sha; never force-merges if the head moved.',
      href: '/docs/guide/factory',
    },
    meta: {
      label: 'telemetry',
      title: 'Self-Improving telemetry',
      body: 'Tracks merge/failure rates and runs a read-only meta-agent to propose rollbackable prompt & harness tunings.',
      href: '/docs/guide/factory-modes#self-improving-factory',
    },
  },
  pr: {
    gate: {
      label: 'PR review',
      title: 'PR Factory human gate',
      body: 'Opens/updates a PR with the signed QA receipt and requires human approval on every PR regardless of tier.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
    ship: {
      label: 'merged PR',
      title: 'Default branch (after approval)',
      body: 'Merges only after a named person approves the exact receipt head commit.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
    meta: {
      label: 'telemetry',
      title: 'Self-Improving telemetry',
      body: 'Analyzes PR turnaround, QA retries and reviewer rejections to propose prompt improvements.',
      href: '/docs/guide/factory-modes#self-improving-factory',
    },
  },
  release: {
    gate: {
      label: 'release/<key>',
      title: 'Release staging branch',
      body: 'Assembles multiple missions onto release/<key>, verifies them together with one batch receipt and waits for one approval.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
    ship: {
      label: 'promote main',
      title: 'Promoted release',
      body: 'One human approval promotes the entire verified release batch onto the default branch.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
    meta: {
      label: 'telemetry',
      title: 'Release & stage telemetry',
      body: 'Records batch assembly metrics and feeds stage bottlenecks to the Self-Improving meta-agent.',
      href: '/docs/guide/factory-modes#self-improving-factory',
    },
  },
  fleet: {
    gate: {
      label: 'FleetPolicy',
      title: 'Fleet blast-radius policy',
      body: 'Auto-merges only when labels, allowed/denied paths, file/line limits and max_tier all pass; otherwise defers to human review.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
    ship: {
      label: 'auto-merged',
      title: 'Zero-human Fleet merge',
      body: 'Ships bounded upgrades, migrations and refactors directly to main on a passing signed receipt.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
    meta: {
      label: 'telemetry',
      title: 'Fleet telemetry & tuning',
      body: 'Monitors fleet merge rate and proposes tighter guardrails or harness tuning with rollback snapshots.',
      href: '/docs/guide/factory-modes#self-improving-factory',
    },
  },
  dark: {
    gate: {
      label: 'dark policy',
      title: 'Dark Factory gate',
      body: 'Requires explicit acknowledge_risk; ships passing receipts straight to main unless Comprehension Debt hits the pause threshold.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
    ship: {
      label: 'main · live',
      title: 'Autonomous Dark merge',
      body: 'Zero-human spec-to-main shipping backed by deterministic checks and an Ed25519 receipt.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
    meta: {
      label: 'debt ledger',
      title: 'Comprehension Debt + Meta',
      body: 'Counts unreviewed merges/lines/files and emits dark.comprehension_debt_warning until a human audits and resets.',
      href: '/docs/guide/factory-modes#delivery-modes-in-detail',
    },
  },
};

export function getFactoryNodes(exec: FactoryExecId, delivery: FactoryDeliveryId): NodeInfo[] {
  const e = FACTORY_NODE_CONFIGS[exec];
  const d = FACTORY_DELIVERY_NODES[delivery];
  return [
    { id: 'intake', ...e.intake },
    { id: 'lead', ...e.lead },
    { id: 'workerA', ...e.workerA },
    { id: 'workerB', ...e.workerB },
    { id: 'workerC', ...e.workerC },
    {
      id: 'qa',
      label: 'QA · Ed25519',
      title: 'QA gate & signed receipt',
      body: 'Runs deterministic project checks on a clean worktree at the exact head_sha and signs an Ed25519 receipt.',
      href: '/docs/guide/factory#receipts-and-verification',
    },
    { id: 'gate', ...d.gate },
    { id: 'ship', ...d.ship },
    { id: 'meta', ...d.meta },
  ];
}

export function getFactoryBlurb(exec: FactoryExecId, delivery: FactoryDeliveryId): string {
  const e = FACTORY_EXECS.find((x) => x.id === exec)!;
  const d = FACTORY_DELIVERIES.find((x) => x.id === delivery)!;
  return `${e.blurb} ${d.blurb}`;
}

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
  {
    id: 'factory',
    tab: 'Factory',
    title: 'Software factory: 10 execution & delivery modes',
    blurb:
      'Pick any execution model (Pipeline, Agentic Loop, Swarm, Foreman DAG or Self-Healing CI) and delivery policy (Tiered, PR, Release, Fleet or Dark), then run a mission to watch signed QA receipts and merge decisions in action.',
    href: '/docs/guide/factory-modes',
    hrefLabel: 'Factory modes & playbook',
    actions: [
      { id: 'run', label: 'Run mission', fallback: ['mission started in isolated worktree', 'agents converged and ran QA checks', 'Ed25519 receipt signed at head_sha', 'delivery policy evaluated'] },
      { id: 'qa_fail', label: 'Simulate QA fail', fallback: ['attempt 1: QA check failed', 'Fixer / harness retried with failure output', 'attempt 2: all checks passed, signed receipt issued'] },
      { id: 'approve', label: 'Approve', fallback: ['human approved exact receipt head_sha', 'merged to default branch'] },
      { id: 'reject', label: 'Reject', fallback: ['changes requested by human reviewer', 'mission returned to Fixer with review notes'] },
      { id: 'improve', label: 'Self-improve', fallback: ['telemetry analyzed across completed missions', 'meta-agent proposed harness/prompt tuning with rollback snapshot'] },
    ],
    nodes: getFactoryNodes('pipeline', 'tiered'),
    columns: [['intake'], ['lead'], ['workerA', 'workerB', 'workerC'], ['qa'], ['gate', 'meta'], ['ship']],
  },
];

export const MODE_BY_ID = Object.fromEntries(MODES.map((m) => [m.id, m])) as Record<ModeId, ModeInfo>;

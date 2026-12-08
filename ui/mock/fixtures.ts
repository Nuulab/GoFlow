// Typed fixtures for tests and the dev mock server (`npm run dev:mock`).
// Never imported by the app: production code reads the real API only.
import type {
  AgentInfo,
  Approval,
  Connector,
  CustomTool,
  DLQEntry,
  EventRecord,
  GatewayProviderSummary,
  Job,
  McpServer,
  Mission,
  Project,
  QueueStats,
  Receipt,
  ServerSettings,
  Stage,
  SpanData,
  ToolSummary,
  TraceSummary,
  Trigger,
  Workflow,
  WorkOrder,
} from '../src/types/api';

const iso = (ms: number) => new Date(ms).toISOString();

let seq = 0;
const hex = (n: number) => {
  seq++;
  let s = '';
  let x = (seq * 2654435761) >>> 0;
  while (s.length < n) {
    x = (x * 1103515245 + 12345) >>> 0;
    s += (x >>> 8).toString(16).padStart(6, '0');
  }
  return s.slice(0, n);
};

export interface SpanSpec {
  name: string;
  kind: SpanData['kind'];
  at: number; // ms after the trace start
  dur: number | null; // null: still running
  status?: SpanData['status'];
  attrs?: Record<string, unknown>;
  error?: string;
  input?: string;
  output?: string;
  events?: { at: number; name: string; attrs?: Record<string, unknown> }[];
  children?: SpanSpec[];
}

/** Builds a trace from a nested spec, anchored at `start`. */
export function buildTrace(spec: SpanSpec, start: number, traceId = hex(32)): SpanData[] {
  const out: SpanData[] = [];
  const walk = (s: SpanSpec, parent?: string) => {
    const id = hex(16);
    const begin = start + s.at;
    const running = s.dur === null;
    out.push({
      trace_id: traceId,
      span_id: id,
      ...(parent ? { parent_id: parent } : {}),
      name: s.name,
      kind: s.kind,
      status: s.status ?? (running ? 'running' : 'ok'),
      start: iso(begin),
      ...(running ? {} : { end: iso(begin + (s.dur ?? 0)), duration_ms: s.dur ?? 0 }),
      ...(s.attrs ? { attrs: s.attrs } : {}),
      ...(s.events ? { events: s.events.map((e) => ({ time: iso(begin + e.at), name: e.name, ...(e.attrs ? { attrs: e.attrs } : {}) })) } : {}),
      ...(s.error ? { error: s.error } : {}),
      ...(s.input ? { input: s.input } : {}),
      ...(s.output ? { output: s.output } : {}),
    });
    for (const c of s.children ?? []) walk(c, id);
  };
  walk(spec);
  return out;
}

export function summarize(spans: SpanData[], now = Date.now()): TraceSummary {
  const ids = new Set(spans.map((s) => s.span_id));
  const root = spans.find((s) => !s.parent_id || !ids.has(s.parent_id)) ?? spans[0]!;
  const start = Math.min(...spans.map((s) => Date.parse(s.start)));
  const end = Math.max(...spans.map((s) => (s.end ? Date.parse(s.end) : now)));
  return {
    trace_id: root.trace_id,
    root,
    spans: spans.length,
    errors: spans.filter((s) => s.status === 'error').length,
    running: spans.filter((s) => s.status === 'running').length,
    duration_ms: end - start,
    kinds: [...new Set(spans.map((s) => s.kind))],
  };
}

/**
 * A job → workflow → steps → agent → iterations → llm/tool trace, with the
 * span names and attribute keys GoFlow's instrumentation records
 * (pkg/queue, pkg/workflow, pkg/agent, pkg/gateway; keys in pkg/trace/attrs.go).
 * The first model call fails over from openai to anthropic; the approve step
 * waits for an approval; a failing run retries the reserve tool.
 */
export function orderTrace(start: number, opts: { jobId: string; runId: string; failTool?: boolean; running?: boolean }): SpanData[] {
  const run = (d: number) => (opts.running ? null : d);
  const st = (ok: boolean) => (opts.running ? 'running' : ok ? 'ok' : 'error') as SpanData['status'];
  const llm = (at: number, dur: number, provider: string, model: string, extra: Partial<SpanSpec> & { attempt?: number; cost?: number; tin?: number; tout?: number } = {}): SpanSpec => {
    const { attempt = 1, cost = 0.0046, tin = 812, tout = 96, ...rest } = extra;
    const failed = rest.status === 'error';
    return {
      name: `${provider}/${model}`,
      kind: 'llm',
      at,
      dur,
      attrs: {
        provider,
        model,
        attempt,
        byok: false,
        operation: 'chat',
        model_spec: 'openai/gpt-4o-mini,anthropic/claude-sonnet',
        latency_ms: dur,
        ...(failed
          ? { error: '429 Too Many Requests: rate limit exceeded', cooldown_until: iso(start + at + dur + 60_000) }
          : { tokens_in: tin, tokens_out: tout, tokens_total: tin + tout, cost_usd: cost, finish_reason: 'tool_calls', tool_calls: ['inventory.reserve'], response_model: `${model}-2026-10-01` }),
      },
      input: JSON.stringify([
        { Role: 'system', Content: 'You manage inventory. Use tools to check and reserve stock.' },
        { Role: 'user', Content: 'Reserve 2 units of SKU-118 for order 42.' },
      ]),
      output: failed ? undefined : 'I will reserve the stock now.',
      events: failed ? [{ at: dur - 1, name: 'failover', attrs: { from: `${provider}/${model}`, to: 'anthropic/claude-sonnet', reason: '429 Too Many Requests' } }] : undefined,
      ...rest,
    };
  };
  return buildTrace(
    {
      name: 'order.process',
      kind: 'job',
      at: 0,
      dur: run(4120),
      status: st(!opts.failTool),
      attrs: { job_id: opts.jobId, job_type: 'order.process', attempt: opts.failTool ? 3 : 1, max_retries: 3, worker_id: 'worker-2', queue_wait_ms: 38.4 },
      input: JSON.stringify({ orderId: 42, sku: 'SKU-118', qty: 2 }),
      error: opts.failTool ? 'workflow order-process failed: step reserve: tool inventory.reserve: 503 Service Unavailable' : undefined,
      children: [
        {
          name: 'order-process',
          kind: 'workflow',
          at: 12,
          dur: run(4080),
          status: st(!opts.failTool),
          attrs: { run_id: opts.runId, workflow: 'order-process', job_id: opts.jobId },
          input: JSON.stringify({ orderId: 42, sku: 'SKU-118', qty: 2 }),
          error: opts.failTool ? 'step reserve: tool inventory.reserve: 503 Service Unavailable' : undefined,
          children: [
            { name: 'validate', kind: 'step', at: 20, dur: 140, attrs: { run_id: opts.runId, step: 'validate', step_type: 'action', step_index: 0 }, input: '{"orderId":42}', output: '{"valid":true}' },
            {
              name: 'approve',
              kind: 'step',
              at: 165,
              dur: 260,
              attrs: { run_id: opts.runId, step: 'approve', step_type: 'await', step_index: 1 },
              events: [
                { at: 2, name: 'await.approval', attrs: { approvers: ['ops@example.com'], timeout: '1h0m0s' } },
                { at: 250, name: 'approval.granted' },
              ],
            },
            {
              name: 'reserve',
              kind: 'step',
              at: 430,
              dur: run(2340),
              status: st(!opts.failTool),
              attrs: { run_id: opts.runId, step: 'reserve', step_type: 'action', step_index: 2 },
              error: opts.failTool ? 'tool inventory.reserve: 503 Service Unavailable' : undefined,
              events: opts.failTool ? [{ at: 1200, name: 'retry', attrs: { attempt: 2, delay: '200ms', error: '503 Service Unavailable' } }] : undefined,
              children: [
                {
                  name: 'inventory-agent',
                  kind: 'agent',
                  at: 440,
                  dur: run(2310),
                  status: st(!opts.failTool),
                  attrs: { agent_id: 'inventory-agent', max_iterations: 10, tools: 3, ...(opts.running ? {} : { iterations: 2, tool_calls: 1 }) },
                  input: 'Reserve 2 units of SKU-118 for order 42.',
                  output: opts.failTool || opts.running ? undefined : 'Reserved 2 units of SKU-118 (reservation r-5521).',
                  error: opts.failTool ? 'tool inventory.reserve: 503 Service Unavailable' : undefined,
                  children: [
                    {
                      name: 'iteration 1',
                      kind: 'internal',
                      at: 445,
                      dur: run(1480),
                      status: st(!opts.failTool),
                      attrs: { agent_id: 'inventory-agent', iteration: 1 },
                      children: [
                        llm(450, 180, 'openai', 'gpt-4o-mini', { status: 'error', error: '429 Too Many Requests: rate limit exceeded', attempt: 1 }),
                        llm(632, 640, 'anthropic', 'claude-sonnet', { attempt: 2, cost: 0.0073 }),
                        {
                          name: 'inventory.reserve',
                          kind: 'tool',
                          at: 1280,
                          dur: run(620),
                          status: st(!opts.failTool),
                          attrs: { tool: 'inventory.reserve', agent_id: 'inventory-agent', 'tool.source': 'mcp:inventory', 'http.status': opts.failTool ? 503 : 200, api_key: '[redacted]' },
                          input: '{"sku":"SKU-118","qty":2}',
                          output: opts.failTool ? undefined : '{"reservation":"r-5521","remaining":40}',
                          error: opts.failTool ? '503 Service Unavailable: upstream inventory is overloaded' : undefined,
                          events: opts.failTool ? [{ at: 200, name: 'retry', attrs: { attempt: 2, backoff_ms: 200 } }, { at: 450, name: 'retry', attrs: { attempt: 3, backoff_ms: 400 } }] : undefined,
                        },
                      ],
                    },
                    ...(opts.running || opts.failTool
                      ? []
                      : [
                          {
                            name: 'iteration 2',
                            kind: 'internal' as const,
                            at: 1930,
                            dur: 810,
                            attrs: { agent_id: 'inventory-agent', iteration: 2 },
                            events: [{ at: 800, name: 'final_answer' }],
                            children: [
                              {
                                name: 'anthropic/claude-sonnet',
                                kind: 'llm' as const,
                                at: 1935,
                                dur: 790,
                                attrs: { provider: 'anthropic', model: 'claude-sonnet', attempt: 1, byok: false, operation: 'chat', model_spec: 'openai/gpt-4o-mini,anthropic/claude-sonnet', latency_ms: 790, tokens_in: 1204, tokens_out: 41, tokens_total: 1245, cost_usd: 0.0099, finish_reason: 'stop' },
                                input: JSON.stringify([{ Role: 'user', Content: 'Reserve 2 units of SKU-118 for order 42.' }, { Role: 'assistant', Content: 'Calling inventory.reserve.' }, { Role: 'tool', Content: '{"reservation":"r-5521","remaining":40}' }]),
                                output: 'Reserved 2 units of SKU-118 (reservation r-5521).',
                              },
                            ],
                          },
                        ]),
                  ],
                },
              ],
            },
            ...(opts.running || opts.failTool
              ? []
              : [
                  {
                    name: 'charge',
                    kind: 'step' as const,
                    at: 2790,
                    dur: 820,
                    attrs: { run_id: opts.runId, step: 'charge', step_type: 'action', step_index: 3 },
                    children: [{ name: 'POST /v1/charges', kind: 'http' as const, at: 2800, dur: 790, attrs: { 'http.method': 'POST', 'http.status': 200, 'http.route': '/v1/charges' } }],
                  },
                  { name: 'ship', kind: 'step' as const, at: 3620, dur: 460, attrs: { run_id: opts.runId, step: 'ship', step_type: 'action', step_index: 4 }, output: '{"tracking":"1Z999"}' },
                ]),
          ],
        },
      ],
    },
    start,
  );
}

export function missionTrace(start: number, missionId: string, running: boolean): SpanData[] {
  const stage = (name: string, at: number, dur: number | null, status?: SpanData['status']): SpanSpec => ({
    name,
    kind: 'stage',
    at,
    dur,
    status,
    attrs: { stage: name, 'mission.id': missionId, 'mission.key': 'GF-M012', role: name === 'plan' ? 'planner' : 'developer' },
    children:
      dur === null
        ? []
        : [
            {
              name: 'agenthost.session',
              kind: 'agent',
              at: at + 50,
              dur: dur - 100,
              attrs: { agent_id: `${name}-agent` },
              children: [{ name: 'openai/gpt-4o', kind: 'llm', at: at + 80, dur: Math.max(200, dur / 3), attrs: { provider: 'openai', model: 'gpt-4o', attempt: 1, tokens_in: 5400, tokens_out: 820, cost_usd: 0.031 } }],
            },
          ],
  });
  return buildTrace(
    {
      name: 'mission GF-M012',
      kind: 'mission',
      at: 0,
      dur: running ? null : 31 * 60_000,
      attrs: { 'mission.id': missionId, 'mission.key': 'GF-M012', 'project.id': 'p-gf', 'work_order.id': 'wo-4', workflow: 'factory.mission' },
      children: [stage('plan', 1000, 4 * 60_000), stage('implement', 5 * 60_000, running ? null : 14 * 60_000), ...(running ? [] : [stage('validate', 20 * 60_000, 6 * 60_000), stage('critic', 26 * 60_000, 3 * 60_000), stage('qa', 29 * 60_000, 2 * 60_000)])],
    },
    start,
  );
}

export interface World {
  traces: Map<string, SpanData[]>;
  liveTraceId: string;
  jobs: Job[];
  dlq: DLQEntry[];
  events: EventRecord[];
  workflows: Workflow[];
  agents: AgentInfo[];
  providers: GatewayProviderSummary[];
  connectors: Connector[];
  triggers: Trigger[];
  tools: ToolSummary[];
  customTools: CustomTool[];
  mcpServers: McpServer[];
  settings: ServerSettings;
  projects: Project[];
  workOrders: WorkOrder[];
  missions: Mission[];
  receipts: Receipt[];
  approvals: Approval[];
}

export function queueStats(w: World): QueueStats {
  const by = (s: string) => w.jobs.filter((j) => j.status === s).length;
  return { pending: by('pending'), running: by('running'), processing: by('running'), completed: by('completed'), completed_24h: by('completed'), failed: by('failed'), failed_24h: by('failed'), dlq_size: w.dlq.length, workers_active: 4, throughput: 3.2 };
}

export function createWorld(now = Date.now()): World {
  const min = 60_000;
  const traces = new Map<string, SpanData[]>();
  const jobs: Job[] = [];
  const workflows: Workflow[] = [];
  const events: EventRecord[] = [];
  const add = (spans: SpanData[]) => traces.set(spans[0]!.trace_id, spans);

  const types = ['order.process', 'email.send', 'report.build', 'invoice.sync'];
  for (let i = 0; i < 14; i++) {
    const t = now - (i * 7 + 2) * min;
    const fail = i === 1 || i === 6;
    const jobId = hex(32);
    const runId = `order-process-${1765100000000 + i}`;
    add(orderTrace(t, { jobId, runId, failTool: fail }));
    jobs.push({ id: jobId, type: types[i % types.length], name: types[i % types.length], payload: { orderId: 40 + i }, priority: (i % 3) + 1, status: fail ? 'failed' : 'completed', attempts: fail ? 3 : 1, max_retries: 3, created_at: new Date(t).toISOString(), error: fail ? 'tool inventory.reserve: 503 Service Unavailable' : undefined, result: fail ? undefined : { ok: true } });
    workflows.push({ id: runId, name: 'order-process', status: fail ? 'failed' : 'completed', current_state: fail ? 'reserve' : 'ship', states: ['validate', 'reserve', 'charge', 'ship'], started_at: new Date(t).toISOString(), created_at: new Date(t).toISOString(), completed_at: new Date(t + 4120).toISOString(), input: { orderId: 40 + i }, error: fail ? 'step reserve: tool inventory.reserve: 503 Service Unavailable' : undefined });
    events.push(
      { id: `evt-${i}-q`, type: 'job.queued', job_id: jobId, job_type: types[i % types.length]!, timestamp: new Date(t - 400).toISOString(), data: { priority: (i % 3) + 1 } },
      { id: `evt-${i}-s`, type: 'job.started', job_id: jobId, job_type: types[i % types.length]!, timestamp: new Date(t).toISOString(), worker_id: `worker-${(i % 4) + 1}` },
      fail
        ? { id: `evt-${i}-f`, type: 'job.failed', job_id: jobId, job_type: types[i % types.length]!, timestamp: new Date(t + 4120).toISOString(), error: '503 Service Unavailable', worker_id: `worker-${(i % 4) + 1}` }
        : { id: `evt-${i}-c`, type: 'job.completed', job_id: jobId, job_type: types[i % types.length]!, timestamp: new Date(t + 4120).toISOString(), worker_id: `worker-${(i % 4) + 1}` },
    );
  }
  // One live trace, still running.
  const liveJob = hex(32);
  const liveRun = 'order-process-live';
  const live = orderTrace(now - 1500, { jobId: liveJob, runId: liveRun, running: true });
  add(live);
  jobs.unshift({ id: liveJob, type: 'order.process', name: 'order.process', payload: { orderId: 99 }, priority: 1, status: 'running', attempts: 1, max_retries: 3, created_at: new Date(now - 1500).toISOString() });
  jobs.unshift({ id: hex(32), type: 'email.send', name: 'email.send', payload: { to: 'ada@example.com' }, priority: 5, status: 'pending', attempts: 0, max_retries: 3, created_at: new Date(now - 300).toISOString() });
  workflows.unshift({ id: liveRun, name: 'order-process', status: 'running', current_state: 'reserve', states: ['validate', 'reserve', 'charge', 'ship'], started_at: new Date(now - 1500).toISOString(), created_at: new Date(now - 1500).toISOString(), input: { orderId: 99 } });
  workflows.push({ id: 'nightly-report-1', name: 'nightly-report', status: 'paused', current_state: 'collect', states: ['collect', 'render', 'send'], started_at: new Date(now - 90 * min).toISOString(), created_at: new Date(now - 90 * min).toISOString(), input: { day: '2026-12-06' } });

  // Mission traces.
  const m1Trace = missionTrace(now - 40 * min, 'm-012', false);
  const m2Trace = missionTrace(now - 9 * min, 'm-014', true);
  add(m1Trace);
  add(m2Trace);

  const failedJob = jobs.find((j) => j.status === 'failed')!;
  const dlq: DLQEntry[] = [{ id: failedJob.id, name: failedJob.type ?? 'order.process', job: failedJob, error: 'tool inventory.reserve: 503 Service Unavailable', failed_at: new Date(now - 9 * min).toISOString(), attempts: 3, worker_id: 'worker-2' }];

  const stats = (req: number, ok: number, lat: number, tok: number, cost: number, err?: string) => ({ requests: req, successes: ok, failures: req - ok, avg_latency_ms: lat, total_tokens: tok, estimated_cost_usd: cost, cooldown_until: '0001-01-01T00:00:00Z', last_updated: new Date(now - 30_000).toISOString(), ...(err ? { last_error: err } : {}) });
  const providers: GatewayProviderSummary[] = [
    { name: 'anthropic', cost_per_1k: 0.008, priority: 0, has_byok: false, stats: stats(212, 211, 1210, 381_200, 3.05) },
    { name: 'google', cost_per_1k: 0.0035, priority: 2, has_byok: true, stats: stats(0, 0, 0, 0, 0) },
    { name: 'openai', cost_per_1k: 0.005, priority: 1, has_byok: false, stats: { ...stats(388, 352, 842, 612_904, 3.06, 'openai: 429 Too Many Requests'), cooldown_until: new Date(now + 45_000).toISOString() } },
  ];

  const projects: Project[] = [
    { id: 'p-gf', key: 'GF', name: 'Factory core', description: 'The factory control plane and its API.', repo: { provider: 'github', owner: 'nuulab', name: 'factory', default_branch: 'main' }, settings: { checks: [{ name: 'unit', command: 'go test ./...', timeout_seconds: 600 }, { name: 'lint', command: 'golangci-lint run' }], model: 'anthropic/claude-sonnet', simulated: false }, created_at: new Date(now - 20 * 86_400_000).toISOString(), updated_at: new Date(now - 3 * min).toISOString() },
    { id: 'p-web', key: 'WEB', name: 'Customer portal', repo: { provider: 'github', owner: 'nuulab', name: 'portal', default_branch: 'main' }, settings: { checks: [{ name: 'e2e', command: 'npm run test:e2e' }], simulated: true }, created_at: new Date(now - 8 * 86_400_000).toISOString(), updated_at: new Date(now - 50 * min).toISOString() },
  ];
  const wo = (i: number, project: string, key: string, title: string, status: string, risk: string, labels: string[] = [], criteria = 2): WorkOrder => ({
    id: `wo-${i}`,
    key,
    project_id: project,
    title,
    description: `${title}. Keep the change small and covered by tests.`,
    acceptance_criteria: Array.from({ length: criteria }, (_, k) => [`The endpoint returns 200 with the new field`, `Existing tests still pass`, `The docs mention the change`][k]!),
    risk_tier: risk,
    priority: (i % 4) + 1,
    labels,
    status,
    mission_ids: [],
    created_by: 'Ada Lovelace',
    created_at: new Date(now - (i + 2) * 3_600_000).toISOString(),
    updated_at: new Date(now - i * 600_000).toISOString(),
  });
  const workOrders: WorkOrder[] = [
    wo(1, 'p-gf', 'GF-W0118', 'Usage endpoint returns cached tokens', 'in_mission', 't2', ['api']),
    wo(2, 'p-gf', 'GF-W0121', 'Budget gauge per team', 'ready', 't1', ['ui']),
    wo(3, 'p-gf', 'GF-W0131', 'Gateway meter rolls up cache tokens', 'new', 't3', ['billing'], 0),
    wo(4, 'p-gf', 'GF-W0102', 'Retry jitter for the queue runner', 'done', 't2', ['queue']),
    wo(5, 'p-gf', 'GF-W0140', 'Docs for the trace API', 'in_review', 't0', ['docs']),
    wo(6, 'p-web', 'WEB-W0007', 'Order history pagination', 'in_mission', 't1', ['ui']),
    wo(7, 'p-web', 'WEB-W0009', 'Fix the checkout total rounding', 'blocked', 't3', ['payments']),
    wo(8, 'p-gf', 'GF-W0144', 'Signed receipts verify offline', 'approved', 't2'),
  ];
  const stage = (name: string, status: string, startMin: number | null, durMin: number | null, extra: Partial<Stage> = {}): Stage => ({
    name,
    status,
    attempts: 1,
    role: ({ plan: 'planner', implement: 'developer', validate: 'checks', critic: 'critic', qa: 'qa', merge: 'merger' } as Record<string, string>)[name],
    ...(startMin !== null ? { started_at: new Date(now - startMin * min).toISOString() } : {}),
    ...(startMin !== null && durMin !== null ? { finished_at: new Date(now - (startMin - durMin) * min).toISOString() } : {}),
    ...extra,
  });
  const missions: Mission[] = [
    {
      id: 'm-012',
      key: 'GF-M012',
      project_id: 'p-gf',
      work_order_id: 'wo-4',
      status: 'merged',
      attempt: 1,
      branch: 'm/GF-M012',
      head_sha: '3f2a91c7d0e4b5a6c7d8e9f0a1b2c3d4e5f6a7b8',
      pr: { number: 57, url: 'https://github.com/nuulab/factory/pull/57' },
      stages: [
        stage('plan', 'passed', 40, 4, { summary: 'Plan: 3 files, add jitter to backoff, 2 tests.', trace_id: m1Trace[0]!.trace_id, span_id: m1Trace[1]!.span_id }),
        stage('implement', 'passed', 35, 14, { summary: 'Changed runner.go and added runner_jitter_test.go.', trace_id: m1Trace[0]!.trace_id, span_id: m1Trace[3]!.span_id }),
        stage('validate', 'passed', 20, 6, { summary: '2 checks passed.' }),
        stage('critic', 'passed', 14, 3, { summary: 'No blocking findings.' }),
        stage('qa', 'passed', 11, 2, { summary: 'Both acceptance criteria delivered.' }),
        stage('merge', 'passed', 9, 1, { summary: 'Merged automatically (tier t2).' }),
      ],
      receipt_id: 'r-012',
      merge_decision: { tier: 't2', decision: 'auto_merge', reason: 'Receipt passed and the tier is within the auto-merge tiers.', decided_at: new Date(now - 9 * min).toISOString() },
      trace_id: m1Trace[0]!.trace_id,
      usage: { tokens_in: 412_318, tokens_out: 38_220 },
      created_at: new Date(now - 41 * min).toISOString(),
      updated_at: new Date(now - 8 * min).toISOString(),
    },
    {
      id: 'm-014',
      key: 'GF-M014',
      project_id: 'p-gf',
      work_order_id: 'wo-1',
      status: 'running',
      attempt: 1,
      branch: 'm/GF-M014',
      stages: [stage('plan', 'passed', 9, 3, { summary: 'Plan approved: add cache_tokens to the usage response.', trace_id: m2Trace[0]!.trace_id, span_id: m2Trace[1]!.span_id }), stage('implement', 'running', 5, null, { trace_id: m2Trace[0]!.trace_id, span_id: m2Trace[3]!.span_id }), stage('validate', 'pending', null, null), stage('critic', 'pending', null, null), stage('qa', 'pending', null, null), stage('merge', 'pending', null, null)],
      trace_id: m2Trace[0]!.trace_id,
      usage: { tokens_in: 96_000, tokens_out: 8_400 },
      created_at: new Date(now - 10 * min).toISOString(),
      updated_at: new Date(now - 20_000).toISOString(),
    },
    {
      id: 'm-015',
      key: 'GF-M015',
      project_id: 'p-gf',
      work_order_id: 'wo-5',
      status: 'awaiting_approval',
      attempt: 1,
      branch: 'm/GF-M015',
      head_sha: '9b0c1d2e3f405162738495a6b7c8d9e0f1a2b3c4',
      pr: { number: 61, url: 'https://github.com/nuulab/factory/pull/61' },
      stages: [stage('plan', 'passed', 80, 3), stage('implement', 'passed', 76, 20), stage('validate', 'passed', 55, 5), stage('critic', 'passed', 49, 4), stage('qa', 'passed', 44, 3), stage('merge', 'waiting', 40, null, { summary: 'Waiting on a person: tier t3 paths touched.' })],
      receipt_id: 'r-015',
      merge_decision: { tier: 't3', decision: 'needs_approval', reason: 'The change touches billing paths (tier t3).', decided_at: new Date(now - 40 * min).toISOString() },
      usage: { tokens_in: 233_000, tokens_out: 21_000 },
      created_at: new Date(now - 82 * min).toISOString(),
      updated_at: new Date(now - 40 * min).toISOString(),
    },
    {
      id: 'm-007',
      key: 'WEB-M007',
      project_id: 'p-web',
      work_order_id: 'wo-7',
      status: 'failed',
      attempt: 3,
      branch: 'm/WEB-M007',
      head_sha: 'c4d5e6f708192a3b4c5d6e7f8091a2b3c4d5e6f7',
      stages: [stage('plan', 'passed', 300, 5), stage('implement', 'passed', 294, 30), stage('validate', 'failed', 262, 8, { attempts: 3, error: 'e2e: checkout.spec.ts › total rounds to 2 decimals: expected 19.99, got 19.989999' }), stage('critic', 'skipped', null, null), stage('qa', 'pending', null, null), stage('merge', 'pending', null, null)],
      receipt_id: 'r-007',
      merge_decision: { tier: 't3', decision: 'blocked', reason: 'The receipt failed: e2e.' },
      usage: { tokens_in: 540_000, tokens_out: 61_000 },
      created_at: new Date(now - 305 * min).toISOString(),
      updated_at: new Date(now - 250 * min).toISOString(),
    },
    {
      id: 'm-006',
      key: 'WEB-M006',
      project_id: 'p-web',
      work_order_id: 'wo-6',
      status: 'running',
      attempt: 1,
      stages: [stage('plan', 'running', 2, null)],
      created_at: new Date(now - 2 * min).toISOString(),
      updated_at: new Date(now - 30_000).toISOString(),
    },
  ];
  workOrders.find((w) => w.id === 'wo-4')!.mission_ids = ['m-012'];
  workOrders.find((w) => w.id === 'wo-1')!.mission_ids = ['m-014'];
  const receipts: Receipt[] = [
    { id: 'r-012', mission_id: 'm-012', repo: 'nuulab/factory', branch: 'm/GF-M012', head_sha: missions[0]!.head_sha, checks: [{ name: 'unit', status: 'pass', duration_ms: 48_200 }, { name: 'lint', status: 'pass', duration_ms: 9_800 }], verdict: 'pass', created_at: new Date(now - 11 * min).toISOString(), key_id: 'factory-receipt-2026', signature: 'MEUCIQDx…' },
    { id: 'r-015', mission_id: 'm-015', repo: 'nuulab/factory', branch: 'm/GF-M015', head_sha: missions[2]!.head_sha, checks: [{ name: 'unit', status: 'pass', duration_ms: 51_000 }, { name: 'lint', status: 'pass', duration_ms: 10_100 }], verdict: 'pass', created_at: new Date(now - 44 * min).toISOString(), key_id: 'factory-receipt-2026', signature: 'MEQCIF…' },
    { id: 'r-007', mission_id: 'm-007', repo: 'nuulab/portal', branch: 'm/WEB-M007', head_sha: missions[3]!.head_sha, checks: [{ name: 'e2e', status: 'fail', duration_ms: 182_000, output_tail: '  ✘ checkout.spec.ts › total rounds to 2 decimals\n    Expected: 19.99\n    Received: 19.989999\n\n  1 failed, 41 passed (3.0m)' }, { name: 'lint', status: 'skipped' }], verdict: 'fail', created_at: new Date(now - 254 * min).toISOString(), key_id: 'factory-receipt-2026', signature: 'MEYCIQ…' },
  ];
  const approvals: Approval[] = [
    { id: 'a-1', mission_id: 'm-015', kind: 'merge', status: 'pending', requested_at: new Date(now - 40 * min).toISOString(), receipt_id: 'r-015' },
    { id: 'a-0', mission_id: 'm-012', kind: 'plan', status: 'approved', requested_at: new Date(now - 39 * min).toISOString(), decided_by: 'Ada Lovelace', decided_at: new Date(now - 37 * min).toISOString(), comment: 'Plan is small and covered.' },
  ];

  return {
    traces,
    liveTraceId: live[0]!.trace_id,
    jobs,
    dlq,
    events: events.sort((a, b) => Date.parse(b.timestamp) - Date.parse(a.timestamp)),
    workflows,
    agents: [
      { id: 'inventory-agent', status: 'running', created_at: new Date(now - 3 * 86_400_000).toISOString(), last_run_at: new Date(now - 1500).toISOString() },
      { id: 'support-triage', status: 'idle', created_at: new Date(now - 86_400_000).toISOString(), last_run_at: new Date(now - 3 * 3_600_000).toISOString() },
    ],
    providers,
    connectors: [{ id: 'conn_1', ref: 'github/gh-app', name: 'gh-app', provider: 'github', auth_type: 'oauth2', default_scopes: ['repo'], created_at: new Date(now - 5 * 86_400_000).toISOString() }],
    triggers: [{ id: 'trig_1', connector_ref: 'github/gh-app', event: 'push', environment: 'production', path: '/hooks/gh' }],
    tools: [
      { name: 'goflow.health', description: 'Check the GoFlow server health.', args: [], read_only: true },
      { name: 'goflow.queue_stats', description: 'Read queue statistics.', args: [], read_only: true },
      { name: 'goflow.enqueue', description: 'Enqueue a job.', args: ['name*', 'data', 'priority'] },
      { name: 'inventory.reserve', description: 'Reserve stock for an order.', args: ['sku*', 'qty*'] },
      { name: 'custom.weather', description: 'Current weather for a city.', args: ['city*'], read_only: true },
    ],
    customTools: [{ name: 'weather', description: 'Current weather for a city.', kind: 'http', http: { method: 'GET', url: 'https://api.example.com/weather?city={{city}}' }, read_only: true, created_at: new Date(now - 86_400_000).toISOString(), updated_at: new Date(now - 3_600_000).toISOString() }],
    mcpServers: [
      { config: { name: 'inventory', url: 'https://inventory.internal/mcp' }, connected: true, server: 'inventory-mcp 1.2.0', tools: 6 },
      { config: { name: 'filesystem', command: 'npx', args: ['-y', '@modelcontextprotocol/server-filesystem', '/data'] }, connected: false, tools: 0, error: 'exec: "npx": executable file not found in $PATH' },
    ],
    settings: { max_iterations: 10, default_timeout: 300, verbose_logging: false, allowed_origins: ['*'] },
    projects,
    workOrders,
    missions,
    receipts,
    approvals,
  };
}

// Dev-only mock of the GoFlow API for `npm run dev:mock` (VITE_CONSOLE_MOCKS=1).
// It serves the typed fixtures so the console can be developed and checked
// without a server. It is never part of a production build.
//
// VITE_MOCK_AUTH=password (default, password "goflow") | off | locked
// VITE_MOCK_FACTORY=off makes the factory API answer 404, to see that state.
import type { IncomingMessage, ServerResponse } from 'node:http';
import type { Plugin } from 'vite';
import type { SpanData } from '../src/types/api';
import { listTraces, searchSpans, toOtlp } from './traces';
import { createWorld, queueStats, type World } from './fixtures';

type Handler = (req: IncomingMessage, res: ServerResponse, params: Record<string, string>, url: URL, body: unknown) => void | Promise<void>;

function json(res: ServerResponse, status: number, body: unknown) {
  res.statusCode = status;
  res.setHeader('Content-Type', 'application/json');
  res.end(JSON.stringify(body));
}

function notMounted(res: ServerResponse) {
  res.statusCode = 404;
  res.setHeader('Content-Type', 'text/plain; charset=utf-8');
  res.end('404 page not found\n');
}

async function readBody(req: IncomingMessage): Promise<unknown> {
  const chunks: Buffer[] = [];
  for await (const c of req) chunks.push(c as Buffer);
  const raw = Buffer.concat(chunks).toString('utf8');
  if (!raw) return undefined;
  try {
    return JSON.parse(raw);
  } catch {
    return raw;
  }
}

function sse(res: ServerResponse) {
  res.writeHead(200, { 'Content-Type': 'text/event-stream', 'Cache-Control': 'no-cache', Connection: 'keep-alive' });
  return (data: unknown) => res.write(`data: ${typeof data === 'string' ? data : JSON.stringify(data)}\n\n`);
}

const enc = (s: string) => decodeURIComponent(s);

export function consoleMockPlugin(): Plugin {
  let world: World = createWorld();
  const authMode = process.env.VITE_MOCK_AUTH ?? 'password';
  const factoryOff = process.env.VITE_MOCK_FACTORY === 'off';
  let signedIn = false;
  const spanListeners = new Set<(s: SpanData) => void>();

  // Advance the live trace: finish running spans one by one, then start a new live trace.
  let tick = 0;
  setInterval(() => {
    tick++;
    const spans = world.traces.get(world.liveTraceId);
    if (!spans) return;
    const running = spans.filter((s) => s.status === 'running').sort((a, b) => Date.parse(b.start) - Date.parse(a.start));
    if (running.length && tick % 2 === 0) {
      const s = running[0]!;
      const now = new Date();
      const done: SpanData = { ...s, status: 'ok', end: now.toISOString(), duration_ms: now.getTime() - Date.parse(s.start), output: s.output ?? '{"ok":true}' };
      Object.assign(s, done);
      spanListeners.forEach((l) => l(done));
      if (s.kind === 'job') {
        const job = world.jobs.find((j) => j.id === s.attrs?.job_id);
        if (job) job.status = 'completed';
        const wf = world.workflows.find((w) => w.id === 'order-process-live');
        if (wf) {
          wf.status = 'completed';
          wf.completed_at = now.toISOString();
          wf.current_state = 'ship';
        }
      }
    } else if (running.length) {
      const parent = running.find((s) => s.kind === 'agent') ?? running[0]!;
      const child: SpanData = {
        trace_id: parent.trace_id,
        span_id: Math.random().toString(16).slice(2, 18).padEnd(16, '0'),
        parent_id: parent.span_id,
        name: tick % 3 === 0 ? 'inventory.lookup' : 'openai/gpt-4o-mini',
        kind: tick % 3 === 0 ? 'tool' : 'llm',
        status: 'ok',
        start: new Date(Date.now() - 600).toISOString(),
        end: new Date().toISOString(),
        duration_ms: 600,
        attrs: tick % 3 === 0 ? { tool: 'inventory.lookup', agent_id: 'inventory-agent' } : { provider: 'openai', model: 'gpt-4o-mini', attempt: 1, tokens_in: 420, tokens_out: 31, tokens_total: 451, cost_usd: 0.0023, latency_ms: 600 },
      };
      spans.push(child);
      spanListeners.forEach((l) => l(child));
    }
  }, 1500);

  const routes: [string, string, Handler][] = [
    ['GET', '/console/api/session', (_q, res) => json(res, 200, { mode: authMode === 'off' ? 'off' : 'password', authenticated: authMode === 'off' || signedIn, password_configured: authMode !== 'locked' })],
    [
      'POST',
      '/console/api/session',
      (_q, res, _p, _u, body) => {
        if (authMode === 'locked') return json(res, 503, { error: 'console locked: set GOFLOW_CONSOLE_PASSWORD to enable the console', code: 'console_locked' });
        if ((body as { password?: string })?.password !== 'goflow') return json(res, 401, { error: 'wrong password', code: 'invalid_password' });
        signedIn = true;
        json(res, 200, { mode: 'password', authenticated: true, password_configured: true });
      },
    ],
    [
      'DELETE',
      '/console/api/session',
      (_q, res) => {
        signedIn = false;
        json(res, 200, { mode: authMode === 'off' ? 'off' : 'password', authenticated: authMode === 'off', password_configured: authMode !== 'locked' });
      },
    ],
    ['GET', '/health', (_q, res) => json(res, 200, { status: 'ok' })],
    ['GET', '/api/queue/stats', (_q, res) => json(res, 200, queueStats(world))],
    ['GET', '/api/jobs', (_q, res, _p, url) => {
      const st = url.searchParams.get('status');
      json(res, 200, world.jobs.filter((j) => !st || j.status === st));
    }],
    ['GET', '/api/jobs/:id', (_q, res, p) => {
      const j = world.jobs.find((x) => x.id === p.id);
      return j ? json(res, 200, j) : json(res, 404, { error: 'job not found' });
    }],
    ['POST', '/api/jobs/:id/retry', (_q, res, p) => {
      const j = world.jobs.find((x) => x.id === p.id);
      if (!j) return json(res, 404, { error: 'job not found' });
      j.status = 'pending';
      j.attempts = 0;
      world.dlq = world.dlq.filter((d) => d.id !== p.id);
      json(res, 200, { status: 'retried', id: p.id });
    }],
    ['GET', '/api/dlq', (_q, res) => json(res, 200, world.dlq)],
    ['POST', '/api/dlq/retry-all', (_q, res) => {
      const n = world.dlq.length;
      world.dlq = [];
      json(res, 200, { status: 'retried', count: n });
    }],
    ['POST', '/api/dlq/purge', (_q, res) => {
      world.dlq = [];
      json(res, 200, { status: 'purged' });
    }],
    ['POST', '/api/dlq/:id/retry', (_q, res, p) => {
      world.dlq = world.dlq.filter((d) => d.id !== p.id);
      json(res, 200, { status: 'retried', id: p.id });
    }],
    ['GET', '/api/events', (_q, res, _p, url) => {
      const job = url.searchParams.get('job_id');
      const limit = Number(url.searchParams.get('limit') ?? 50);
      json(res, 200, world.events.filter((e) => !job || e.job_id === job).slice(0, limit));
    }],
    ['GET', '/api/workflows', (_q, res) => json(res, 200, world.workflows)],
    ['GET', '/api/workflows/:id', (_q, res, p) => {
      const w = world.workflows.find((x) => x.id === p.id);
      return w ? json(res, 200, w) : json(res, 404, { error: 'workflow not found' });
    }],
    ['GET', '/api/workflows/:id/stream', (req, res, p) => {
      const send = sse(res);
      let i = 0;
      const t = setInterval(() => {
        i++;
        send({ run_id: p.id, step_name: ['validate', 'reserve', 'charge', 'ship'][i % 4], data: { progress: Math.min(100, i * 10) }, timestamp: new Date().toISOString() });
        if (i >= 10) {
          send('[DONE]');
          clearInterval(t);
          res.end();
        }
      }, 800);
      req.on('close', () => clearInterval(t));
    }],
    ['POST', '/api/workflows/:id/pause', (_q, res, p) => {
      const w = world.workflows.find((x) => x.id === p.id);
      if (w) w.status = 'paused';
      json(res, 200, { status: 'paused', id: p.id });
    }],
    ['POST', '/api/workflows/:id/resume', (_q, res, p) => {
      const w = world.workflows.find((x) => x.id === p.id);
      if (w) w.status = 'running';
      json(res, 200, { status: 'running', id: p.id });
    }],
    ['POST', '/api/workflows/:id/signal', (_q, res, _p, _u, b) => json(res, 200, { status: 'signaled', signal: (b as { signal?: string })?.signal })],
    ['POST', '/api/workflows/:name/start', (_q, res, p, _u, b) => {
      const id = `${p.name}-${Date.now()}`;
      const wf = { id, name: p.name!, status: 'running' as const, current_state: 'started', states: ['started', 'running', 'completed'], started_at: new Date().toISOString(), created_at: new Date().toISOString(), input: (b as { input?: Record<string, unknown> })?.input };
      world.workflows.unshift(wf);
      json(res, 201, wf);
    }],
    ['GET', '/api/agents', (_q, res) => json(res, 200, { agents: world.agents })],
    ['POST', '/api/agents', (_q, res, _p, _u, b) => {
      const a = { id: (b as { id?: string })?.id || `agent-${Date.now()}`, status: 'idle' as const, created_at: new Date().toISOString() };
      world.agents.push(a);
      json(res, 201, a);
    }],
    ['GET', '/api/agents/:id', (_q, res, p) => {
      const a = world.agents.find((x) => x.id === p.id);
      return a ? json(res, 200, { ...a, max_iterations: 10 }) : json(res, 404, { error: 'agent not found' });
    }],
    ['DELETE', '/api/agents/:id', (_q, res, p) => {
      world.agents = world.agents.filter((x) => x.id !== p.id);
      json(res, 200, { status: 'deleted' });
    }],
    ['POST', '/api/agents/:id/stop', (_q, res) => json(res, 200, { status: 'stopped', was_running: true })],
    ['POST', '/api/agents/:id/reset', (_q, res) => json(res, 200, { status: 'reset' })],
    ['POST', '/api/agents/:id/stream', (req, res) => {
      const send = sse(res);
      const steps: unknown[] = [
        { type: 'start', time: new Date().toISOString() },
        { type: 'thought', iteration: 1, content: 'I should look up the failed jobs first.' },
        { type: 'tool_call', iteration: 1, tool: 'goflow.queue_stats', input: '{}' },
        { type: 'tool_result', iteration: 1, tool: 'goflow.queue_stats', output: '{"failed":2,"dlq_size":1}' },
        ...'Two jobs failed in the last hour, both on inventory.reserve returning 503.'.split(' ').map((w) => ({ type: 'token', content: `${w} ` })),
        { type: 'done', output: 'Two jobs failed in the last hour, both on inventory.reserve returning 503.', iterations: 2 },
      ];
      let i = 0;
      const t = setInterval(() => {
        const ev = steps[i++] as Record<string, unknown>;
        if (!ev) {
          clearInterval(t);
          send('[DONE]');
          res.end();
          return;
        }
        send({ time: new Date().toISOString(), ...ev });
      }, 180);
      req.on('close', () => clearInterval(t));
    }],
    ['GET', '/api/gateway/providers', (_q, res) => json(res, 200, world.providers)],
    ['GET', '/api/gateway/stats', (_q, res) => json(res, 200, Object.fromEntries(world.providers.map((p) => [p.name, p.stats])))],
    ['GET', '/api/connect/connectors', (_q, res) => json(res, 200, world.connectors)],
    ['GET', '/api/connect/triggers', (_q, res, _p, url) => json(res, 200, world.triggers.filter((t) => t.connector_ref === url.searchParams.get('connector')))],
    ['POST', '/api/connect/triggers', (_q, res, _p, _u, b) => {
      const v = b as { connector: string; event: string; path?: string; environment?: string };
      const t = { id: `trig_${Date.now()}`, connector_ref: v.connector, event: v.event, path: v.path, environment: v.environment };
      world.triggers.push(t);
      json(res, 201, t);
    }],
    ['GET', '/api/settings', (_q, res) => json(res, 200, world.settings)],
    ['PUT', '/api/settings', (_q, res, _p, _u, b) => {
      world.settings = { ...world.settings, ...(b as object) };
      json(res, 200, world.settings);
    }],
    ['GET', '/api/tools', (_q, res, _p, url) => {
      const q = (url.searchParams.get('q') ?? '').toLowerCase();
      json(res, 200, { tools: world.tools.filter((t) => !q || `${t.name} ${t.description}`.toLowerCase().includes(q)) });
    }],
    ['GET', '/api/tools/definitions', (_q, res) => json(res, 200, { tools: world.customTools })],
    ['POST', '/api/tools/definitions', (_q, res, _p, _u, b) => {
      const d = { ...(b as object), created_at: new Date().toISOString(), updated_at: new Date().toISOString() } as World['customTools'][number];
      world.customTools.push(d);
      json(res, 201, d);
    }],
    ['PUT', '/api/tools/definitions/:name', (_q, res, p, _u, b) => {
      world.customTools = world.customTools.map((t) => (t.name === p.name ? { ...t, ...(b as object), updated_at: new Date().toISOString() } : t));
      json(res, 200, world.customTools.find((t) => t.name === p.name));
    }],
    ['DELETE', '/api/tools/definitions/:name', (_q, res, p) => {
      world.customTools = world.customTools.filter((t) => t.name !== p.name);
      json(res, 200, { status: 'deleted' });
    }],
    ['POST', '/api/tools/definitions/:name/test', (_q, res) => json(res, 200, { output: { temp_c: 7, conditions: 'overcast' } })],
    ['GET', '/api/tools/:name', (_q, res, p) => {
      const t = world.tools.find((x) => x.name === p.name);
      if (!t) return json(res, 404, { error: 'tool not found' });
      json(res, 200, { name: t.name, source: t.name.split('.')[0], description: t.description, read_only: t.read_only, input_schema: { type: 'object', properties: Object.fromEntries((t.args ?? []).map((a) => [a.replace('*', ''), { type: 'string' }])), required: (t.args ?? []).filter((a) => a.endsWith('*')).map((a) => a.replace('*', '')) } });
    }],
    ['POST', '/api/tools/:name/call', (_q, res, p) => (p.name === 'inventory.reserve' ? json(res, 502, { error: 'upstream inventory is overloaded' }) : json(res, 200, { output: { status: 'ok' } }))],
    ['GET', '/api/mcp/servers', (_q, res) => json(res, 200, { servers: world.mcpServers })],
    ['POST', '/api/mcp/servers', (_q, res, _p, _u, b) => {
      const cfg = b as World['mcpServers'][number]['config'];
      const s = { config: cfg, connected: true, server: `${cfg.name} 0.1.0`, tools: 3 };
      world.mcpServers.push(s);
      json(res, 201, s);
    }],
    ['DELETE', '/api/mcp/servers/:name', (_q, res, p) => {
      world.mcpServers = world.mcpServers.filter((s) => s.config.name !== p.name);
      json(res, 200, { status: 'removed', name: p.name });
    }],
    // Traces
    ['GET', '/api/traces', (_q, res, _p, url) => json(res, 200, listTraces(world, url.searchParams))],
    ['GET', '/api/traces/spans', (_q, res, _p, url) => json(res, 200, { spans: searchSpans(world, url.searchParams) })],
    ['GET', '/api/traces/stream', (req, res, _p, url) => {
      const send = sse(res);
      const want = url.searchParams.get('trace_id');
      const l = (s: SpanData) => (!want || s.trace_id === want) && send(s);
      spanListeners.add(l);
      const ping = setInterval(() => res.write(': ping\n\n'), 15_000);
      req.on('close', () => {
        spanListeners.delete(l);
        clearInterval(ping);
      });
    }],
    ['GET', '/api/traces/:id', (_q, res, p, url) => {
      const spans = world.traces.get(p.id!);
      if (!spans) return json(res, 404, { error: 'trace not found' });
      return json(res, 200, url.searchParams.get('format') === 'otlp' ? toOtlp(spans) : { trace_id: p.id, spans });
    }],
    // Factory
    ['GET', '/api/factory/v1/projects', (_q, res) => json(res, 200, { projects: world.projects })],
    ['POST', '/api/factory/v1/projects', (_q, res, _p, _u, b) => {
      const p = { ...(b as object), id: `p-${Date.now()}`, created_at: new Date().toISOString(), updated_at: new Date().toISOString() } as World['projects'][number];
      world.projects.push(p);
      json(res, 201, p);
    }],
    ['GET', '/api/factory/v1/projects/:id', (_q, res, p) => {
      const x = world.projects.find((y) => y.id === p.id || y.key === p.id);
      return x ? json(res, 200, x) : json(res, 404, { error: 'project not found' });
    }],
    ['DELETE', '/api/factory/v1/projects/:id', (_q, res, p) => {
      world.projects = world.projects.filter((y) => y.id !== p.id);
      json(res, 200, { status: 'deleted' });
    }],
    ['GET', '/api/factory/v1/projects/:id/work-orders', (_q, res, p) => json(res, 200, { work_orders: world.workOrders.filter((w) => w.project_id === p.id) })],
    ['POST', '/api/factory/v1/projects/:id/work-orders', (_q, res, p, _u, b) => {
      const proj = world.projects.find((y) => y.id === p.id);
      const n = world.workOrders.filter((w) => w.project_id === p.id).length + 150;
      const w = { ...(b as object), id: `wo-${Date.now()}`, key: `${proj?.key ?? 'WO'}-W0${n}`, project_id: p.id!, status: 'new', mission_ids: [], created_by: 'console', created_at: new Date().toISOString(), updated_at: new Date().toISOString() } as unknown as World['workOrders'][number];
      world.workOrders.push(w);
      json(res, 201, w);
    }],
    ['GET', '/api/factory/v1/work-orders/:id', (_q, res, p) => {
      const w = world.workOrders.find((y) => y.id === p.id);
      return w ? json(res, 200, w) : json(res, 404, { error: 'work order not found' });
    }],
    ['POST', '/api/factory/v1/work-orders/:id/start', (_q, res, p) => {
      const w = world.workOrders.find((y) => y.id === p.id);
      if (!w) return json(res, 404, { error: 'work order not found' });
      const proj = world.projects.find((y) => y.id === w.project_id);
      const m = { id: `m-${Date.now()}`, key: `${proj?.key ?? 'M'}-M0${world.missions.length + 20}`, project_id: w.project_id, work_order_id: w.id, status: 'running', attempt: 1, stages: [{ name: 'plan', status: 'running', started_at: new Date().toISOString(), attempts: 1, role: 'planner' }], created_at: new Date().toISOString(), updated_at: new Date().toISOString() };
      world.missions.unshift(m);
      w.status = 'in_mission';
      w.mission_ids = [...(w.mission_ids ?? []), m.id];
      json(res, 201, { mission: m });
    }],
    ['GET', '/api/factory/v1/missions', (_q, res, _p, url) => {
      const pid = url.searchParams.get('project_id');
      const wid = url.searchParams.get('work_order_id');
      json(res, 200, { missions: world.missions.filter((m) => (!pid || m.project_id === pid) && (!wid || m.work_order_id === wid)) });
    }],
    ['GET', '/api/factory/v1/missions/:id', (_q, res, p) => {
      const m = world.missions.find((y) => y.id === p.id || y.key === p.id);
      return m ? json(res, 200, m) : json(res, 404, { error: 'mission not found' });
    }],
    ['POST', '/api/factory/v1/missions/:id/cancel', (_q, res, p) => {
      const m = world.missions.find((y) => y.id === p.id);
      if (m) m.status = 'cancelled';
      json(res, 200, m);
    }],
    ['POST', '/api/factory/v1/missions/:id/retry', (_q, res, p) => {
      const m = world.missions.find((y) => y.id === p.id);
      if (m) {
        m.status = 'running';
        m.attempt = (m.attempt ?? 1) + 1;
      }
      json(res, 200, m);
    }],
    ['GET', '/api/factory/v1/receipts/:id', (_q, res, p) => {
      const r = world.receipts.find((y) => y.id === p.id);
      return r ? json(res, 200, r) : json(res, 404, { error: 'receipt not found' });
    }],
    ['POST', '/api/factory/v1/receipts/verify', (_q, res, _p, _u, b) => {
      const r = (b as { receipt?: { id?: string } })?.receipt;
      json(res, 200, r?.id === 'r-007' ? { valid: false, reason: 'signature does not match the receipt body (key factory-receipt-2026)' } : { valid: true });
    }],
    ['GET', '/api/factory/v1/approvals', (_q, res, _p, url) => {
      const st = url.searchParams.get('status');
      json(res, 200, { approvals: world.approvals.filter((a) => !st || a.status === st) });
    }],
    ['POST', '/api/factory/v1/approvals/:id/:decision', (_q, res, p, _u, b) => {
      const a = world.approvals.find((y) => y.id === p.id);
      if (!a) return json(res, 404, { error: 'approval not found' });
      if (a.status !== 'pending') return json(res, 409, { error: 'already decided' });
      const v = b as { comment?: string; decided_by?: string };
      a.status = p.decision === 'approve' ? 'approved' : 'rejected';
      a.comment = v?.comment;
      a.decided_by = v?.decided_by;
      a.decided_at = new Date().toISOString();
      const m = world.missions.find((y) => y.id === a.mission_id);
      if (m && a.status === 'approved') m.status = 'merged';
      json(res, 200, a);
    }],
    ['GET', '/api/factory/v1/stats', (_q, res) => json(res, 200, { projects: world.projects.length, missions: world.missions.length })],
    ['GET', '/api/factory/v1/events', (req, res) => {
      const send = sse(res);
      const t = setInterval(() => send({ type: 'mission.updated', at: new Date().toISOString(), mission_id: 'm-014', project_id: 'p-gf' }), 10_000);
      req.on('close', () => clearInterval(t));
    }],
    ['POST', '/__mock/reset', (_q, res) => {
      world = createWorld();
      json(res, 200, { ok: true });
    }],
  ];

  const compiled = routes.map(([method, pattern, handler]) => {
    const keys: string[] = [];
    const re = new RegExp(`^${pattern.replace(/:[a-z]+/g, (m) => (keys.push(m.slice(1)), '([^/]+)'))}$`);
    return { method, re, keys, handler, pattern };
  });

  return {
    name: 'goflow-console-mock',
    apply: 'serve',
    configureServer(server) {
      server.middlewares.use(async (req, res, next) => {
        const url = new URL(req.url ?? '/', 'http://localhost');
        if (!/^\/(api|console\/api|health|__mock)(\/|$)/.test(url.pathname)) return next();
        if (factoryOff && url.pathname.startsWith('/api/factory')) return notMounted(res);
        if (authMode === 'password' && !signedIn && url.pathname.startsWith('/api/')) return json(res, 401, { error: 'unauthorized: missing or invalid API key' });
        for (const r of compiled) {
          if (r.method !== req.method) continue;
          const m = r.re.exec(url.pathname);
          if (!m) continue;
          const params = Object.fromEntries(r.keys.map((k, i) => [k, enc(m[i + 1]!)]));
          const body = req.method === 'GET' || req.method === 'DELETE' ? undefined : await readBody(req);
          await new Promise((resolve) => setTimeout(resolve, 60 + Math.random() * 120));
          return r.handler(req, res, params, url, body);
        }
        return notMounted(res);
      });
    },
  };
}

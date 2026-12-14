// A fetch double backed by the typed fixtures, for DOM tests.
import { vi } from 'vitest';
import { createWorld, queueStats, type World } from '../../mock/fixtures';
import { listTraces, searchSpans, toOtlp } from '../../mock/traces';

export interface MockOptions {
  session?: { mode: 'password' | 'off'; authenticated: boolean; password_configured: boolean };
  tracesMounted?: boolean;
  harnessMounted?: boolean;
  factoryMounted?: boolean;
}

const res = (status: number, body: unknown, json = true) =>
  new Response(json ? JSON.stringify(body) : String(body), { status, headers: { 'Content-Type': json ? 'application/json' : 'text/plain' } });

export function installFetch(opts: MockOptions = {}, world: World = createWorld()) {
  const session = opts.session ?? { mode: 'off', authenticated: true, password_configured: false };
  const calls: string[] = [];
  const fn = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = new URL(typeof input === 'string' ? input : input.toString(), 'http://localhost');
    const method = init?.method ?? 'GET';
    const p = url.pathname;
    calls.push(`${method} ${p}${url.search}`);
    if (p === '/console/api/session') {
      if (method === 'POST') {
        const body = JSON.parse(String(init?.body ?? '{}')) as { password?: string };
        return body.password === 'right' ? res(200, { ...session, authenticated: true }) : res(401, { error: 'wrong password', code: 'invalid_password' });
      }
      return res(200, session);
    }
    if (p === '/api/harness/sessions' && opts.harnessMounted === false) return res(404, 'Not found', false);
    if (p === '/api/harness/sessions') return method === 'POST' ? res(201, {session_id:'code-1'}) : res(200,{sessions:[]});
    if (p === '/api/harness/sessions/code-1/prompt') return res(200,{text:'Project summary'});
    if (p === '/api/memory/memories') return res(200,{results:[]});
    if (p === '/api/workspace/sessions') return res(200,{sessions:['workspace-1']});
    if (p === '/api/workspace/sessions/workspace-1') return res(200,{turns:[{user_message:'Question',assistant:'Saved reply'}]});
    if (p === '/health') return res(200, { status: 'ok' });
    if (p === '/api/queue/stats') return res(200, queueStats(world));
    if (p === '/api/jobs') return res(200, world.jobs);
    if (p === '/api/dlq') return res(200, world.dlq);
    if (p === '/api/events') return res(200, world.events.slice(0, 20));
    if (p === '/api/workflows') return res(200, world.workflows);
    if (p.startsWith('/api/workflows/')) {
      const wf = world.workflows.find((w) => w.id === decodeURIComponent(p.split('/')[3] ?? ''));
      return wf ? res(200, wf) : res(404, { error: 'run not found' });
    }
    if (p.startsWith('/api/jobs/')) {
      const job = world.jobs.find((j) => j.id === decodeURIComponent(p.split('/')[3] ?? ''));
      return job ? res(200, job) : res(404, { error: 'job not found' });
    }
    if (p.startsWith('/api/events')) return res(200, world.events.slice(0, 20));
    if (p === '/api/agents') return res(200, { agents: world.agents });
    if (p === '/api/gateway/providers') return res(200, world.providers);
    if (p.startsWith('/api/traces')) {
      if (opts.tracesMounted === false) return res(404, '404 page not found\n', false);
      if (p === '/api/traces') return res(200, listTraces(world, url.searchParams));
      if (p === '/api/traces/spans') return res(200, { spans: searchSpans(world, url.searchParams) });
      const id = decodeURIComponent(p.split('/')[3] ?? '');
      const spans = world.traces.get(id);
      if (!spans) return res(404, { error: 'trace not found' });
      return res(200, url.searchParams.get('format') === 'otlp' ? toOtlp(spans) : { trace_id: id, spans });
    }
    if (p.startsWith('/api/factory')) {
      if (opts.factoryMounted === false) return res(404, '404 page not found\n', false);
      if (p === '/api/factory/v1/approvals') {
        const st = url.searchParams.get('status');
        return res(200, { approvals: world.approvals.filter((a) => !st || a.status === st) });
      }
      if (p === '/api/factory/v1/projects') return res(200, { projects: world.projects });
      if (p === '/api/factory/v1/missions') return res(200, { missions: world.missions });
    }
    return res(404, '404 page not found\n', false);
  });
  vi.stubGlobal('fetch', fn);
  return { fn, calls, world };
}

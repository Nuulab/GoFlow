import { describe, expect, it, vi } from 'vitest';
import GoFlowClient, { GoFlowError } from '../index';

const encoder = new TextEncoder();

function jsonResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: '',
    json: () => Promise.resolve(body),
    text: () => Promise.resolve(JSON.stringify(body)),
  };
}

/** Builds a client whose fetch answers every request with `body` and records the calls. */
function setup(body: unknown = {}, status = 200) {
  const fetchImpl = vi.fn().mockImplementation(() => Promise.resolve(jsonResponse(body, status)));
  const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
  const call = (i = 0) => {
    const [url, init] = fetchImpl.mock.calls[i];
    const u = new URL(url as string);
    return {
      path: u.pathname,
      rawPath: (url as string).slice('http://x'.length).split('?')[0],
      query: u.searchParams,
      method: (init?.method ?? 'GET') as string,
      body: init?.body === undefined ? undefined : JSON.parse(init.body as string),
    };
  };
  return { client, fetchImpl, call };
}

function sseResponse(raw: string) {
  return {
    ok: true,
    status: 200,
    body: new ReadableStream<Uint8Array>({
      start(c) {
        c.enqueue(encoder.encode(raw));
        c.close();
      },
    }),
  };
}

describe('client.tools', () => {
  it('list sends q and limit and unwraps tools', async () => {
    const { client, call } = setup({ tools: [{ name: 'goflow.jobs_list' }] });
    const tools = await client.tools.list({ q: 'jobs', limit: 5 });
    expect(tools).toEqual([{ name: 'goflow.jobs_list' }]);
    const c = call();
    expect([c.method, c.path, c.query.get('q'), c.query.get('limit')]).toEqual(['GET', '/api/tools', 'jobs', '5']);
  });

  it('list without options sends no query string', async () => {
    const { client, fetchImpl } = setup({ tools: [] });
    await client.tools.list();
    expect(fetchImpl.mock.calls[0][0]).toBe('http://x/api/tools');
  });

  it('search is list with q', async () => {
    const { client, call } = setup({ tools: [] });
    await client.tools.search('github issues', 3);
    expect(call().query.get('q')).toBe('github issues');
    expect(call().query.get('limit')).toBe('3');
  });

  it('get encodes the tool name', async () => {
    const { client, call } = setup({ name: 'custom.a/b', source: 'custom' });
    await client.tools.get('custom.a/b');
    expect(call().rawPath).toBe('/api/tools/custom.a%2Fb');
    expect(call().method).toBe('GET');
  });

  it('call posts the arguments and unwraps output', async () => {
    const { client, call } = setup({ output: { count: 2 } });
    const out = await client.tools.call<{ count: number }>('goflow.jobs_list', { status: 'failed' });
    expect(out).toEqual({ count: 2 });
    const c = call();
    expect([c.method, c.path, c.body]).toEqual(['POST', '/api/tools/goflow.jobs_list/call', { status: 'failed' }]);
  });

  it('call sends {} when there are no arguments', async () => {
    const { client, call } = setup({ output: null });
    await client.tools.call('goflow.stats');
    expect(call().body).toEqual({});
  });

  it('batch posts the request as is', async () => {
    const { client, call } = setup({ results: [], duration_ms: 1 });
    const req = { calls: [{ id: 'a', tool: 'x.y', args: { q: 1 }, select: ['items'] }], stop_on_error: true, return: ['a'] };
    await client.tools.batch(req);
    const c = call();
    expect([c.method, c.path, c.body]).toEqual(['POST', '/api/tools/batch', req]);
  });

  it('run posts code with run options at the top level', async () => {
    const { client, call } = setup({ calls: 0, duration_ms: 3, result: 42 });
    const res = await client.tools.run('return 42', { timeout_ms: 1000, max_calls: 5 });
    expect(res.result).toBe(42);
    const c = call();
    expect([c.method, c.path, c.body]).toEqual(['POST', '/api/tools/run', { code: 'return 42', timeout_ms: 1000, max_calls: 5 }]);
  });
});

describe('client.tools.definitions', () => {
  const def = { name: 'weather', description: 'Weather', kind: 'http' as const, http: { method: 'GET', url: 'https://w/{{city}}' } };

  it('list unwraps tools', async () => {
    const { client, call } = setup({ tools: [def] });
    expect(await client.tools.definitions.list()).toEqual([def]);
    expect([call().method, call().path]).toEqual(['GET', '/api/tools/definitions']);
  });

  it('create posts the definition', async () => {
    const { client, call } = setup(def, 201);
    await client.tools.definitions.create(def);
    expect([call().method, call().path, call().body]).toEqual(['POST', '/api/tools/definitions', def]);
  });

  it('get, update and delete use the encoded name', async () => {
    const { client, call } = setup({ status: 'deleted' });
    await client.tools.definitions.get('my tool');
    await client.tools.definitions.update('my tool', def);
    await client.tools.definitions.delete('my tool');
    expect([call(0).method, call(0).rawPath]).toEqual(['GET', '/api/tools/definitions/my%20tool']);
    expect([call(1).method, call(1).rawPath, call(1).body]).toEqual(['PUT', '/api/tools/definitions/my%20tool', def]);
    expect([call(2).method, call(2).rawPath]).toEqual(['DELETE', '/api/tools/definitions/my%20tool']);
  });

  it('test posts arguments and unwraps output', async () => {
    const { client, call } = setup({ output: { temp: 20 } });
    expect(await client.tools.definitions.test('weather', { city: 'Oslo' })).toEqual({ temp: 20 });
    expect([call().method, call().path, call().body]).toEqual(['POST', '/api/tools/definitions/weather/test', { city: 'Oslo' }]);
  });
});

describe('client.mcp', () => {
  it('listServers unwraps servers', async () => {
    const servers = [{ config: { name: 'gh', url: 'https://m' }, connected: true, tools: 3 }];
    const { client, call } = setup({ servers });
    expect(await client.mcp.listServers()).toEqual(servers);
    expect([call().method, call().path]).toEqual(['GET', '/api/mcp/servers']);
  });

  it('addServer posts the config', async () => {
    const { client, call } = setup({ config: { name: 'gh' }, connected: true, tools: 0 }, 201);
    const cfg = { name: 'gh', command: 'npx', args: ['-y', 'server-github'], env: { TOKEN: 't' } };
    await client.mcp.addServer(cfg);
    expect([call().method, call().path, call().body]).toEqual(['POST', '/api/mcp/servers', cfg]);
  });

  it('removeServer deletes by encoded name', async () => {
    const { client, call } = setup({ status: 'removed', name: 'a b' });
    await client.mcp.removeServer('a b');
    expect([call().method, call().rawPath]).toEqual(['DELETE', '/api/mcp/servers/a%20b']);
  });

  it('surfaces server errors as GoFlowError', async () => {
    const { client } = setup({ error: 'mcp server not found: x' }, 404);
    const err = await client.mcp.removeServer('x').catch((e) => e);
    expect(err).toBeInstanceOf(GoFlowError);
    expect(err.status).toBe(404);
  });
});

describe('client.memory', () => {
  it('add posts the request', async () => {
    const { client, call } = setup({ results: [{ id: 'm1', text: 'likes tea', event: 'ADD' }] });
    const req = { text: 'I like tea', user_id: 'u1', infer: false, metadata: { src: 'chat' } };
    const res = await client.memory.add(req);
    expect(res.results[0].event).toBe('ADD');
    expect([call().method, call().path, call().body]).toEqual(['POST', '/api/memory/memories', req]);
  });

  it('list sends scope, repeated categories, JSON filters and paging', async () => {
    const { client, call } = setup({ results: [{ id: 'm1' }] });
    const items = await client.memory.list({
      user_id: 'u1',
      agent_id: 'a1',
      run_id: 'r1',
      namespace: 'ns',
      categories: ['food', 'travel'],
      filters: { src: 'chat' },
      as_of: '2026-01-01T00:00:00Z',
      include_invalid: true,
      limit: 10,
      offset: 20,
    });
    expect(items).toEqual([{ id: 'm1' }]);
    const q = call().query;
    expect(call().path).toBe('/api/memory/memories');
    expect(q.get('user_id')).toBe('u1');
    expect(q.get('agent_id')).toBe('a1');
    expect(q.get('run_id')).toBe('r1');
    expect(q.get('namespace')).toBe('ns');
    expect(q.getAll('category')).toEqual(['food', 'travel']);
    expect(JSON.parse(q.get('filters')!)).toEqual({ src: 'chat' });
    expect(q.get('as_of')).toBe('2026-01-01T00:00:00Z');
    expect(q.get('include_invalid')).toBe('true');
    expect(q.get('limit')).toBe('10');
    expect(q.get('offset')).toBe('20');
  });

  it('deleteAll sends the scope as query parameters', async () => {
    const { client, call } = setup({ deleted: true });
    await client.memory.deleteAll({ user_id: 'u1', namespace: 'ns' });
    const c = call();
    expect([c.method, c.path, c.query.get('user_id'), c.query.get('namespace'), c.query.has('agent_id')]).toEqual([
      'DELETE',
      '/api/memory/memories',
      'u1',
      'ns',
      false,
    ]);
  });

  it('get, update, delete and history address one memory', async () => {
    const { client, call, fetchImpl } = setup({ results: [] });
    await client.memory.get('m/1');
    await client.memory.update('m/1', { text: 'likes green tea' });
    await client.memory.delete('m/1');
    await client.memory.history('m/1');
    expect(fetchImpl).toHaveBeenCalledTimes(4);
    expect([call(0).method, call(0).rawPath]).toEqual(['GET', '/api/memory/memories/m%2F1']);
    expect([call(1).method, call(1).rawPath, call(1).body]).toEqual(['PUT', '/api/memory/memories/m%2F1', { text: 'likes green tea' }]);
    expect([call(2).method, call(2).rawPath]).toEqual(['DELETE', '/api/memory/memories/m%2F1']);
    expect([call(3).method, call(3).rawPath]).toEqual(['GET', '/api/memory/memories/m%2F1/history']);
  });

  it('history unwraps results', async () => {
    const { client } = setup({ results: [{ id: 'e1', memory_id: 'm1', event: 'ADD', created_at: 't' }] });
    expect((await client.memory.history('m1'))[0].event).toBe('ADD');
  });

  it('search posts the request and unwraps results', async () => {
    const { client, call } = setup({ results: [{ id: 'm1', score: 0.9 }] });
    const hits = await client.memory.search({ query: 'tea', user_id: 'u1', limit: 3, threshold: 0.2 });
    expect(hits[0].score).toBe(0.9);
    expect([call().method, call().path, call().body]).toEqual(['POST', '/api/memory/search', { query: 'tea', user_id: 'u1', limit: 3, threshold: 0.2 }]);
  });
});

describe('client.traces', () => {
  it('list sends filters, repeated attr and unwraps traces', async () => {
    const { client, call } = setup({ traces: [{ trace_id: 't1' }] });
    const traces = await client.traces.list({ kind: 'job', status: 'error', q: 'boom', since: '15m', attr: { 'job.id': 'j1', 'agent.id': 'a1' }, limit: 50 });
    expect(traces).toEqual([{ trace_id: 't1' }]);
    const q = call().query;
    expect(call().path).toBe('/api/traces');
    expect(q.get('kind')).toBe('job');
    expect(q.get('status')).toBe('error');
    expect(q.get('q')).toBe('boom');
    expect(q.get('since')).toBe('15m');
    expect(q.getAll('attr')).toEqual(['job.id:j1', 'agent.id:a1']);
    expect(q.get('limit')).toBe('50');
  });

  it('get and span address a trace and a span', async () => {
    const { client, call } = setup({ trace_id: 't1', spans: [] });
    await client.traces.get('t1');
    await client.traces.span('t1', 's 1');
    expect([call(0).method, call(0).rawPath]).toEqual(['GET', '/api/traces/t1']);
    expect([call(1).method, call(1).rawPath]).toEqual(['GET', '/api/traces/t1/spans/s%201']);
  });

  it('stream parses named span events and sends trace_id and kind', async () => {
    const span = { trace_id: 't1', span_id: 's1', name: 'job', kind: 'job', status: 'ok', start: 't' };
    const fetchImpl = vi.fn().mockResolvedValue(sseResponse(`retry: 3000\n: connected\n\nevent: span\nid: s1\ndata: ${JSON.stringify(span)}\n\n`));
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    const spans = [];
    for await (const s of client.traces.stream({ trace_id: 't1', kind: 'job' })) spans.push(s);
    expect(spans).toEqual([span]);
    const url = new URL(fetchImpl.mock.calls[0][0]);
    expect([url.pathname, url.searchParams.get('trace_id'), url.searchParams.get('kind')]).toEqual(['/api/traces/stream', 't1', 'job']);
  });
});

describe('client.queue.scheduled and client.schedules', () => {
  it('scheduled sends limit and unwraps jobs', async () => {
    const { client, call } = setup({ jobs: [{ id: 'j1', status: 'scheduled', created_at: 't' }] });
    const jobs = await client.queue.scheduled(25);
    expect(jobs.map((j) => j.id)).toEqual(['j1']);
    expect([call().method, call().path, call().query.get('limit')]).toEqual(['GET', '/api/queue/scheduled', '25']);
  });

  it('scheduled without a limit sends no query string', async () => {
    const { client, fetchImpl } = setup({ jobs: [] });
    await client.queue.scheduled();
    expect(fetchImpl.mock.calls[0][0]).toBe('http://x/api/queue/scheduled');
  });

  it('schedules.list unwraps schedules', async () => {
    const schedule = { id: 'nightly', name: 'nightly', spec: '0 0 * * *', target: 'workflow report', workflow: 'report', enabled: true };
    const { client, call } = setup({ schedules: [schedule] });
    expect(await client.schedules.list()).toEqual([schedule]);
    expect([call().method, call().path]).toEqual(['GET', '/api/schedules']);
  });

  it('schedules.list throws GoFlowError 404 when no cron runs', async () => {
    const { client } = setup({ error: 'no cron scheduler runs in this process' }, 404);
    const err = await client.schedules.list().catch((e) => e);
    expect(err).toBeInstanceOf(GoFlowError);
    expect(err.status).toBe(404);
    expect(err.message).toBe('no cron scheduler runs in this process');
  });
});

describe('client.factory', () => {
  const F = '/api/factory/v1';

  it('projects: list, create, get, update, delete', async () => {
    const { client, call } = setup({ projects: [{ id: 'p1' }] });
    expect(await client.factory.projects.list()).toEqual([{ id: 'p1' }]);
    const input = { key: 'WEB', name: 'Web', repo: { provider: 'local' as const, path: '/src/web' } };
    await client.factory.projects.create(input);
    await client.factory.projects.get('p/1');
    await client.factory.projects.update('p/1', { name: 'Web 2', settings: { simulated: true } });
    expect([call(0).method, call(0).path]).toEqual(['GET', `${F}/projects`]);
    expect([call(1).method, call(1).path, call(1).body]).toEqual(['POST', `${F}/projects`, input]);
    expect([call(2).method, call(2).rawPath]).toEqual(['GET', `${F}/projects/p%2F1`]);
    expect([call(3).method, call(3).rawPath, call(3).body]).toEqual(['PATCH', `${F}/projects/p%2F1`, { name: 'Web 2', settings: { simulated: true } }]);
  });

  it('projects.delete resolves on 204 No Content without parsing a body', async () => {
    const json = vi.fn().mockRejectedValue(new SyntaxError('Unexpected end of JSON input'));
    const fetchImpl = vi.fn().mockResolvedValue({ ok: true, status: 204, statusText: 'No Content', json });
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    await expect(client.factory.projects.delete('p1')).resolves.toBeUndefined();
    expect(json).not.toHaveBeenCalled();
    expect(fetchImpl.mock.calls[0][0]).toBe(`http://x${F}/projects/p1`);
    expect(fetchImpl.mock.calls[0][1].method).toBe('DELETE');
  });

  it('workOrders: list with filters, create, get, update', async () => {
    const { client, call } = setup({ work_orders: [{ id: 'w1' }] });
    expect(await client.factory.workOrders.list('p1', { status: 'new,ready', q: 'login' })).toEqual([{ id: 'w1' }]);
    await client.factory.workOrders.create('p1', { title: 'Fix login', risk_tier: 't2' });
    await client.factory.workOrders.get('w1');
    await client.factory.workOrders.update('w1', { status: 'blocked', blocked_reason: 'waiting on design' });
    expect([call(0).method, call(0).path, call(0).query.get('status'), call(0).query.get('q')]).toEqual([
      'GET',
      `${F}/projects/p1/work-orders`,
      'new,ready',
      'login',
    ]);
    expect([call(1).method, call(1).path, call(1).body]).toEqual(['POST', `${F}/projects/p1/work-orders`, { title: 'Fix login', risk_tier: 't2' }]);
    expect([call(2).method, call(2).path]).toEqual(['GET', `${F}/work-orders/w1`]);
    expect([call(3).method, call(3).path, call(3).body]).toEqual(['PATCH', `${F}/work-orders/w1`, { status: 'blocked', blocked_reason: 'waiting on design' }]);
  });

  it('workOrders.start unwraps the mission', async () => {
    const { client, call } = setup({ mission: { id: 'm1', status: 'planning' } }, 201);
    const m = await client.factory.workOrders.start('w1');
    expect(m).toEqual({ id: 'm1', status: 'planning' });
    expect([call().method, call().path, call().body]).toEqual(['POST', `${F}/work-orders/w1/start`, undefined]);
  });

  it('missions: list with filters, get, cancel with and without reason, retry', async () => {
    const { client, call } = setup({ missions: [] });
    await client.factory.missions.list({ project_id: 'p1', status: 'blocked', work_order_id: 'w1' });
    await client.factory.missions.get('m1');
    await client.factory.missions.cancel('m1', 'superseded');
    await client.factory.missions.cancel('m1');
    await client.factory.missions.retry('m1');
    const q = call(0).query;
    expect([call(0).path, q.get('project_id'), q.get('status'), q.get('work_order_id')]).toEqual([`${F}/missions`, 'p1', 'blocked', 'w1']);
    expect([call(1).method, call(1).path]).toEqual(['GET', `${F}/missions/m1`]);
    expect([call(2).method, call(2).path, call(2).body]).toEqual(['POST', `${F}/missions/m1/cancel`, { reason: 'superseded' }]);
    expect([call(3).method, call(3).path, call(3).body]).toEqual(['POST', `${F}/missions/m1/cancel`, undefined]);
    expect([call(4).method, call(4).path]).toEqual(['POST', `${F}/missions/m1/retry`]);
  });

  it('receipts: get and verify with head_sha', async () => {
    const { client, call } = setup({ valid: true, reason: 'ok' });
    const receipt = { id: 'r1', mission_id: 'm1', repo: 'o/r', branch: 'b', head_sha: 'abc', checks: [], verdict: 'pass' as const, created_at: 't', key_id: 'k', signature: 's' };
    await client.factory.receipts.get('r1');
    expect(await client.factory.receipts.verify(receipt, 'abc')).toEqual({ valid: true, reason: 'ok' });
    await client.factory.receipts.verify(receipt);
    expect([call(0).method, call(0).path]).toEqual(['GET', `${F}/receipts/r1`]);
    expect([call(1).method, call(1).path, call(1).body]).toEqual(['POST', `${F}/receipts/verify`, { receipt, head_sha: 'abc' }]);
    expect(call(2).body).toEqual({ receipt });
  });

  it('approvals: list by status, get, approve, reject', async () => {
    const { client, call } = setup({ approvals: [{ id: 'a1' }] });
    expect(await client.factory.approvals.list('pending')).toEqual([{ id: 'a1' }]);
    await client.factory.approvals.list();
    await client.factory.approvals.get('a1');
    await client.factory.approvals.approve('a1', { decided_by: 'ana', comment: 'lgtm' });
    await client.factory.approvals.reject('a1', { decided_by: 'ana' });
    expect([call(0).path, call(0).query.get('status')]).toEqual([`${F}/approvals`, 'pending']);
    expect(call(1).query.has('status')).toBe(false);
    expect([call(2).method, call(2).path]).toEqual(['GET', `${F}/approvals/a1`]);
    expect([call(3).method, call(3).path, call(3).body]).toEqual(['POST', `${F}/approvals/a1/approve`, { decided_by: 'ana', comment: 'lgtm' }]);
    expect([call(4).method, call(4).path, call(4).body]).toEqual(['POST', `${F}/approvals/a1/reject`, { decided_by: 'ana' }]);
  });

  it('keys and stats', async () => {
    const { client, call } = setup({ key_id: 'k' });
    await client.factory.keys();
    await client.factory.stats();
    expect([call(0).method, call(0).path]).toEqual(['GET', `${F}/keys`]);
    expect([call(1).method, call(1).path]).toEqual(['GET', `${F}/stats`]);
  });

  it('errors carry the factory error code', async () => {
    const { client } = setup({ error: 'conflict: receipt_stale: head moved', code: 'receipt_stale' }, 409);
    const err = await client.factory.approvals.approve('a1', { decided_by: 'ana' }).catch((e) => e);
    expect(err).toBeInstanceOf(GoFlowError);
    expect([err.status, err.code]).toEqual([409, 'receipt_stale']);
  });

  it('events streams unnamed SSE messages with filters', async () => {
    const ev = { seq: 7, type: 'mission.updated', at: 't', mission_id: 'm1' };
    const fetchImpl = vi.fn().mockResolvedValue(sseResponse(`: connected\nretry: 3000\n\nid: 7\ndata: ${JSON.stringify(ev)}\n\n`));
    const client = new GoFlowClient({ baseUrl: 'http://x', apiKey: 'k', fetch: fetchImpl, autoConnect: false });
    const events = [];
    for await (const e of client.factory.events({ project_id: 'p1', mission_id: 'm1' })) events.push(e);
    expect(events).toEqual([ev]);
    const [url, init] = fetchImpl.mock.calls[0];
    const u = new URL(url);
    expect([u.pathname, u.searchParams.get('project_id'), u.searchParams.get('mission_id')]).toEqual([`${F}/events`, 'p1', 'm1']);
    expect(init.headers.Authorization).toBe('Bearer k');
  });

  it('events throws GoFlowError when the stream request fails', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(jsonResponse({ error: 'unauthorized' }, 401));
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    const it = client.factory.events();
    await expect(it.next()).rejects.toMatchObject({ status: 401, message: 'unauthorized' });
  });

  it('triggers CRUD and self-healing event ingest', async () => {
    const { client, call } = setup({ triggers: [{ id: 'tr1' }], id: 'tr1', matched: true });
    expect(await client.factory.triggers.list('p1')).toEqual([{ id: 'tr1' }]);
    await client.factory.triggers.create('p1', { name: 'CI Heal', kind: 'ci_failure', execution_mode: 'loop' });
    await client.factory.triggers.delete('tr/1');
    const res = await client.factory.triggers.ingest('p1', { kind: 'ci_failure', title: 'Unit tests failed', branch: 'main' });
    expect(res.matched).toBe(true);
    expect([call(0).method, call(0).path]).toEqual(['GET', `${F}/projects/p1/triggers`]);
    expect([call(1).method, call(1).path, call(1).body.execution_mode]).toEqual(['POST', `${F}/projects/p1/triggers`, 'loop']);
    expect([call(2).method, call(2).rawPath]).toEqual(['DELETE', `${F}/triggers/tr%2F1`]);
    expect([call(3).method, call(3).path, call(3).body.kind]).toEqual(['POST', `${F}/projects/p1/events/ingest`, 'ci_failure']);
  });

  it('releases lifecycle (Release Factory)', async () => {
    const { client, call } = setup({ releases: [{ id: 'rel1' }], id: 'rel1', status: 'promoted' });
    expect(await client.factory.releases.list('p1')).toEqual([{ id: 'rel1' }]);
    await client.factory.releases.create('p1', { name: 'v1.2', work_order_ids: ['wo1', 'wo2'] });
    await client.factory.releases.get('rel1');
    await client.factory.releases.start('rel1');
    await client.factory.releases.assemble('rel1');
    await client.factory.releases.approve('rel1', { decided_by: 'alice', comment: 'ship it' });
    await client.factory.releases.reject('rel1', { decided_by: 'bob', comment: 'hold' });
    expect([call(0).method, call(0).path]).toEqual(['GET', `${F}/projects/p1/releases`]);
    expect([call(1).method, call(1).path, call(1).body.work_order_ids]).toEqual(['POST', `${F}/projects/p1/releases`, ['wo1', 'wo2']]);
    expect([call(2).method, call(2).path]).toEqual(['GET', `${F}/releases/rel1`]);
    expect([call(3).method, call(3).path]).toEqual(['POST', `${F}/releases/rel1/start`]);
    expect([call(4).method, call(4).path]).toEqual(['POST', `${F}/releases/rel1/assemble`]);
    expect([call(5).method, call(5).path, call(5).body.decided_by]).toEqual(['POST', `${F}/releases/rel1/approve`, 'alice']);
    expect([call(6).method, call(6).path, call(6).body.decided_by]).toEqual(['POST', `${F}/releases/rel1/reject`, 'bob']);
  });

  it('telemetry, self-improving optimizations, and Dark comprehension debt', async () => {
    const { client, call } = setup({
      project_id: 'p1',
      total_missions: 5,
      optimizations: [{ id: 'opt1' }],
      telemetry: { project_id: 'p1' },
      unreviewed_merges: 2,
    });
    await client.factory.telemetry('p1');
    expect(await client.factory.optimizations.list('p1')).toEqual([{ id: 'opt1' }]);
    await client.factory.optimizations.propose('p1');
    await client.factory.optimizations.apply('opt1');
    await client.factory.optimizations.rollback('opt1');
    await client.factory.comprehensionDebt('p1');
    await client.factory.acknowledgeComprehensionDebt('p1');
    expect([call(0).method, call(0).path]).toEqual(['GET', `${F}/projects/p1/telemetry`]);
    expect([call(1).method, call(1).path]).toEqual(['GET', `${F}/projects/p1/optimizations`]);
    expect([call(2).method, call(2).path]).toEqual(['POST', `${F}/projects/p1/optimizations`]);
    expect([call(3).method, call(3).path]).toEqual(['POST', `${F}/optimizations/opt1/apply`]);
    expect([call(4).method, call(4).path]).toEqual(['POST', `${F}/optimizations/opt1/rollback`]);
    expect([call(5).method, call(5).path]).toEqual(['GET', `${F}/projects/p1/comprehension-debt`]);
    expect([call(6).method, call(6).path]).toEqual(['POST', `${F}/projects/p1/comprehension-debt/acknowledge`]);
  });
});

describe('client.workflowKit', () => {
  const K = '/api/workflow-kit';

  it('mints tenant tokens and manages workflows', async () => {
    const { client, call } = setup({ token: 'gfwk_x', workflows: [{ id: 'wf1' }], workflow: { id: 'wf1' }, issues: [] });
    const tok = await client.workflowKit.mintToken('acme', { ttl_seconds: 600, scopes: ['read'] });
    expect(tok.token).toBe('gfwk_x');
    expect([call(0).method, call(0).path, call(0).body]).toEqual(['POST', `${K}/tokens`, { tenant_id: 'acme', ttl_seconds: 600, scopes: ['read'] }]);
    expect(await client.workflowKit.listWorkflows({ tenant: 'acme' })).toEqual([{ id: 'wf1' }]);
    expect(call(1).query.get('tenant_id')).toBe('acme');
    const def = { name: 'x', trigger: { type: 'manual' }, nodes: [], edges: [] };
    await client.workflowKit.createWorkflow(def, { tenant: 'acme' });
    expect([call(2).method, call(2).path, call(2).query.get('tenant_id')]).toEqual(['POST', `${K}/workflows`, 'acme']);
    await client.workflowKit.updateWorkflow({ ...def, id: 'wf/1', version: 3 });
    expect([call(3).method, call(3).rawPath, call(3).body.version]).toEqual(['PUT', `${K}/workflows/wf%2F1`, 3]);
    await client.workflowKit.setEnabled('wf1', true);
    await client.workflowKit.setEnabled('wf1', false);
    await client.workflowKit.duplicateWorkflow('wf1');
    expect([call(4).path, call(5).path, call(6).path]).toEqual([`${K}/workflows/wf1/enable`, `${K}/workflows/wf1/disable`, `${K}/workflows/wf1/duplicate`]);
  });

  it('sends events, lists and controls runs', async () => {
    const { client, call } = setup({ run: { id: 'r1' }, runs: [], event_id: 'e1', runs_started: [] });
    await client.workflowKit.sendEvent({ name: 'user.signup', data: { plan: 'pro' } }, { tenant: 'acme' });
    expect([call(0).path, call(0).query.get('tenant_id'), call(0).body]).toEqual([`${K}/events`, 'acme', { name: 'user.signup', data: { plan: 'pro' } }]);
    await client.workflowKit.listRuns({ workflow_id: 'wf1', status: 'failed', limit: 10 });
    expect([call(1).query.get('workflow_id'), call(1).query.get('status'), call(1).query.get('limit')]).toEqual(['wf1', 'failed', '10']);
    expect(await client.workflowKit.getRun('r1')).toEqual({ id: 'r1' });
    await client.workflowKit.cancelRun('r1');
    await client.workflowKit.retryRun('r1', { from_start: true });
    expect([call(3).path, call(4).path, call(4).body]).toEqual([`${K}/runs/r1/cancel`, `${K}/runs/r1/retry`, { from_start: true }]);
    await client.workflowKit.testRun({ name: 'x', trigger: { type: 'manual' }, nodes: [], edges: [] }, { a: 1 }, { skip_delays: false, tenant: 'acme' });
    expect([call(5).path, call(5).body.data, call(5).body.skip_delays]).toEqual([`${K}/workflows/test`, { a: 1 }, false]);
  });

  it('manages remote action endpoints', async () => {
    const { client, call } = setup({ remote: { id: 'rem1', url: 'https://app/actions', actions: ['a'] }, remotes: [] });
    const r = await client.workflowKit.addRemote('https://app/actions', 'secret-secret-secret');
    expect(r.id).toBe('rem1');
    expect(call(0).body).toEqual({ url: 'https://app/actions', secret: 'secret-secret-secret' });
    await client.workflowKit.syncRemote('rem1');
    await client.workflowKit.removeRemote('rem1');
    expect([call(1).method, call(1).path, call(2).method]).toEqual(['POST', `${K}/remotes/rem1/sync`, 'DELETE']);
  });

  it('streams live updates', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(sseResponse('data: {"type":"ready"}\n\ndata: {"type":"node.updated","run_id":"r1"}\n\n'));
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    const got: string[] = [];
    for await (const u of client.workflowKit.stream({ run_id: 'r1', tenant: 'acme' })) got.push(u.type);
    expect(got).toEqual(['ready', 'node.updated']);
    const url = new URL(fetchImpl.mock.calls[0][0] as string);
    expect([url.pathname, url.searchParams.get('run_id'), url.searchParams.get('tenant_id')]).toEqual([`${K}/stream`, 'r1', 'acme']);
  });
});

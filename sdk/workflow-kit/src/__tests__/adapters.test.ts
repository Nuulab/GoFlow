import { describe, expect, it, vi } from 'vitest';
import { KitClient, MockAdapter, SAMPLE_WORKFLOW, tokenExpiry, type Run } from '../index';
import { createActionHandler, NonRetriableError, signRequest, toNodeHandler } from '../server';

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });

function fakeToken(exp: number) {
  const body = Buffer.from(JSON.stringify({ t: 'acme', scp: ['read'], exp, iat: 0 })).toString('base64url');
  return `gfwk_${body}.sig`;
}

describe('KitClient', () => {
  it('sends the tenant token and maps routes', async () => {
    const fetch = vi.fn().mockImplementation(async () => json({ workflows: [{ id: 'wf_1' }] }));
    const c = new KitClient({ baseUrl: 'https://flows.example.com/', token: 'gfwk_abc.def', fetch });
    expect(await c.listWorkflows()).toEqual([{ id: 'wf_1' }]);
    const [url, init] = fetch.mock.calls[0];
    expect(url).toBe('https://flows.example.com/api/workflow-kit/workflows');
    expect(init.headers.Authorization).toBe('Bearer gfwk_abc.def');
    await c.listRuns({ workflow_id: 'wf 1', status: 'failed' });
    expect(fetch.mock.calls[1][0]).toBe('https://flows.example.com/api/workflow-kit/runs?workflow_id=wf+1&status=failed');
    await c.retryRun('run/1', { from_start: true });
    expect(fetch.mock.calls[2][0]).toBe('https://flows.example.com/api/workflow-kit/runs/run%2F1/retry');
    expect(JSON.parse(fetch.mock.calls[2][1].body)).toEqual({ from_start: true });
  });

  it('refreshes an expiring token and retries once after a 401', async () => {
    const getToken = vi.fn().mockResolvedValueOnce(fakeToken(Date.now() / 1000 + 3600)).mockResolvedValueOnce('fresh');
    const fetch = vi.fn().mockResolvedValueOnce(json({ error: 'expired' }, 401)).mockResolvedValueOnce(json({ actions: [], events: [] }));
    const c = new KitClient({ token: fakeToken(Date.now() / 1000 + 10), getToken, fetch });
    await c.catalog();
    expect(getToken).toHaveBeenCalledTimes(2);
    expect(fetch.mock.calls[1][1].headers.Authorization).toBe('Bearer fresh');
    expect(tokenExpiry(fakeToken(123))).toBe(123);
  });

  it('surfaces validation issues on 422', async () => {
    const fetch = vi.fn().mockResolvedValue(json({ error: 'live', code: 'invalid_workflow', issues: [{ severity: 'error', code: 'x', message: 'm', node_id: 'a' }] }, 422));
    const c = new KitClient({ token: 't', fetch });
    await expect(c.updateWorkflow({ id: 'wf', name: 'x', trigger: { type: 'manual' }, nodes: [], edges: [] })).rejects.toMatchObject({ status: 422, issues: [{ node_id: 'a' }] });
  });

  it('streams updates over fetch-based SSE', async () => {
    const enc = new TextEncoder();
    const body = new ReadableStream({
      start(ctrl) {
        ctrl.enqueue(enc.encode('data: {"type":"ready"}\n\n: ping\n\ndata: {"type":"node.updated","run_id":"r1"}\n\n'));
      },
    });
    const fetch = vi.fn().mockResolvedValueOnce(new Response(body, { status: 200 })).mockReturnValue(new Promise(() => {}));
    const c = new KitClient({ token: 't', fetch });
    const got: string[] = [];
    const stop = c.subscribe({ run_id: 'r1' }, (u) => got.push(u.type));
    await vi.waitFor(() => expect(got).toEqual(['ready', 'node.updated']));
    expect(fetch.mock.calls[0][0]).toContain('/stream?run_id=r1');
    expect(fetch.mock.calls[0][1].headers.Authorization).toBe('Bearer t');
    stop();
  });
});

describe('MockAdapter', () => {
  it('runs the sample workflow with live node updates and branches', async () => {
    const m = new MockAdapter({ seed: false, latency: 1, delayMs: 1 });
    const { workflow } = await m.createWorkflow({ ...SAMPLE_WORKFLOW, enabled: true });
    const updates: string[] = [];
    m.subscribe({ workflow_id: workflow.id }, (u) => u.node && updates.push(`${u.node.node_id}:${u.node.status}`));
    const res = await m.sendEvent({ name: 'user.signup', data: { email: 'a@b.co', name: 'A', plan: 'free', seats: 1 } });
    expect(res.runs).toHaveLength(1);
    let run: Run;
    await vi.waitFor(async () => {
      run = await m.getRun(res.runs[0]);
      expect(run.status).toBe('completed');
    });
    expect(run!.nodes.tag_lead.status).toBe('completed');
    expect(run!.nodes.alert_sales.status).toBe('skipped');
    expect(updates).toContain('is_paid:completed');
  });

  it('fails like the server and retries from the failed step', async () => {
    const m = new MockAdapter({ seed: false, latency: 1, delayMs: 1 });
    const { workflow } = await m.createWorkflow({ ...SAMPLE_WORKFLOW, enabled: true });
    const run = await m.runWorkflow(workflow.id!, { email: 'x@y.z', name: 'X', plan: 'pro', seats: 5000 });
    await vi.waitFor(async () => expect((await m.getRun(run.id)).status).toBe('failed'));
    const failed = await m.getRun(run.id);
    expect(failed.failed_node).toBe('score');
    const retry = await m.retryRun(run.id);
    expect(retry.nodes.welcome.memoized).toBe(true);
  });

  it('rejects enabling invalid workflows with issues', async () => {
    const m = new MockAdapter({ seed: false });
    await expect(m.createWorkflow({ name: 'x', enabled: true, trigger: { type: 'event' }, nodes: [], edges: [] })).rejects.toMatchObject({ status: 422 });
  });
});

describe('createActionHandler', () => {
  const secret = '0123456789abcdef-secret';
  const handler = createActionHandler({
    secret,
    actions: [
      {
        kind: 'crm.lookup', name: 'Look up', input_schema: { type: 'object', required: ['email'], properties: { email: { type: 'string' } } },
        handler: ({ input, run }) => ({ name: `Ada for ${run.tenant_id}`, email: input.email }),
      },
      { kind: 'boom', name: 'Boom', handler: () => { throw new NonRetriableError('nope'); } },
    ],
  });
  const send = async (payload: unknown, opts: { ts?: number; delivery?: string; secret?: string } = {}) => {
    const body = JSON.stringify(payload);
    const ts = opts.ts ?? Math.floor(Date.now() / 1000);
    const delivery = opts.delivery ?? `d_${Math.random()}`;
    const sig = await signRequest(opts.secret ?? secret, ts, delivery, body);
    return handler(new Request('http://x/actions', { method: 'POST', body, headers: { 'x-goflow-timestamp': String(ts), 'x-goflow-delivery': delivery, 'x-goflow-signature': sig } }));
  };

  it('matches the Go signer byte for byte', async () => {
    expect(await signRequest(secret, 1700000000, 'dlv_test', '{"type":"catalog"}')).toBe('v1=33d9a140612e53b744d5c8f86c573dfb26163038442e59b4673c271921c969ac');
  });

  it('serves the catalog without handlers and invokes actions', async () => {
    const cat = await (await send({ type: 'catalog' })).json();
    expect(cat.actions.map((a: any) => a.kind)).toEqual(['crm.lookup', 'boom']);
    expect(cat.actions[0].handler).toBeUndefined();
    const res = await send({ type: 'invoke', kind: 'crm.lookup', input: { email: 'a@b.co' }, steps: {}, run: { tenant_id: 'acme' } });
    expect(await res.json()).toEqual({ output: { name: 'Ada for acme', email: 'a@b.co' } });
  });

  it('rejects bad signatures, stale timestamps and replays', async () => {
    expect((await send({ type: 'catalog' }, { secret: 'wrong-secret-wrong-secret' })).status).toBe(401);
    expect((await send({ type: 'catalog' }, { ts: Math.floor(Date.now() / 1000) - 3600 })).status).toBe(401);
    expect((await send({ type: 'catalog' }, { delivery: 'same' })).status).toBe(200);
    expect((await send({ type: 'catalog' }, { delivery: 'same' })).status).toBe(401);
  });

  it('validates input and marks non-retriable failures', async () => {
    const bad = await send({ type: 'invoke', kind: 'crm.lookup', input: {}, run: {} });
    expect(bad.status).toBe(400);
    expect((await bad.json()).retryable).toBe(false);
    const boom = await send({ type: 'invoke', kind: 'boom', input: {}, run: {} });
    expect(await boom.json()).toEqual({ error: 'nope', retryable: false });
  });

  it('adapts to node:http / Express', async () => {
    const body = JSON.stringify({ type: 'catalog' });
    const ts = Math.floor(Date.now() / 1000);
    const sig = await signRequest(secret, ts, 'node-1', body);
    const listeners: Record<string, (c?: any) => void> = {};
    const req = { method: 'POST', url: '/actions', headers: { 'x-goflow-timestamp': String(ts), 'x-goflow-delivery': 'node-1', 'x-goflow-signature': sig }, on: (ev: string, cb: any) => (listeners[ev] = cb) };
    const res = { statusCode: 0, headers: {} as Record<string, string>, body: '', setHeader(k: string, v: string) { this.headers[k] = v; }, end(b: string) { this.body = b; } };
    const done = toNodeHandler(handler)(req as any, res as any);
    listeners.data(Buffer.from(body));
    listeners.end();
    await done;
    expect(res.statusCode).toBe(200);
    expect(JSON.parse(res.body).actions).toHaveLength(2);
  });
});

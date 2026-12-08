import { describe, expect, it, vi } from 'vitest';
import GoFlowClient, { GoFlowError, PlatformMonitor } from '../index';

const encoder = new TextEncoder();

function sseBody(events: unknown[]) {
  return new ReadableStream<Uint8Array>({
    start(c) {
      c.enqueue(encoder.encode(events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join('')));
      c.close();
    },
  });
}

function jsonResponse(body: unknown, status = 200) {
  return {
    ok: status >= 200 && status < 300,
    status,
    statusText: '',
    json: () => Promise.resolve(body),
    text: () => Promise.resolve(JSON.stringify(body)),
  };
}

/** Minimal WebSocket fake that records sent frames and lets the test open/close it. */
function fakeWebSocket() {
  const sockets: any[] = [];
  class FakeWS {
    static OPEN = 1;
    readyState = 0;
    sent: any[] = [];
    onopen: (() => void) | null = null;
    onclose: (() => void) | null = null;
    onerror: ((e: any) => void) | null = null;
    onmessage: ((e: any) => void) | null = null;
    constructor(public url: string) {
      sockets.push(this);
    }
    send(data: string) {
      this.sent.push(JSON.parse(data));
    }
    close() {
      this.readyState = 3;
    }
    open() {
      this.readyState = 1;
      this.onopen?.();
    }
  }
  return { FakeWS: FakeWS as unknown as typeof WebSocket, sockets };
}

// Frames as sent by the server's /api/agents/:id/stream (agent RunEvents).
const agentFrames = [
  { type: 'start', content: 'Say hello', iteration: 0 },
  { type: 'token', content: '{"action":"final_answer",', iteration: 1 },
  { type: 'token', content: '"action_input":"Hello world"}', iteration: 1 },
  { type: 'step', content: 'Hello world', iteration: 1 },
  { type: 'done', content: 'Hello world', output: 'Hello world', iterations: 1 },
];

describe('agent streaming contract', () => {
  it('runStream yields the final answer once for RunEvent frames', async () => {
    const fetchImpl = vi.fn().mockResolvedValue({ ok: true, status: 200, body: sseBody(agentFrames) });
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    const chunks: string[] = [];
    for await (const c of client.agent('a').runStream('Say hello')) chunks.push(c);
    expect(chunks).toEqual(['Hello world']);
  });

  it('streamEvents yields every frame and throws error frames with their status', async () => {
    const fetchImpl = vi
      .fn()
      .mockResolvedValueOnce({ ok: true, status: 200, body: sseBody(agentFrames) })
      .mockResolvedValueOnce({
        ok: true,
        status: 200,
        body: sseBody([{ type: 'start' }, { type: 'error', error: 'context deadline exceeded', status: 504 }]),
      });
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    const types: string[] = [];
    for await (const ev of client.agent('a').streamEvents('Say hello', { timeout: 30 })) types.push(ev.type);
    expect(types).toEqual(['start', 'token', 'token', 'step', 'done']);
    expect(JSON.parse(fetchImpl.mock.calls[0][1].body)).toEqual({ task: 'Say hello', timeout: 30 });

    const err = await (async () => {
      for await (const _ of client.agent('a').streamEvents('x')) {
        // drain
      }
    })().catch((e) => e);
    expect(err).toBeInstanceOf(GoFlowError);
    expect(err.status).toBe(504);
    expect(err.code).toBe('stream_error');
  });

  it('run() surfaces failed runs (non-2xx) as GoFlowError with the RunResult body', async () => {
    const body = { output: '', iterations: 3, success: false, error: 'agent reached max iterations (3)' };
    const fetchImpl = vi.fn().mockResolvedValue(jsonResponse(body, 502));
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    const err = await client.agent('a').run('t').catch((e) => e);
    expect(err).toBeInstanceOf(GoFlowError);
    expect(err.status).toBe(502);
    expect(err.body).toEqual(body);
  });
});

describe('websocket subscriptions', () => {
  it('adds the API key as ?token=, dedupes topics and re-subscribes after reconnect', async () => {
    const { FakeWS, sockets } = fakeWebSocket();
    const client = new GoFlowClient({
      baseUrl: 'http://x',
      apiKey: 'k 1',
      WebSocket: FakeWS,
      autoConnect: false,
      reconnect: false,
    });
    const p = client.connect();
    sockets[0].open();
    await p;
    expect(sockets[0].url).toBe('ws://x/ws?token=k%201');

    client.subscribe('agent:a', 'jobs');
    client.subscribe('agent:a');
    expect(sockets[0].sent).toEqual([{ type: 'subscribe', payload: { topics: ['agent:a', 'jobs'] } }]);
    client.unsubscribe('jobs', 'never-subscribed');
    expect(sockets[0].sent.at(-1)).toEqual({ type: 'unsubscribe', payload: { topics: ['jobs'] } });

    const p2 = client.connect.call(Object.assign(client, { ws: null }));
    sockets[1].open();
    await p2;
    expect(sockets[1].sent).toEqual([{ type: 'subscribe', payload: { topics: ['agent:a'] } }]);
  });

  it('channels and the monitor subscribe to their topics', async () => {
    const { FakeWS, sockets } = fakeWebSocket();
    const fetchImpl = vi.fn().mockResolvedValue(jsonResponse([]));
    const client = new GoFlowClient({ baseUrl: 'http://x', WebSocket: FakeWS, fetch: fetchImpl, autoConnect: false });
    const p = client.connect();
    sockets[0].open();
    await p;

    const off = client.channel('orders').subscribe('created', () => {});
    expect(sockets[0].sent.at(-1)).toEqual({ type: 'subscribe', payload: { topics: ['channel:orders'] } });
    off();
    expect(sockets[0].sent.at(-1)).toEqual({ type: 'unsubscribe', payload: { topics: ['channel:orders'] } });

    const monitor = new PlatformMonitor(client, { autoStart: false });
    monitor.start();
    expect(sockets[0].sent.at(-1)).toEqual({ type: 'subscribe', payload: { topics: ['jobs', 'workflows'] } });
    monitor.destroy();
    expect(sockets[0].sent.at(-1)).toEqual({ type: 'unsubscribe', payload: { topics: ['jobs', 'workflows'] } });
  });
});

describe('HTTP contract changes', () => {
  it('settings.update is partial and returns the settings', async () => {
    const settings = { max_iterations: 10, default_timeout: 90, verbose_logging: true, allowed_origins: ['*'] };
    const fetchImpl = vi.fn().mockResolvedValue(jsonResponse(settings));
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    await expect(client.settings.update({ default_timeout: '90s' })).resolves.toEqual(settings);
    expect(JSON.parse(fetchImpl.mock.calls[0][1].body)).toEqual({ default_timeout: '90s' });
  });

  it('connect: optional trigger filter, environment header, install expiry, delete trigger', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(jsonResponse({}));
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    await client.connectors.listTriggers();
    expect(fetchImpl.mock.calls[0][0]).toBe('http://x/api/connect/triggers');
    await client.connectors.dispatchTrigger('github/gh', 'push', { a: 1 }, 'sha256=ab', 'preview');
    expect(fetchImpl.mock.calls[1][1].headers['X-Connect-Environment']).toBe('preview');
    await client.connectors.install({
      connector: 'github/gh',
      subject: { type: 'user', id: 'u1' },
      access_token: 't',
      token_type: 'token',
      expires_at: '2030-01-01T00:00:00Z',
    });
    expect(JSON.parse(fetchImpl.mock.calls[2][1].body)).toMatchObject({ token_type: 'token', expires_at: '2030-01-01T00:00:00Z' });
    await client.connectors.deleteTrigger('trig-1');
    expect(fetchImpl.mock.calls[3][0]).toBe('http://x/api/connect/triggers/trig-1');
    expect(fetchImpl.mock.calls[3][1].method).toBe('DELETE');
  });

  it('embed passes the model and createAgent passes max_iterations', async () => {
    const fetchImpl = vi.fn().mockResolvedValue(jsonResponse({}));
    const client = new GoFlowClient({ baseUrl: 'http://x', fetch: fetchImpl, autoConnect: false });
    await client.ai.embed('q', { model: 'openai/text-embedding-3-small' });
    expect(JSON.parse(fetchImpl.mock.calls[0][1].body)).toEqual({ value: 'q', model: 'openai/text-embedding-3-small' });
    await client.createAgent('a1', { max_iterations: 3 });
    expect(JSON.parse(fetchImpl.mock.calls[1][1].body)).toEqual({ id: 'a1', max_iterations: 3 });
    await client.queue.enqueue('send', {}, { delay: 500, maxRetries: 2 });
    expect(JSON.parse(fetchImpl.mock.calls[2][1].body)).toEqual({ name: 'send', data: {}, delay_ms: 500, max_retries: 2 });
  });
});

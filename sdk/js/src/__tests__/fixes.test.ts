import { afterEach, describe, expect, it, vi } from 'vitest';
import GoFlowClient, { ChatSession, GoFlowError, PlatformMonitor, isGoFlowError } from '../index';

const encoder = new TextEncoder();

function sse(events: unknown[]): string {
  return events.map((e) => `data: ${JSON.stringify(e)}\n\n`).join('');
}

/** A streaming body that emits `first` and then stays open until cancelled. */
function hangingStream(first: string) {
  const cancel = vi.fn();
  const stream = new ReadableStream<Uint8Array>({
    start(controller) {
      controller.enqueue(encoder.encode(first));
    },
    cancel,
  });
  return { stream, cancel };
}

/** A body whose chunks are pushed manually by the test. Like real fetch, aborting errors the body. */
function controlledStream() {
  let ctrl!: ReadableStreamDefaultController<Uint8Array>;
  const cancel = vi.fn();
  const stream = new ReadableStream<Uint8Array>({
    start(c) {
      ctrl = c;
    },
    cancel,
  });
  return {
    stream,
    cancel,
    push: (event: unknown) => ctrl.enqueue(encoder.encode(sse([event]))),
    close: () => ctrl.close(),
    /** fetch mock implementation that returns this body and honours init.signal. */
    respond: (_url: string, init: RequestInit) => {
      init.signal?.addEventListener('abort', () => {
        const err = new Error('The operation was aborted');
        err.name = 'AbortError';
        try {
          ctrl.error(err);
        } catch {
          // already closed
        }
      });
      return Promise.resolve({ ok: true, status: 200, body: stream });
    },
  };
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

function textResponse(text: string, status: number) {
  return {
    ok: false,
    status,
    statusText: '',
    json: () => Promise.reject(new SyntaxError('not json')),
    text: () => Promise.resolve(text),
  };
}

function newClient(fetchImpl: any) {
  return new GoFlowClient({ baseUrl: 'http://localhost:8080', fetch: fetchImpl, autoConnect: false });
}

const tick = () => new Promise((r) => setTimeout(r, 0));

describe('Bug 1: bound store methods', () => {
  it('getSnapshot and other store methods work when passed by reference', () => {
    const client = newClient(vi.fn());
    const chat = client.createChat();
    const { getSnapshot, subscribe, watch, asSvelteStore, stop, clear, setMessages } = chat;

    // Mimics useSyncExternalStore(chat.subscribe, chat.getSnapshot)
    const unsub = subscribe(() => {});
    expect(getSnapshot().status).toBe('idle');
    expect(() => stop()).not.toThrow();
    setMessages([{ id: 'm1', role: 'user', content: 'hi', createdAt: '' }]);
    expect(getSnapshot().messages).toHaveLength(1);
    clear();
    expect(getSnapshot().messages).toHaveLength(0);
    const unwatch = watch(() => {});
    const unsvelte = asSvelteStore().subscribe(() => {});
    unsub();
    unwatch();
    unsvelte();

    const monitor = client.createMonitor();
    const { getSnapshot: monitorSnapshot, destroy } = monitor;
    expect(monitorSnapshot().loading).toBe(false);
    expect(() => destroy()).not.toThrow();
  });
});

describe('Bug 2: ChatSession turn handling', () => {
  it('a superseded turn cannot set status to idle while the new turn streams', async () => {
    const first = controlledStream();
    const second = controlledStream();
    const fetchImpl = vi.fn().mockImplementationOnce(first.respond).mockImplementationOnce(second.respond);
    const chat = newClient(fetchImpl).createChat();

    const p1 = chat.send('first');
    first.push({ type: 'text-delta', text: 'partial' });
    await tick();
    await tick();
    expect(chat.getSnapshot().status).toBe('streaming');

    const p2 = chat.send('second');
    // Let the aborted first turn settle completely.
    await p1;
    await tick();
    expect(chat.getSnapshot().status).toBe('streaming');

    second.push({ type: 'text-delta', text: 'answer' });
    await tick();
    await tick();
    expect(chat.getSnapshot().status).toBe('streaming');

    second.close();
    const reply = await p2;
    expect(reply?.content).toBe('answer');
    expect(chat.getSnapshot().status).toBe('idle');
    const last = chat.getSnapshot().messages.at(-1);
    expect(last?.content).toBe('answer');
  });

  it('a late workspace response after stop() does not mutate state', async () => {
    let resolveRun!: (v: unknown) => void;
    const fetchImpl = vi.fn().mockReturnValueOnce(
      new Promise((r) => {
        resolveRun = r;
      })
    );
    const chat = newClient(fetchImpl).createChat({ mode: 'workspace' });
    const p = chat.send('hello');
    chat.stop();
    expect(chat.getSnapshot().status).toBe('idle');
    resolveRun(jsonResponse({ session_id: 's1', turn: { assistant: 'late' } }));
    await p;
    expect(chat.getSnapshot().sessionId).toBeUndefined();
    expect(chat.getSnapshot().messages.some((m) => m.content === 'late')).toBe(false);
  });

  it('send() goes submitted -> streaming -> idle without an idle flash', async () => {
    const body = sse([{ type: 'text-delta', text: 'ok' }]);
    const fetchImpl = vi.fn().mockResolvedValueOnce({
      ok: true,
      status: 200,
      body: new ReadableStream({
        start(c) {
          c.enqueue(encoder.encode(body));
          c.close();
        },
      }),
    });
    const chat = newClient(fetchImpl).createChat();
    const statuses: string[] = [];
    chat.subscribe((s) => {
      if (statuses.at(-1) !== s.status) statuses.push(s.status);
    });
    await chat.send('hi');
    expect(statuses).toEqual(['submitted', 'streaming', 'idle']);
  });

  it('sending during a stream never passes through idle', async () => {
    const first = controlledStream();
    const second = controlledStream();
    const fetchImpl = vi.fn().mockImplementationOnce(first.respond).mockImplementationOnce(second.respond);
    const chat = newClient(fetchImpl).createChat();
    const p1 = chat.send('one');
    await tick();
    const statuses: string[] = [];
    chat.subscribe((s) => statuses.push(s.status));
    const p2 = chat.send('two');
    await p1;
    second.close();
    await p2;
    expect(statuses.slice(0, -1)).not.toContain('idle');
    expect(statuses.at(-1)).toBe('idle');
  });
});

describe('Bug 3: leaving a stream early closes the request', () => {
  it('agent.runStream cancels the reader and aborts the request on break', async () => {
    const { stream, cancel } = hangingStream(sse([{ type: 'chunk', content: 'a' }]));
    const fetchImpl = vi.fn().mockResolvedValueOnce({ ok: true, status: 200, body: stream });
    const client = newClient(fetchImpl);
    for await (const chunk of client.agent('a1').runStream('go')) {
      expect(chunk).toBe('a');
      break;
    }
    expect(cancel).toHaveBeenCalled();
    const signal: AbortSignal = fetchImpl.mock.calls[0][1].signal;
    expect(signal.aborted).toBe(true);
  });

  it('ai.streamText cancels the reader and aborts the request on break', async () => {
    const { stream, cancel } = hangingStream(sse([{ type: 'text-delta', text: 'x' }]));
    const fetchImpl = vi.fn().mockResolvedValueOnce({ ok: true, status: 200, body: stream });
    const client = newClient(fetchImpl);
    for await (const part of client.ai.streamText({ prompt: 'hi' })) {
      expect(part.text).toBe('x');
      break;
    }
    expect(cancel).toHaveBeenCalled();
    expect(fetchImpl.mock.calls[0][1].signal.aborted).toBe(true);
  });

  it('workflow.stream cancels the reader and aborts the request on break', async () => {
    const { stream, cancel } = hangingStream(sse([{ run_id: 'r', data: 1, timestamp: '' }]));
    const fetchImpl = vi.fn().mockResolvedValueOnce({ ok: true, status: 200, body: stream });
    const client = newClient(fetchImpl);
    for await (const chunk of client.workflow('r').stream()) {
      expect(chunk.data).toBe(1);
      break;
    }
    expect(cancel).toHaveBeenCalled();
    expect(fetchImpl.mock.calls[0][1].signal.aborted).toBe(true);
  });

  it('a caller AbortSignal still aborts the request', async () => {
    const fetchImpl = vi.fn().mockImplementation((_url: string, init: RequestInit) => {
      return new Promise((_resolve, reject) => {
        init.signal!.addEventListener('abort', () => {
          const err = new Error('aborted');
          err.name = 'AbortError';
          reject(err);
        });
      });
    });
    const client = newClient(fetchImpl);
    const controller = new AbortController();
    const it = client.ai.streamText({ prompt: 'hi' }, { signal: controller.signal });
    const next = it.next();
    controller.abort();
    await expect(next).rejects.toMatchObject({ name: 'AbortError' });
  });
});

describe('Bug 5: channel controllers do not leak listeners', () => {
  it('caches controllers per name and removes listeners on unsubscribe/dispose', () => {
    const client = newClient(vi.fn());
    const listeners = () => client['eventHandlers'].get('channel.message')?.size ?? 0;

    const a = client.channel('deploys');
    const b = client.channel('deploys');
    expect(a).toBe(b);
    expect(listeners()).toBe(0);

    const received: any[] = [];
    const off1 = a.subscribe('done', (d) => received.push(d));
    const off2 = a.subscribe('*', () => {});
    for (let i = 0; i < 10; i++) client.channel('deploys');
    expect(listeners()).toBe(1);

    client['handleEvent']({
      type: 'channel.message',
      data: { channel: 'deploys', topic: 'done', data: { id: 1 } },
      timestamp: '',
    });
    expect(received).toEqual([{ id: 1 }]);

    off1();
    expect(listeners()).toBe(1);
    off2();
    expect(listeners()).toBe(0);

    a.subscribe('done', () => {});
    expect(listeners()).toBe(1);
    a.dispose();
    expect(listeners()).toBe(0);
    expect(client.channel('deploys')).not.toBe(a);
  });
});

describe('Bug 6: connected fires once', () => {
  it('does not re-emit connected for the server welcome message', async () => {
    let socket: any;
    class FakeWS {
      static OPEN = 1;
      readyState = 0;
      onopen: any;
      onclose: any;
      onerror: any;
      onmessage: any;
      constructor() {
        socket = this;
      }
      send() {}
      close() {}
    }
    const client = new GoFlowClient({
      baseUrl: 'http://localhost:8080',
      WebSocket: FakeWS as any,
      autoConnect: false,
      reconnect: false,
    });
    const onConnected = vi.fn();
    const onAny = vi.fn();
    client.on('connected', onConnected);
    client.on('*', onAny);
    const p = client.connect();
    socket.readyState = 1;
    socket.onopen();
    await p;
    socket.onmessage({ data: JSON.stringify({ type: 'connected', data: { message: 'Connected to GoFlow' } }) });
    expect(onConnected).toHaveBeenCalledTimes(1);
    expect(onAny).toHaveBeenCalledWith(expect.objectContaining({ type: 'connected' }));
  });
});

describe('Bug 7: PlatformMonitor coalesces refreshes', () => {
  afterEach(() => {
    vi.useRealTimers();
  });

  it('debounces bursts of WebSocket events into one refresh', async () => {
    vi.useFakeTimers();
    const fetchImpl = vi.fn().mockImplementation(() => Promise.resolve(jsonResponse([])));
    const client = newClient(fetchImpl);
    const monitor = client.createMonitor({ eventDebounceMs: 100 });
    monitor.start();
    await vi.runOnlyPendingTimersAsync();
    await monitor.refresh();
    fetchImpl.mockClear();

    for (let i = 0; i < 25; i++) {
      client['handleEvent']({ type: 'job.completed', timestamp: '' });
    }
    expect(fetchImpl).not.toHaveBeenCalled();
    await vi.advanceTimersByTimeAsync(150);
    await monitor.refresh(); // wait for the debounced refresh (and this one) to settle
    // one debounced refresh + the explicit refresh above = 2 x 10 requests
    expect(fetchImpl).toHaveBeenCalledTimes(20);
    monitor.destroy();
  });

  it('never runs overlapping refreshes and coalesces concurrent calls into one follow-up', async () => {
    const pending: Array<() => void> = [];
    const fetchImpl = vi.fn().mockImplementation(
      () => new Promise((resolve) => pending.push(() => resolve(jsonResponse([]))))
    );
    const monitor = newClient(fetchImpl).createMonitor();

    const a = monitor.refresh();
    const b = monitor.refresh();
    const c = monitor.refresh();
    expect(fetchImpl).toHaveBeenCalledTimes(10);

    pending.splice(0).forEach((r) => r());
    await tick();
    await tick();
    // exactly one follow-up refresh for b and c
    expect(fetchImpl).toHaveBeenCalledTimes(20);
    pending.splice(0).forEach((r) => r());
    await Promise.all([a, b, c]);
    expect(fetchImpl).toHaveBeenCalledTimes(20);
    expect(monitor.getSnapshot().loading).toBe(false);
  });
});

describe('Bug 8: generateObject forwards tools and max_steps', () => {
  it('sends tools, tool_choice and max_steps', async () => {
    const fetchImpl = vi.fn().mockResolvedValueOnce(jsonResponse({ text: '{}', output: { a: 1 } }));
    const client = newClient(fetchImpl);
    await client.ai.generateObject({
      prompt: 'x',
      schema: { type: 'object' },
      tools: ['search'],
      tool_choice: { type: 'auto' },
      max_steps: 4,
    });
    const body = JSON.parse(fetchImpl.mock.calls[0][1].body);
    expect(body.tools).toEqual(['search']);
    expect(body.tool_choice).toEqual({ type: 'auto' });
    expect(body.max_steps).toBe(4);
    expect(body.output.kind).toBe('object');
  });
});

describe('Bug 9: GoFlowError', () => {
  it('carries status, code and body from JSON errors', async () => {
    const fetchImpl = vi.fn().mockResolvedValueOnce({
      ok: false,
      status: 409,
      statusText: 'Conflict',
      text: () => Promise.resolve(JSON.stringify({ error: 'already exists', code: 'conflict' })),
    });
    const err = await newClient(fetchImpl).agent('a').status().catch((e) => e);
    expect(err).toBeInstanceOf(GoFlowError);
    expect(err).toBeInstanceOf(Error);
    expect(isGoFlowError(err)).toBe(true);
    expect(err.name).toBe('GoFlowError');
    expect(err.status).toBe(409);
    expect(err.code).toBe('conflict');
    expect(err.message).toBe('already exists');
    expect(err.body).toEqual({ error: 'already exists', code: 'conflict' });
  });

  it('uses the text body for plain-text errors (e.g. the webhook route)', async () => {
    const fetchImpl = vi.fn().mockResolvedValueOnce(textResponse('webhook not found\n', 404));
    const err = await newClient(fetchImpl).triggerWorkflowWebhook('tok', {}).catch((e) => e);
    expect(err).toBeInstanceOf(GoFlowError);
    expect(err.status).toBe(404);
    expect(err.message).toBe('webhook not found');
    expect(err.body).toBe('webhook not found\n');
  });

  it('falls back to HTTP <status> for empty bodies', async () => {
    const fetchImpl = vi.fn().mockResolvedValueOnce(textResponse('', 502));
    const err = await newClient(fetchImpl).queue.stats().catch((e) => e);
    expect(err.status).toBe(502);
    expect(err.message).toBe('HTTP 502');
  });

  it('is thrown for failed stream requests and in-stream error events', async () => {
    const fetchImpl = vi
      .fn()
      .mockResolvedValueOnce({
        ok: false,
        status: 401,
        text: () => Promise.resolve('{"error":"unauthorized"}'),
      })
      .mockResolvedValueOnce({
        ok: true,
        status: 200,
        body: new ReadableStream({
          start(c) {
            c.enqueue(encoder.encode(sse([{ type: 'error', error: 'model exploded' }])));
            c.close();
          },
        }),
      })
      .mockResolvedValueOnce({
        ok: false,
        status: 404,
        text: () => Promise.resolve('{"error":"no such run"}'),
      });
    const client = newClient(fetchImpl);

    const e1 = await client.agent('a').runStream('t').next().catch((e) => e);
    expect(e1).toBeInstanceOf(GoFlowError);
    expect(e1.status).toBe(401);
    expect(e1.message).toBe('unauthorized');

    const e2 = await client.ai.streamText({ prompt: 'x' }).next().catch((e) => e);
    expect(e2).toBeInstanceOf(GoFlowError);
    expect(e2.code).toBe('stream_error');
    expect(e2.message).toBe('model exploded');

    const e3 = await client.workflow('w').stream().next().catch((e) => e);
    expect(e3).toBeInstanceOf(GoFlowError);
    expect(e3.status).toBe(404);
  });

  it('reaches ChatSession onError as a GoFlowError', async () => {
    const fetchImpl = vi.fn().mockResolvedValueOnce(textResponse('{"error":"rate limited"}', 429));
    const onError = vi.fn();
    const chat = newClient(fetchImpl).createChat({ onError });
    await chat.send('hi');
    expect(chat.getSnapshot().status).toBe('error');
    expect(chat.getSnapshot().error).toBe('rate limited');
    expect(onError.mock.calls[0][0]).toBeInstanceOf(GoFlowError);
    expect(onError.mock.calls[0][0].status).toBe(429);
  });
});

describe('Bug 10: triggerWorkflowWebhook returns { ok }', () => {
  it('resolves to the server body', async () => {
    const fetchImpl = vi.fn().mockResolvedValueOnce(jsonResponse({ ok: true }));
    const res = await newClient(fetchImpl).triggerWorkflowWebhook('tok', { a: 1 });
    expect(res.ok).toBe(true);
    expect(fetchImpl.mock.calls[0][0]).toBe('http://localhost:8080/.well-known/workflow/v1/webhook/tok');
  });
});

describe('Bug 11: detach environment', () => {
  it('omits environment when undefined and sends it when given', async () => {
    const fetchImpl = vi.fn().mockImplementation(() => Promise.resolve(jsonResponse({ status: 'detached' })));
    const client = newClient(fetchImpl);
    await client.connectors.detach('github/acme', 'proj-1');
    const url1 = new URL(fetchImpl.mock.calls[0][0]);
    expect(url1.searchParams.has('environment')).toBe(false);
    expect(url1.searchParams.get('connector')).toBe('github/acme');
    expect(url1.searchParams.get('project_id')).toBe('proj-1');

    await client.connectors.detach('github/acme', 'proj-1', 'staging');
    expect(new URL(fetchImpl.mock.calls[1][0]).searchParams.get('environment')).toBe('staging');
  });
});

describe('Bug 12: enqueue delay', () => {
  it('sends delay (ms) as delay_ms', async () => {
    const fetchImpl = vi.fn().mockResolvedValueOnce(jsonResponse({ id: 'j1', status: 'pending' }));
    await newClient(fetchImpl).queue.enqueue('email', { to: 'x' }, { delay: 5000, priority: 2 });
    const body = JSON.parse(fetchImpl.mock.calls[0][1].body);
    expect(body).toEqual({ name: 'email', data: { to: 'x' }, priority: 2, delay_ms: 5000 });
    expect(body).not.toHaveProperty('delay');
  });
});

describe('Bug 13: connector ref and unfiltered listings', () => {
  it('lists installations and links without a connector filter', async () => {
    const fetchImpl = vi.fn().mockImplementation(() => Promise.resolve(jsonResponse([])));
    const client = newClient(fetchImpl);
    await client.connectors.listInstallations();
    await client.connectors.listLinks();
    await client.connectors.listLinks('github/acme');
    expect(fetchImpl.mock.calls[0][0]).toBe('http://localhost:8080/api/connect/installations');
    expect(fetchImpl.mock.calls[1][0]).toBe('http://localhost:8080/api/connect/links');
    expect(fetchImpl.mock.calls[2][0]).toBe('http://localhost:8080/api/connect/links?connector=github%2Facme');
  });

  it('exposes ref on Connector', async () => {
    const fetchImpl = vi
      .fn()
      .mockResolvedValueOnce(jsonResponse([{ id: 'c1', ref: 'github/acme', name: 'acme', provider: 'github' }]));
    const [conn] = await newClient(fetchImpl).connectors.list();
    const ref: string = conn.ref;
    expect(ref).toBe('github/acme');
  });
});

describe('UI classes are shared between entries (source)', () => {
  it('index re-exports the same ChatSession/PlatformMonitor as ui', async () => {
    const ui = await import('../ui');
    expect(ui.ChatSession).toBe(ChatSession);
    expect(ui.PlatformMonitor).toBe(PlatformMonitor);
  });
});

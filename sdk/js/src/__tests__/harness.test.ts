import { describe, expect, it, vi } from 'vitest';
import {
  GoFlowClient,
  HarnessRPCClient,
  type HarnessEvent,
  type HarnessLineTransport,
} from '../index';

describe('HarnessController (HTTP + SSE)', () => {
  it('calls all session endpoints and streams SSE events', async () => {
    const calls: Array<{ url: string; method: string; body?: string }> = [];

    const mockFetch = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const url = String(input);
      const method = init?.method ?? 'GET';
      const body = typeof init?.body === 'string' ? init.body : undefined;
      calls.push({ url, method, body });

      if (url.endsWith('/api/harness/sessions') && method === 'POST') {
        return new Response(
          JSON.stringify({
            session_id: 'sess-1',
            work_dir: '/repo',
            model: 'anthropic/claude-opus-5-5',
            profile: 'safe',
            leaf_id: 'e1',
            entries: 0,
            active_messages: 0,
            context_tokens: 0,
            total_usage: { input_tokens: 0, output_tokens: 0, total_tokens: 0 },
            running: false,
            queued_steers: 0,
            tools: ['read', 'write', 'edit', 'bash'],
            extensions: [],
          }),
          { status: 201, headers: { 'Content-Type': 'application/json' } }
        );
      }

      if (url.endsWith('/api/harness/sessions/sess-1/prompt')) {
        return new Response(
          JSON.stringify({
            text: 'done',
            model: 'anthropic/claude-opus-5-5',
            leaf_id: 'e2',
            steps: 1,
            tool_calls: 0,
            usage: { input_tokens: 10, output_tokens: 4, total_tokens: 14 },
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } }
        );
      }

      if (url.endsWith('/api/harness/sessions/sess-1/model')) {
        return new Response(JSON.stringify({ model: 'openai/gpt-6.2-sol' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }

      if (url.endsWith('/api/harness/sessions/sess-1/tree')) {
        return new Response(
          JSON.stringify({
            session_id: 'sess-1',
            leaf_id: 'e2',
            entries: [{ id: 'e1', kind: 'message', timestamp: '2026-12-11T00:00:00Z' }],
            rendered: '* e1',
          }),
          { status: 200, headers: { 'Content-Type': 'application/json' } }
        );
      }

      if (url.endsWith('/api/harness/sessions/sess-1/branch')) {
        return new Response(JSON.stringify({ leaf_id: 'e1' }), {
          status: 200,
          headers: { 'Content-Type': 'application/json' },
        });
      }

      if (url.endsWith('/api/harness/sessions/sess-1/events')) {
        const encoder = new TextEncoder();
        const stream = new ReadableStream({
          start(controller) {
            controller.enqueue(
              encoder.encode(
                'data: {"kind":"text_delta","timestamp":"2026-12-11T00:00:00Z","text":"hello "}\n\n'
              )
            );
            controller.enqueue(
              encoder.encode(
                'data: {"kind":"turn_end","timestamp":"2026-12-11T00:00:01Z","text":"hello world"}\n\n'
              )
            );
            controller.close();
          },
        });
        return new Response(stream, {
          status: 200,
          headers: { 'Content-Type': 'text/event-stream' },
        });
      }

      return new Response(JSON.stringify({ ok: true }), {
        status: 200,
        headers: { 'Content-Type': 'application/json' },
      });
    });

    const client = new GoFlowClient({
      baseUrl: 'http://localhost:8080',
      autoConnect: false,
      fetch: mockFetch as unknown as typeof fetch,
    });

    const sess = await client.harness.createSession({ profile: 'safe' });
    expect(sess.session_id).toBe('sess-1');
    expect(sess.tools).toContain('edit');

    const res = await client.harness.prompt('sess-1', 'fix test');
    expect(res.text).toBe('done');

    const swapped = await client.harness.setModel('sess-1', 'openai/gpt-6.2-sol');
    expect(swapped.model).toBe('openai/gpt-6.2-sol');

    const tree = await client.harness.getTree('sess-1');
    expect(tree.leaf_id).toBe('e2');

    const branched = await client.harness.branch('sess-1', 'e1');
    expect(branched.leaf_id).toBe('e1');

    const received: HarnessEvent[] = [];
    for await (const ev of client.harness.streamEvents('sess-1')) {
      received.push(ev);
    }
    expect(received.map((e) => e.kind)).toEqual(['text_delta', 'turn_end']);
    expect(received[0].text).toBe('hello ');
    expect(calls.length).toBeGreaterThanOrEqual(6);
  });
});

describe('HarnessRPCClient (JSON-RPC 2.0)', () => {
  it('handles concurrent calls, event notifications, and RPC errors', async () => {
    const handlers = new Set<(line: string) => void>();
    const emit = (obj: unknown) => {
      const line = JSON.stringify(obj);
      for (const h of handlers) h(line);
    };

    const transport: HarnessLineTransport = {
      send(line: string) {
        const req = JSON.parse(line) as { id: number; method: string; params?: Record<string, unknown> };
        if (req.method === 'prompt') {
          emit({
            jsonrpc: '2.0',
            method: 'event',
            params: { kind: 'text_delta', timestamp: '2026-12-11T00:00:00Z', text: 'streamed' },
          });
          emit({
            jsonrpc: '2.0',
            id: req.id,
            result: {
              text: 'streamed',
              model: 'mock/v1',
              leaf_id: 'n1',
              steps: 1,
              tool_calls: 0,
              usage: { input_tokens: 1, output_tokens: 1, total_tokens: 2 },
            },
          });
        } else if (req.method === 'steer') {
          emit({ jsonrpc: '2.0', id: req.id, result: { queued: true } });
        } else if (req.method === 'branch') {
          emit({ jsonrpc: '2.0', id: req.id, error: { code: -32000, message: 'entry not found' } });
        }
      },
      onLine(cb) {
        handlers.add(cb);
        return () => handlers.delete(cb);
      },
    };

    const rpc = new HarnessRPCClient(transport);
    const events: HarnessEvent[] = [];
    rpc.onEvent((ev) => events.push(ev));

    const [promptRes, steerRes] = await Promise.all([
      rpc.prompt('hello'),
      rpc.steer('keep it short'),
    ]);

    expect(promptRes.text).toBe('streamed');
    expect(steerRes.queued).toBe(true);
    expect(events).toHaveLength(1);
    expect(events[0].kind).toBe('text_delta');

    await expect(rpc.branch('missing')).rejects.toThrow('entry not found');
    rpc.close();
  });
});

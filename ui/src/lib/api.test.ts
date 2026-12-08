import { afterEach, describe, expect, it, vi } from 'vitest';
import { api, ApiError, errorMessage, isUnavailable, listOf, withQuery } from './api';

afterEach(() => vi.unstubAllGlobals());

describe('api', () => {
  it('builds query strings without empty values', () => {
    expect(withQuery('/api/traces', { kind: 'job', q: '', limit: 5, x: undefined })).toBe('/api/traces?kind=job&limit=5');
  });

  it('reads list envelopes and bare arrays', () => {
    expect(listOf([1, 2], 'x')).toEqual([1, 2]);
    expect(listOf({ traces: [1] }, 'traces')).toEqual([1]);
    expect(listOf(null, 'traces')).toEqual([]);
  });

  it('tells a missing route from a missing resource', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response('404 page not found\n', { status: 404, headers: { 'Content-Type': 'text/plain' } })));
    const e1 = await api.get('/api/traces').catch((e) => e as ApiError);
    expect(e1).toBeInstanceOf(ApiError);
    expect((e1 as ApiError).notMounted).toBe(true);
    expect(isUnavailable(e1)).toBe(true);

    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'trace not found' }), { status: 404, headers: { 'Content-Type': 'application/json' } })));
    const e2 = (await api.get('/api/traces/x').catch((e) => e)) as ApiError;
    expect(e2.notFound).toBe(true);
    expect(e2.notMounted).toBe(false);
    expect(e2.message).toBe('trace not found');
    expect(errorMessage(e2)).toBe('trace not found.');
  });

  it('treats 501 as not available and network failures as unreachable', async () => {
    vi.stubGlobal('fetch', vi.fn(async () => new Response(JSON.stringify({ error: 'code mode is not enabled' }), { status: 501, headers: { 'Content-Type': 'application/json' } })));
    expect(isUnavailable(await api.post('/api/tools/run').catch((e) => e))).toBe(true);
    vi.stubGlobal('fetch', vi.fn(async () => Promise.reject(new TypeError('Failed to fetch'))));
    const e = (await api.get('/health').catch((x) => x)) as ApiError;
    expect(e.network).toBe(true);
    expect(errorMessage(e)).toMatch(/didn't answer/);
  });

  it('sends JSON bodies with the session cookie', async () => {
    const fn = vi.fn(async () => new Response('{"ok":true}', { status: 200, headers: { 'Content-Type': 'application/json' } }));
    vi.stubGlobal('fetch', fn);
    await api.post('/api/x', { a: 1 });
    const [, init] = fn.mock.calls[0] as unknown as [string, RequestInit];
    expect(init.credentials).toBe('same-origin');
    expect(init.body).toBe('{"a":1}');
    // Console traffic is marked so the server skips tracing its reads.
    expect((init.headers as Record<string, string>)['X-GoFlow-Client']).toBe('console');
  });
});

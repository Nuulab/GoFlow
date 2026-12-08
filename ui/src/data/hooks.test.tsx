import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { renderHook, waitFor } from '@testing-library/react';
import type { ReactNode } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { isUnavailable } from '@/lib/api';
import { installFetch } from '@/test/mock-fetch';
import { useApprovals, useMissions } from './factory';
import { useDLQ, useQueueStats, useWorkflows } from './ops';
import { useTrace, useTraces } from './traces';

function wrapper() {
  const qc = new QueryClient({ defaultOptions: { queries: { retry: false } } });
  return ({ children }: { children: ReactNode }) => <QueryClientProvider client={qc}>{children}</QueryClientProvider>;
}

afterEach(() => vi.unstubAllGlobals());

describe('data hooks', () => {
  it('lists traces with filters in the query string', async () => {
    const { calls } = installFetch();
    const { result } = renderHook(() => useTraces({ status: 'error', kind: 'job', attr: 'job.id:1', window: 'all' }, { live: false }), { wrapper: wrapper() });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data!.every((t) => t.errors > 0)).toBe(true);
    const call = calls.find((c) => c.startsWith('GET /api/traces?'))!;
    expect(call).toContain('status=error');
    expect(call).toContain('kind=job');
    expect(call).toContain('attr=job.id%3A1');
    expect(call).not.toContain('since=');
  });

  it('sends since for a time window', async () => {
    const { calls } = installFetch();
    const { result } = renderHook(() => useTraces({ window: '1h' }, { live: false }), { wrapper: wrapper() });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(calls.find((c) => c.startsWith('GET /api/traces?'))).toContain('since=');
  });

  it('reports a missing traces API as unavailable, not as an error', async () => {
    installFetch({ tracesMounted: false });
    const { result } = renderHook(() => useTraces({}, { live: false }), { wrapper: wrapper() });
    await waitFor(() => expect(result.current.isError).toBe(true));
    expect(isUnavailable(result.current.error)).toBe(true);
  });

  it('loads one trace by id', async () => {
    const { world } = installFetch();
    const id = [...world.traces.keys()][0]!;
    const { result } = renderHook(() => useTrace(id), { wrapper: wrapper() });
    await waitFor(() => expect(result.current.isSuccess).toBe(true));
    expect(result.current.data!.spans.length).toBeGreaterThan(3);
  });

  it('reads ops envelopes: stats, DLQ and workflows', async () => {
    installFetch();
    const w = wrapper();
    const stats = renderHook(() => useQueueStats(), { wrapper: w });
    const dlq = renderHook(() => useDLQ(), { wrapper: w });
    const wf = renderHook(() => useWorkflows(), { wrapper: w });
    await waitFor(() => expect(stats.result.current.isSuccess && dlq.result.current.isSuccess && wf.result.current.isSuccess).toBe(true));
    expect(stats.result.current.data!.dlq_size).toBe(1);
    expect(dlq.result.current.data).toHaveLength(1);
    expect(wf.result.current.data!.length).toBeGreaterThan(2);
  });

  it('reads factory approvals and missions, and flags an unmounted factory', async () => {
    installFetch();
    const w = wrapper();
    const a = renderHook(() => useApprovals('pending'), { wrapper: w });
    const m = renderHook(() => useMissions(), { wrapper: w });
    await waitFor(() => expect(a.result.current.isSuccess && m.result.current.isSuccess).toBe(true));
    expect(a.result.current.data!.every((x) => x.status === 'pending')).toBe(true);
    expect(m.result.current.data!.length).toBe(5);

    installFetch({ factoryMounted: false });
    const off = renderHook(() => useMissions(), { wrapper: wrapper() });
    await waitFor(() => expect(off.result.current.isError).toBe(true));
    expect(isUnavailable(off.result.current.error)).toBe(true);
  });
});

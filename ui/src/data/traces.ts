import { keepPreviousData, useInfiniteQuery, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { api, listOf } from '@/lib/api';
import { sinceFromWindow } from '@/lib/format';
import { recordAttr, type RecordKind } from '@/lib/links';
import { useEventSource, type StreamState } from '@/lib/sse';
import { mergeSpans } from '@/lib/trace-tree';
import type { SpanData, TraceDetail, TraceSummary } from '@/types/api';
import { qk } from './keys';
import { streamUrls } from './ops';

export interface TraceFilters {
  kind?: string;
  status?: string;
  q?: string;
  attr?: string;
  window?: string;
  /** Go durations ("250ms", "2.5s") bounding the trace duration. */
  minDuration?: string;
  maxDuration?: string;
  limit?: number;
}

function listParams(f: TraceFilters) {
  return {
    kind: f.kind || undefined,
    status: f.status || undefined,
    q: f.q || undefined,
    attr: f.attr || undefined,
    window: f.window ?? '1h',
    min_duration: f.minDuration || undefined,
    max_duration: f.maxDuration || undefined,
    limit: f.limit ?? 200,
  };
}

interface TracePage {
  traces: TraceSummary[];
  next?: string;
}

async function fetchPage(params: ReturnType<typeof listParams>, before: string | undefined, signal: AbortSignal): Promise<TracePage> {
  const { window, ...rest } = params;
  const body = await api.get<unknown>('/api/traces', { ...rest, since: sinceFromWindow(window), before }, signal);
  const next = body && typeof body === 'object' && !Array.isArray(body) ? (body as { next?: string }).next : undefined;
  return { traces: listOf<TraceSummary>(body, 'traces'), next: next || undefined };
}

/** One page of traces (the overview and compact lists). */
export function useTraces(f: TraceFilters, opts: { live?: boolean } = {}) {
  const params = listParams(f);
  return useQuery({
    queryKey: qk.traces(params),
    queryFn: async ({ signal }) => (await fetchPage(params, undefined, signal)).traces,
    refetchInterval: opts.live === false ? false : 5_000,
    placeholderData: keepPreviousData,
    retry: 0,
  });
}

/**
 * Paged traces, newest first. "Load older" follows the server's `next`
 * cursor. While live, the first page refreshes every 5 seconds; older pages
 * stay as loaded.
 */
export function useTracePages(f: TraceFilters, opts: { live?: boolean } = {}) {
  const params = listParams(f);
  return useInfiniteQuery({
    queryKey: [...qk.traces(params), 'pages'],
    queryFn: ({ pageParam, signal }) => fetchPage(params, pageParam, signal),
    initialPageParam: undefined as string | undefined,
    getNextPageParam: (last) => last.next,
    refetchInterval: opts.live === false ? false : 5_000,
    placeholderData: keepPreviousData,
    retry: 0,
  });
}

export function useTrace(id: string, opts: { enabled?: boolean; refetchInterval?: number | false } = {}) {
  return useQuery({
    queryKey: qk.trace(id),
    queryFn: ({ signal }) => api.get<TraceDetail>(`/api/traces/${encodeURIComponent(id)}`, undefined, signal),
    enabled: opts.enabled ?? !!id,
    refetchInterval: opts.refetchInterval,
    retry: 0,
  });
}

/** Streams span updates of one trace into the query cache. */
export function useTraceStream(id: string, enabled: boolean): StreamState {
  const qc = useQueryClient();
  const onMessage = useCallback(
    (span: SpanData) => {
      if (!span || span.trace_id !== id) return;
      qc.setQueryData<TraceDetail>(qk.trace(id), (prev) => (prev ? { ...prev, spans: mergeSpans(prev.spans ?? [], [span]) } : { trace_id: id, spans: [span] }));
    },
    [qc, id],
  );
  return useEventSource<SpanData>({ url: streamUrls.traces(id), onMessage, enabled });
}

/** Every trace that mentions a record (a job, a workflow run, an agent or a mission), newest first. */
export function useTraceFor(kind: RecordKind, id: string | undefined, opts: { live?: boolean; limit?: number } = {}) {
  return useQuery({
    queryKey: ['traces', 'for', kind, id, opts.limit ?? 20],
    queryFn: async ({ signal }) => listOf<TraceSummary>(await api.get('/api/traces', { attr: recordAttr(kind, id!), limit: opts.limit ?? 20 }, signal), 'traces'),
    enabled: !!id,
    retry: 0,
    staleTime: 5_000,
    refetchInterval: opts.live ? 5_000 : false,
  });
}

export interface SpanSearch {
  kind?: string;
  status?: string;
  q?: string;
  attr?: string | string[];
  window?: string;
  limit?: number;
}

/** Spans across every trace (GET /api/traces/spans): recent model calls, every run of an agent. */
export function useSpanSearch(s: SpanSearch, opts: { enabled?: boolean; live?: boolean } = {}) {
  const params = { kind: s.kind, status: s.status, q: s.q, attr: s.attr, since: s.window ? sinceFromWindow(s.window) : undefined, limit: s.limit ?? 50 };
  return useQuery({
    queryKey: ['traces', 'spans', { ...params, since: s.window }],
    queryFn: async ({ signal }) => listOf<SpanData>(await api.get('/api/traces/spans', params, signal), 'spans'),
    enabled: opts.enabled ?? true,
    refetchInterval: opts.live === false ? false : 10_000,
    placeholderData: keepPreviousData,
    retry: 0,
  });
}

/** Downloads a trace as GoFlow span JSON or as an OTLP/JSON export request. */
export async function downloadTrace(id: string, format: 'json' | 'otlp'): Promise<void> {
  const body = await api.get<unknown>(`/api/traces/${encodeURIComponent(id)}`, format === 'otlp' ? { format: 'otlp' } : undefined);
  const blob = new Blob([JSON.stringify(body, null, 2)], { type: 'application/json' });
  const url = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = url;
  a.download = `trace-${id}${format === 'otlp' ? '.otlp' : ''}.json`;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

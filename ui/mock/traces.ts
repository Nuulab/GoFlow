// The trace API over the mock world, with the semantics of pkg/trace
// (MemoryStore.SearchPage, SearchSpans, EncodeOTLP), for `npm run dev:mock`
// and the DOM tests.
import type { SpanData } from '../src/types/api';
import { summarize, type World } from './fixtures';

const goDur = (s: string | null): number | undefined => {
  if (!s) return undefined;
  const m = /^([\d.]+)(ms|s|m|h)$/.exec(s.trim());
  if (!m) return undefined;
  return Number(m[1]) * { ms: 1, s: 1000, m: 60_000, h: 3_600_000 }[m[2] as 'ms' | 's' | 'm' | 'h'];
};

const attrMatch = (s: SpanData, attrs: string[]) =>
  attrs.every((a) => {
    const i = a.indexOf(':');
    const k = a.slice(0, i);
    const v = a.slice(i + 1).toLowerCase();
    return String(s.attrs?.[k] ?? '').toLowerCase() === v;
  });

const textMatch = (s: SpanData, q: string) => `${s.name} ${s.error ?? ''} ${JSON.stringify(s.attrs ?? {})}`.toLowerCase().includes(q);

export function listTraces(world: World, p: URLSearchParams) {
  const kind = p.get('kind');
  const status = p.get('status');
  const q = (p.get('q') ?? '').toLowerCase();
  const since = p.get('since');
  const until = p.get('until');
  const attrs = p.getAll('attr');
  const min = goDur(p.get('min_duration'));
  const max = goDur(p.get('max_duration'));
  const before = p.get('before');
  const limit = Number(p.get('limit') ?? 100) || 100;
  let all = [...world.traces.values()].map((s) => ({ spans: s, sum: summarize(s) })).sort((a, b) => Date.parse(b.sum.root.start) - Date.parse(a.sum.root.start));
  if (before) {
    const i = all.findIndex((x) => x.sum.trace_id === before);
    all = i < 0 ? [] : all.slice(i + 1);
  }
  const out = all.filter(({ spans, sum }) => {
    if (kind && sum.root.kind !== kind) return false;
    if (status === 'error' && !sum.errors) return false;
    if (status && status !== 'error' && sum.root.status !== status) return false;
    if (since && Date.parse(sum.root.start) < Date.parse(since)) return false;
    if (until && Date.parse(sum.root.start) >= Date.parse(until)) return false;
    if (min !== undefined && sum.duration_ms < min) return false;
    if (max !== undefined && sum.duration_ms >= max) return false;
    if (attrs.length && !attrs.every((a) => spans.some((s) => attrMatch(s, [a])))) return false;
    if (q && !sum.trace_id.includes(q) && !spans.some((s) => textMatch(s, q))) return false;
    return true;
  });
  const page = out.slice(0, limit).map((x) => x.sum);
  return { traces: page, ...(out.length > limit ? { next: page[page.length - 1]!.trace_id } : {}) };
}

export function searchSpans(world: World, p: URLSearchParams): SpanData[] {
  const kind = p.get('kind');
  const status = p.get('status');
  const q = (p.get('q') ?? '').toLowerCase();
  const since = p.get('since');
  const attrs = p.getAll('attr');
  const limit = Number(p.get('limit') ?? 100) || 100;
  return [...world.traces.values()]
    .flat()
    .filter((s) => (!kind || s.kind === kind) && (!status || s.status === status) && (!since || Date.parse(s.start) >= Date.parse(since)) && attrMatch(s, attrs) && (!q || textMatch(s, q)))
    .sort((a, b) => Date.parse(b.start) - Date.parse(a.start))
    .slice(0, limit);
}

/** A minimal OTLP/JSON ExportTraceServiceRequest, as GET /api/traces/{id}?format=otlp returns. */
export function toOtlp(spans: SpanData[]) {
  const ns = (t?: string) => (t ? `${Date.parse(t)}000000` : undefined);
  return {
    resourceSpans: [
      {
        resource: { attributes: [{ key: 'service.name', value: { stringValue: 'goflow' } }] },
        scopeSpans: [
          {
            scope: { name: 'github.com/nuulab/goflow/pkg/trace' },
            spans: spans.map((s) => ({
              traceId: s.trace_id,
              spanId: s.span_id,
              ...(s.parent_id ? { parentSpanId: s.parent_id } : {}),
              name: s.name,
              startTimeUnixNano: ns(s.start),
              endTimeUnixNano: ns(s.end),
              attributes: Object.entries(s.attrs ?? {}).map(([key, v]) => ({ key, value: { stringValue: typeof v === 'string' ? v : JSON.stringify(v) } })),
              status: { code: s.status === 'error' ? 2 : s.status === 'ok' ? 1 : 0, ...(s.error ? { message: s.error } : {}) },
            })),
          },
        ],
      },
    ],
  };
}

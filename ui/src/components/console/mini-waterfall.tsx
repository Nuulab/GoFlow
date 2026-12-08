// A compact, read-only waterfall for record pages (a job, a run, an agent
// run, a mission). Bars are positioned in percent, so it fits any width
// without horizontal scroll. Each row links to the span in the full trace.
import { Link } from 'react-router';
import { KindIcon, kindLabel } from '@/components/console/kinds';
import { StatusIcon } from '@/components/console/status';
import { cn } from '@/lib/cn';
import { duration } from '@/lib/format';
import { traceLink } from '@/lib/links';
import { buildRows, traceBounds, type SpanRow } from '@/lib/trace-tree';
import { statusOf, toneFill } from '@/status/status-map';
import type { SpanData } from '@/types/api';

/** The spans of the subtree under `rootId` (itself included). */
export function subtree(spans: SpanData[], rootId: string): SpanData[] {
  const kids = new Map<string, SpanData[]>();
  for (const s of spans) {
    if (!s.parent_id) continue;
    const l = kids.get(s.parent_id) ?? [];
    l.push(s);
    kids.set(s.parent_id, l);
  }
  const out: SpanData[] = [];
  const seen = new Set<string>();
  const walk = (s: SpanData) => {
    if (seen.has(s.span_id)) return;
    seen.add(s.span_id);
    out.push(s);
    (kids.get(s.span_id) ?? []).forEach(walk);
  };
  const root = spans.find((s) => s.span_id === rootId);
  if (root) walk({ ...root, parent_id: undefined });
  return out;
}

/** Rows to show: shallow spans first, errors always, up to `max`. */
export function pickRows(rows: SpanRow[], max: number, maxDepth: number): SpanRow[] {
  const keep = new Set<string>();
  const byId = new Map(rows.map((r) => [r.span.span_id, r]));
  const add = (r: SpanRow) => {
    keep.add(r.span.span_id);
    r.path.forEach((id) => byId.has(id) && keep.add(id));
  };
  // Errors and their ancestors, so a failure is never hidden by the limits.
  rows.filter((r) => r.span.status === 'error').forEach(add);
  for (const r of rows) {
    if (keep.size >= max) break;
    if (r.depth <= maxDepth) add(r);
  }
  return rows.filter((r) => keep.has(r.span.span_id)).slice(0, Math.max(max, keep.size));
}

export function MiniWaterfall({
  spans,
  traceId,
  max = 14,
  maxDepth = 3,
  now = Date.now(),
  label,
  className,
}: {
  spans: SpanData[];
  traceId: string;
  max?: number;
  maxDepth?: number;
  now?: number;
  label: string;
  className?: string;
}) {
  if (!spans.length) return <p className="text-sm text-muted-foreground">No spans recorded yet.</p>;
  const all = buildRows(spans, new Set(), now);
  const rows = pickRows(all, max, maxDepth);
  const bounds = traceBounds(spans, now);
  const span = Math.max(1, bounds.durationMs);
  const pct = (ms: number) => Math.min(100, Math.max(0, ((ms - bounds.startMs) / span) * 100));
  const hidden = all.length - rows.length;
  return (
    <div className={cn('flex flex-col gap-1', className)} data-gf="mini-waterfall">
      <ol aria-label={label} className="flex flex-col">
        {rows.map((r) => {
          const s = statusOf('span', r.span.status);
          const left = pct(r.startMs);
          const width = Math.max(0.6, pct(r.endMs) - left);
          const d = duration(r.endMs - r.startMs);
          return (
            <li key={r.span.span_id}>
              <Link
                to={traceLink(traceId, r.span.span_id)}
                aria-label={`${r.span.name}, ${kindLabel(r.span.kind)}, ${s.label}${r.open ? ', still running' : ''}, ${d ?? 'unknown duration'}`}
                className="grid h-7 grid-cols-[minmax(0,2fr)_minmax(0,3fr)_64px] items-center gap-2 rounded-sm px-1 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)_72px]"
              >
                <span className="flex min-w-0 items-center gap-1.5" style={{ paddingLeft: Math.min(r.depth, 6) * 12 }}>
                  <KindIcon kind={r.span.kind} className="size-3.5 shrink-0" />
                  <span className={cn('truncate text-xs', r.depth === 0 && 'font-medium', r.span.status === 'error' && 'text-danger-text')}>{r.span.name}</span>
                </span>
                <span className="relative h-full" aria-hidden>
                  <span className="absolute inset-y-0 left-0 w-px bg-border" />
                  <span
                    className={cn('absolute top-1/2 h-2.5 -translate-y-1/2 rounded-sm', toneFill[s.tone], r.open && 'running-stripe animate-stripe')}
                    style={{ left: `${left}%`, width: `${width}%` }}
                  />
                </span>
                <span className="flex items-center justify-end gap-1 text-xs text-muted-foreground tabular-nums">
                  <StatusIcon glyph={s.glyph} tone={s.tone} size={12} />
                  {d ?? '?'}
                </span>
              </Link>
            </li>
          );
        })}
      </ol>
      {hidden > 0 ? (
        <p className="px-1 text-xs text-muted-foreground">
          {hidden} more span{hidden === 1 ? '' : 's'} in the{' '}
          <Link to={traceLink(traceId)} className="text-primary-text underline-offset-2 hover:underline">
            full trace
          </Link>
          .
        </p>
      ) : null}
    </div>
  );
}

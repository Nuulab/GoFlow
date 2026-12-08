// Turns a flat list of spans into the rows of the waterfall: depth-first,
// children by start time, with collapse and the trace's time bounds.
import type { SpanData } from '@/types/api';
import { parseTime } from './format';

export interface SpanRow {
  span: SpanData;
  depth: number;
  childCount: number;
  /** Ids of every ancestor, root first. */
  path: string[];
  /** Start and end in ms since epoch; open spans end at `now`. */
  startMs: number;
  endMs: number;
  open: boolean;
  /** Errors anywhere under this span (itself included). */
  errorsBelow: number;
}

export interface TraceBounds {
  startMs: number;
  endMs: number;
  durationMs: number;
}

export function spanStartMs(s: SpanData): number {
  return parseTime(s.start)?.getTime() ?? 0;
}

export function spanEndMs(s: SpanData, now: number): number {
  const end = parseTime(s.end ?? null)?.getTime();
  if (end) return end;
  if (s.status !== 'running' && s.duration_ms !== undefined) return spanStartMs(s) + s.duration_ms;
  return Math.max(now, spanStartMs(s));
}

export function isOpen(s: SpanData): boolean {
  return s.status === 'running' && !parseTime(s.end ?? null);
}

/** Merges span updates by span_id; the newest version of a span wins (an end over a start). */
export function mergeSpans(current: SpanData[], incoming: SpanData[]): SpanData[] {
  if (!incoming.length) return current;
  const byId = new Map(current.map((s) => [s.span_id, s]));
  for (const s of incoming) {
    const prev = byId.get(s.span_id);
    if (!prev) {
      byId.set(s.span_id, s);
      continue;
    }
    // A finished span never goes back to running because of a late start event.
    if (prev.status !== 'running' && s.status === 'running') continue;
    byId.set(s.span_id, { ...prev, ...s });
  }
  return [...byId.values()];
}

export function buildRows(spans: SpanData[], collapsed: ReadonlySet<string> = new Set(), now = Date.now()): SpanRow[] {
  const ids = new Set(spans.map((s) => s.span_id));
  const children = new Map<string, SpanData[]>();
  const roots: SpanData[] = [];
  for (const s of spans) {
    if (s.parent_id && ids.has(s.parent_id) && s.parent_id !== s.span_id) {
      const list = children.get(s.parent_id) ?? [];
      list.push(s);
      children.set(s.parent_id, list);
    } else {
      roots.push(s);
    }
  }
  const byStart = (a: SpanData, b: SpanData) => spanStartMs(a) - spanStartMs(b) || a.name.localeCompare(b.name);
  roots.sort(byStart);
  children.forEach((l) => l.sort(byStart));

  const errorsBelow = new Map<string, number>();
  const countErrors = (s: SpanData, seen: Set<string>): number => {
    if (seen.has(s.span_id)) return 0;
    seen.add(s.span_id);
    let n = s.status === 'error' ? 1 : 0;
    for (const c of children.get(s.span_id) ?? []) n += countErrors(c, seen);
    errorsBelow.set(s.span_id, n);
    return n;
  };
  const seenErr = new Set<string>();
  roots.forEach((r) => countErrors(r, seenErr));

  const rows: SpanRow[] = [];
  const visited = new Set<string>();
  const walk = (s: SpanData, depth: number, path: string[]) => {
    if (visited.has(s.span_id)) return; // guards against cycles in bad data
    visited.add(s.span_id);
    const kids = children.get(s.span_id) ?? [];
    rows.push({
      span: s,
      depth,
      childCount: kids.length,
      path,
      startMs: spanStartMs(s),
      endMs: spanEndMs(s, now),
      open: isOpen(s),
      errorsBelow: errorsBelow.get(s.span_id) ?? 0,
    });
    if (collapsed.has(s.span_id)) return;
    for (const k of kids) walk(k, depth + 1, [...path, s.span_id]);
  };
  roots.forEach((r) => walk(r, 0, []));
  return rows;
}

export function traceBounds(spans: SpanData[], now = Date.now()): TraceBounds {
  if (!spans.length) return { startMs: now, endMs: now, durationMs: 0 };
  let start = Infinity;
  let end = -Infinity;
  for (const s of spans) {
    const a = spanStartMs(s);
    const b = spanEndMs(s, now);
    if (a && a < start) start = a;
    if (b > end) end = b;
  }
  if (!Number.isFinite(start)) start = now;
  if (!Number.isFinite(end) || end < start) end = start;
  return { startMs: start, endMs: end, durationMs: end - start };
}

/** Picks "nice" tick steps for a duration axis (1, 2, 5 × 10^n ms). */
export function tickStep(durationMs: number, targetTicks = 6): number {
  if (durationMs <= 0) return 1;
  const raw = durationMs / targetTicks;
  const pow = 10 ** Math.floor(Math.log10(raw));
  for (const m of [1, 2, 5, 10]) if (raw <= m * pow) return m * pow;
  return 10 * pow;
}

/** The root span of a trace: no parent in the set, earliest start. */
export function rootSpan(spans: SpanData[]): SpanData | undefined {
  const ids = new Set(spans.map((s) => s.span_id));
  return [...spans].filter((s) => !s.parent_id || !ids.has(s.parent_id)).sort((a, b) => spanStartMs(a) - spanStartMs(b))[0];
}

/** Every span whose subtree is collapsible, for "collapse all". */
export function parentIds(spans: SpanData[]): string[] {
  const parents = new Set<string>();
  const ids = new Set(spans.map((s) => s.span_id));
  for (const s of spans) if (s.parent_id && ids.has(s.parent_id)) parents.add(s.parent_id);
  return [...parents];
}

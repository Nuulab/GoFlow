import { describe, expect, it } from 'vitest';
import { buildTrace, orderTrace } from '../../mock/fixtures';
import type { SpanData } from '@/types/api';
import { buildRows, mergeSpans, parentIds, rootSpan, tickStep, traceBounds } from './trace-tree';

const T0 = Date.parse('2026-12-07T10:00:00Z');

describe('trace tree', () => {
  const spans = orderTrace(T0, { jobId: 'job-1', runId: 'run-1', failTool: true });

  it('orders spans depth first with depths and child counts', () => {
    const rows = buildRows(spans, new Set(), T0 + 10_000);
    expect(rows[0]!.span.kind).toBe('job');
    expect(rows[0]!.depth).toBe(0);
    expect(rows[1]!.span.kind).toBe('workflow');
    // job → workflow → step reserve → agent → iteration 1 → tool
    expect(rows.find((r) => r.span.name === 'inventory.reserve')!.depth).toBe(5);
    expect(rows.map((r) => r.span.span_id)).toHaveLength(spans.length);
    // job, workflow, step, agent, iteration, the failed gateway attempt and the tool
    expect(rows[0]!.errorsBelow).toBe(7);
  });

  it('hides the children of a collapsed span', () => {
    const wf = spans.find((s) => s.kind === 'workflow')!;
    const rows = buildRows(spans, new Set([wf.span_id]));
    expect(rows).toHaveLength(2);
    expect(rows[1]!.childCount).toBeGreaterThan(0);
  });

  it('treats spans whose parent is missing as roots and survives cycles', () => {
    const a: SpanData = { trace_id: 't', span_id: 'a', parent_id: 'b', name: 'a', kind: 'internal', status: 'ok', start: '2026-12-07T10:00:00Z', end: '2026-12-07T10:00:01Z' };
    const b: SpanData = { ...a, span_id: 'b', parent_id: 'a', name: 'b' };
    const orphan: SpanData = { ...a, span_id: 'c', parent_id: 'missing', name: 'orphan' };
    expect(buildRows([orphan]).map((r) => r.span.name)).toEqual(['orphan']);
    expect(() => buildRows([a, b])).not.toThrow();
  });

  it('runs open spans to now and computes bounds', () => {
    const live = buildTrace({ name: 'job', kind: 'job', at: 0, dur: null }, T0);
    const b = traceBounds(live, T0 + 5000);
    expect(b.durationMs).toBe(5000);
    expect(buildRows(live, new Set(), T0 + 5000)[0]!.open).toBe(true);
    expect(traceBounds([], 123).durationMs).toBe(0);
  });

  it('merges live updates without un-finishing a span', () => {
    const live = buildTrace({ name: 'job', kind: 'job', at: 0, dur: null }, T0);
    const done = { ...live[0]!, status: 'ok', end: new Date(T0 + 900).toISOString() };
    const merged = mergeSpans(live, [done]);
    expect(merged[0]!.status).toBe('ok');
    const stale = mergeSpans(merged, [{ ...live[0]! }]);
    expect(stale[0]!.status).toBe('ok');
    const added = mergeSpans(merged, [{ ...live[0]!, span_id: 'new', parent_id: live[0]!.span_id }]);
    expect(added).toHaveLength(2);
  });

  it('finds the root and the parents', () => {
    expect(rootSpan(spans)!.kind).toBe('job');
    expect(parentIds(spans).length).toBeGreaterThan(2);
  });

  it('picks 1-2-5 tick steps', () => {
    expect(tickStep(4000, 6)).toBe(1000);
    expect(tickStep(31 * 60_000, 6)).toBe(500_000);
    expect(tickStep(0)).toBe(1);
  });
});

import { describe, expect, it } from 'vitest';
import { buildTrace, orderTrace } from '../../mock/fixtures';
import type { SpanData } from '@/types/api';
import {
  criticalPath,
  durationHistogram,
  failoverChain,
  goDuration,
  isSecretKey,
  llmCall,
  maskSecrets,
  maskSecretsInText,
  nextMatch,
  parseMessages,
  parseResponseToolCalls,
  percentile,
  searchSpans,
  traceparent,
  usageTotals,
  workflowRunTrace,
} from './trace-analysis';

const T0 = Date.parse('2026-12-07T10:00:00Z');
const named = (spans: SpanData[], name: string) => spans.find((s) => s.name === name)!;

describe('critical path', () => {
  it('follows the child that finished last, then what finished before it started', () => {
    // root 0–1000: a 0–300, b 100–900 (parallel with a), c 900–1000 after b.
    const spans = buildTrace(
      {
        name: 'root',
        kind: 'workflow',
        at: 0,
        dur: 1000,
        children: [
          { name: 'a', kind: 'step', at: 0, dur: 300 },
          { name: 'b', kind: 'step', at: 100, dur: 800, children: [{ name: 'b1', kind: 'llm', at: 150, dur: 200 }, { name: 'b2', kind: 'tool', at: 400, dur: 450 }] },
          { name: 'c', kind: 'step', at: 900, dur: 100 },
        ],
      },
      T0,
    );
    const path = criticalPath(spans, T0 + 5000);
    const names = spans.filter((s) => path.has(s.span_id)).map((s) => s.name);
    expect(names.sort()).toEqual(['b', 'b1', 'b2', 'c', 'root']);
    expect(path.has(named(spans, 'a').span_id)).toBe(false);
  });

  it('runs open spans to now', () => {
    const spans = buildTrace({ name: 'root', kind: 'job', at: 0, dur: null, children: [{ name: 'done', kind: 'step', at: 0, dur: 10 }, { name: 'open', kind: 'step', at: 20, dur: null }] }, T0);
    const path = criticalPath(spans, T0 + 1000);
    expect(path.has(named(spans, 'open').span_id)).toBe(true);
  });
});

describe('search inside a trace', () => {
  const spans = orderTrace(T0, { jobId: 'job-1', runId: 'run-1', failTool: true });
  it('matches names, errors, input and attribute values', () => {
    expect(searchSpans(spans, 'inventory.reserve').size).toBeGreaterThan(0);
    expect([...searchSpans(spans, 'overloaded')].map((id) => spans.find((s) => s.span_id === id)!.name)).toEqual(['inventory.reserve']);
    expect(searchSpans(spans, 'SKU-118').size).toBeGreaterThan(1);
    expect(searchSpans(spans, '   ').size).toBe(0);
  });
  it('matches key:value against one attribute', () => {
    const hits = [...searchSpans(spans, 'provider:anthropic')].map((id) => spans.find((s) => s.span_id === id)!);
    expect(hits.length).toBeGreaterThan(0);
    expect(hits.every((s) => s.attrs?.provider === 'anthropic')).toBe(true);
    expect(searchSpans(spans, 'kind:llm').size).toBe(spans.filter((s) => s.kind === 'llm').length);
  });
  it('steps through matches in order and wraps', () => {
    const order = ['a', 'b', 'c', 'd'];
    const hits = new Set(['b', 'd']);
    expect(nextMatch(order, hits, undefined)).toBe('b');
    expect(nextMatch(order, hits, 'b')).toBe('d');
    expect(nextMatch(order, hits, 'd')).toBe('b');
    expect(nextMatch(order, hits, 'c', -1)).toBe('b');
    expect(nextMatch(order, hits, 'b', -1)).toBe('d');
    expect(nextMatch(order, new Set(), 'b')).toBeUndefined();
  });
});

describe('traceparent', () => {
  it('formats W3C ids and refuses others', () => {
    expect(traceparent('4bf92f3577b34da6a3ce929d0e0e4736', '00f067aa0ba902b7')).toBe('00-4bf92f3577b34da6a3ce929d0e0e4736-00f067aa0ba902b7-01');
    expect(traceparent('run-1', '00f067aa0ba902b7')).toBeNull();
    expect(traceparent('00000000000000000000000000000000', '00f067aa0ba902b7')).toBeNull();
  });
});

describe('model calls', () => {
  const spans = orderTrace(T0, { jobId: 'job-1', runId: 'run-1' });
  const llms = spans.filter((s) => s.kind === 'llm');
  it('reads usage, cost, latency and attempts from GoFlow attribute names', () => {
    const ok = llms.find((s) => s.attrs?.attempt === 2)!;
    const c = llmCall(ok);
    expect(c).toMatchObject({ provider: 'anthropic', model: 'claude-sonnet', tokensIn: 812, tokensOut: 96, tokensTotal: 908, costUsd: 0.0073, attempt: 2, finishReason: 'tool_calls' });
    expect(c.toolCalls).toEqual(['inventory.reserve']);
    expect(c.latencyMs).toBe(640);
  });
  it('falls back to OpenTelemetry names', () => {
    const s: SpanData = { trace_id: 't', span_id: 's', name: 'chat', kind: 'llm', status: 'ok', start: '2026-12-07T10:00:00Z', end: '2026-12-07T10:00:01Z', attrs: { 'llm.provider': 'openai', 'gen_ai.request.model': 'gpt-4o', 'gen_ai.usage.input_tokens': '10', 'gen_ai.usage.output_tokens': 5 } };
    expect(llmCall(s)).toMatchObject({ provider: 'openai', model: 'gpt-4o', tokensIn: 10, tokensOut: 5, tokensTotal: 15, latencyMs: 1000 });
  });
  it('groups gateway attempts into a failover chain', () => {
    const failed = llms.find((s) => s.status === 'error')!;
    const chain = failoverChain(failed, spans);
    expect(chain.map((s) => s.attrs?.attempt)).toEqual([1, 2]);
    // The second iteration's call is its own chain of one.
    const later = llms.find((s) => s.attrs?.finish_reason === 'stop')!;
    expect(failoverChain(later, spans)).toHaveLength(1);
  });
  it('totals usage over spans', () => {
    const u = usageTotals(spans);
    expect(u.calls).toBe(3);
    expect(u.tokensIn).toBe(812 + 1204);
    expect(u.cost).toBeCloseTo(0.0073 + 0.0099);
    expect(u.tools).toBe(1);
  });
  it('parses prompts recorded as Go messages, chat requests or plain text', () => {
    expect(parseMessages('[{"Role":"system","Content":"be brief"},{"Role":"user","Content":"hi"}]')).toEqual([
      { role: 'system', content: 'be brief' },
      { role: 'user', content: 'hi' },
    ]);
    const req = parseMessages(JSON.stringify({ system: 'sys', messages: [{ role: 'assistant', content: '', tool_calls: [{ id: '1', name: 'search', arguments: { q: 'x' } }] }, { role: 'tool', content: 'ok', tool_name: 'search' }] }));
    expect(req).toEqual([
      { role: 'system', content: 'sys' },
      { role: 'assistant', content: '', toolCalls: [{ name: 'search', args: '{"q":"x"}' }] },
      { role: 'tool', content: 'ok', toolName: 'search' },
    ]);
    expect(parseMessages('Reserve 2 units')).toBeNull();
    expect(parseMessages('[{"Role":"user","Content":"cut…[200 more bytes]')).toBeNull();
    expect(parseResponseToolCalls('{"tool_calls":[{"name":"inventory.reserve","args":{"sku":"A"}}]}')).toEqual([{ name: 'inventory.reserve', args: '{"sku":"A"}' }]);
  });
});

describe('secrets', () => {
  it('matches whole secret names like the server', () => {
    expect(isSecretKey('api_key')).toBe(true);
    expect(isSecretKey('http.Authorization')).toBe(true);
    expect(isSecretKey('X-Api-Key')).toBe(true);
    expect(isSecretKey('tokens_in')).toBe(false);
    expect(isSecretKey('max_tokens')).toBe(false);
  });
  it('masks nested values and JSON previews', () => {
    expect(maskSecrets({ a: 1, password: 'x', nested: [{ token: 't', ok: true }] })).toEqual({ a: 1, password: '[redacted]', nested: [{ token: '[redacted]', ok: true }] });
    expect(maskSecretsInText('{"q":"x","api_key":"sk-1"}')).toBe('{"q":"x","api_key":"[redacted]"}');
    expect(maskSecretsInText('{ "q": "x" }')).toBe('{ "q": "x" }');
    expect(maskSecretsInText('api_key=sk-1')).toBe('api_key=sk-1');
  });
});

describe('workflow steps', () => {
  it('builds the step list with waits, retries and the work inside each step', () => {
    const spans = orderTrace(T0, { jobId: 'job-1', runId: 'run-1', failTool: true });
    const run = workflowRunTrace(spans, 'run-1', T0 + 10_000);
    expect(run.executions).toHaveLength(1);
    expect(run.steps.map((s) => s.name)).toEqual(['validate', 'approve', 'reserve']);
    const approve = run.steps[1]!;
    expect(approve.type).toBe('await');
    expect(approve.waits).toHaveLength(1);
    expect(approve.waits[0]!.resolvedBy).toBe('approval.granted');
    expect(approve.waits[0]!.endMs! - approve.waits[0]!.startMs).toBe(248);
    const reserve = run.steps[2]!;
    expect(reserve.span.status).toBe('error');
    expect(reserve.retries).toHaveLength(1);
    expect(reserve.index).toBe(2);
    expect(reserve.work.map((w) => w.kind)).toEqual(expect.arrayContaining(['agent', 'llm', 'tool']));
  });

  it('nests container steps and orders resumed executions', () => {
    const first = buildTrace({ name: 'wf', kind: 'workflow', at: 0, dur: 100, status: 'cancelled', attrs: { run_id: 'r' }, children: [{ name: 'loop', kind: 'step', at: 5, dur: 90, attrs: { step: 'loop', step_type: 'loop' }, children: [{ name: 'inner', kind: 'step', at: 10, dur: 20 }] }] }, T0, 'a'.repeat(32));
    const second = buildTrace({ name: 'wf', kind: 'workflow', at: 1000, dur: 50, attrs: { run_id: 'r', resumed: true }, children: [{ name: 'after', kind: 'step', at: 1005, dur: 40, events: [{ at: 1, name: 'sleep', attrs: { for: '20ms' } }, { at: 21, name: 'woke' }] }] }, T0, 'a'.repeat(32));
    const run = workflowRunTrace([...second, ...first], 'r', T0 + 5000);
    expect(run.executions).toHaveLength(2);
    expect(run.steps.map((s) => [s.name, s.execution])).toEqual([
      ['loop', 1],
      ['after', 2],
    ]);
    expect(run.steps[0]!.children.map((c) => c.name)).toEqual(['inner']);
    expect(run.steps[1]!.waits[0]).toMatchObject({ name: 'sleep', resolvedBy: 'woke' });
  });
});

describe('duration histogram', () => {
  it('buckets durations on a log scale, counts errors and trims empty edges', () => {
    const items = [5, 8, 120, 130, 400, 2_000].map((d, i) => ({ duration_ms: d, errors: i === 2 ? 1 : 0 }));
    const b = durationHistogram(items);
    expect(b[0]!.min).toBe(0);
    expect(b.find((x) => x.min === 100)).toMatchObject({ count: 2, errors: 1, max: 250 });
    expect(b.reduce((a, x) => a + x.count, 0)).toBe(6);
    expect(b[b.length - 1]!.min).toBe(1_000);
    expect(durationHistogram([])).toEqual([]);
    expect(durationHistogram([{ duration_ms: 10 * 60_000 }]).at(-1)).toMatchObject({ min: 300_000, max: undefined, count: 1 });
  });
  it('formats edges as Go durations and computes percentiles', () => {
    expect(goDuration(250)).toBe('250ms');
    expect(goDuration(2_500)).toBe('2.5s');
    expect(percentile([1, 2, 3, 4, 100], 50)).toBe(3);
    expect(percentile([1, 2, 3, 4, 100], 95)).toBe(100);
    expect(percentile([], 50)).toBeUndefined();
  });
});

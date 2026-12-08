// Reading a trace beyond its tree: the critical path, search inside a trace,
// model calls (usage, cost, the failover chain, prompt and response), the
// steps of a workflow run, duration buckets for the trace list, W3C
// traceparent values, and masking of secret attributes.
//
// Attribute names are the ones GoFlow records (pkg/trace/attrs.go) with the
// OpenTelemetry-style names other instrumentation uses as fallbacks.
import type { SpanData, SpanEvent } from '@/types/api';
import { parseTime } from './format';
import { attr, attrKeys } from './links';
import { spanEndMs, spanStartMs } from './trace-tree';

/* ───────────── secrets ───────────── */

const secretKeys = new Set([
  'api_key', 'apikey', 'x_api_key', 'authorization', 'proxy_authorization', 'bearer', 'password', 'passwd', 'passphrase',
  'secret', 'client_secret', 'secret_key', 'private_key', 'token', 'access_token', 'refresh_token', 'id_token', 'auth_token',
  'session_token', 'cookie', 'set_cookie',
]);

export const REDACTED = '[redacted]';

/** Mirrors trace.IsSecretKey: whole attribute names, after the last ".", "-" read as "_". */
export function isSecretKey(key: string): boolean {
  const k = key.toLowerCase();
  const last = k.slice(k.lastIndexOf('.') + 1).replace(/-/g, '_');
  return secretKeys.has(last);
}

/** A copy with secret values masked. The server redacts at record time; this guards spans from other sources. */
export function maskSecrets<T>(value: T, depth = 0): T {
  if (depth > 16 || value === null || typeof value !== 'object') return value;
  if (Array.isArray(value)) return value.map((v) => maskSecrets(v, depth + 1)) as T;
  const out: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(value as Record<string, unknown>)) out[k] = isSecretKey(k) ? REDACTED : maskSecrets(v, depth + 1);
  return out as T;
}

/** Masks secret keys in a JSON preview; other text is returned as is. */
export function maskSecretsInText(text: string | undefined): string | undefined {
  if (!text) return text;
  const t = text.trim();
  if (!(t.startsWith('{') || t.startsWith('['))) return text;
  try {
    const parsed = JSON.parse(t) as unknown;
    const masked = maskSecrets(parsed);
    return JSON.stringify(masked) === JSON.stringify(parsed) ? text : JSON.stringify(masked);
  } catch {
    return text;
  }
}

/* ───────────── ids ───────────── */

const hex = (s: string, n: number) => s.length === n && /^[0-9a-f]+$/.test(s) && !/^0+$/.test(s);

/** The W3C traceparent header that continues this trace from `spanId`, or null when the ids are not W3C-shaped. */
export function traceparent(traceId: string, spanId: string, sampled = true): string | null {
  const t = traceId.toLowerCase();
  const s = spanId.toLowerCase();
  if (!hex(t, 32) || !hex(s, 16)) return null;
  return `00-${t}-${s}-${sampled ? '01' : '00'}`;
}

/* ───────────── critical path ───────────── */

/**
 * The critical path: the chain of spans that determined when the trace
 * finished. From each root, walk back from its end: take the child that
 * finished last (but not after the cursor), descend into it, move the cursor
 * to that child's start, and repeat. Parallel work that finished earlier is
 * off the path.
 */
export function criticalPath(spans: SpanData[], now = Date.now()): Set<string> {
  const ids = new Set(spans.map((s) => s.span_id));
  const children = new Map<string, SpanData[]>();
  const roots: SpanData[] = [];
  for (const s of spans) {
    if (s.parent_id && ids.has(s.parent_id) && s.parent_id !== s.span_id) {
      const l = children.get(s.parent_id) ?? [];
      l.push(s);
      children.set(s.parent_id, l);
    } else roots.push(s);
  }
  const path = new Set<string>();
  const walk = (s: SpanData, cursorEnd: number) => {
    if (path.has(s.span_id)) return;
    path.add(s.span_id);
    const kids = [...(children.get(s.span_id) ?? [])].sort((a, b) => spanEndMs(b, now) - spanEndMs(a, now));
    let cursor = Math.min(spanEndMs(s, now), cursorEnd);
    const start = spanStartMs(s);
    for (const k of kids) {
      const end = spanEndMs(k, now);
      if (end <= cursor + 0.5 && end > start - 0.5) {
        walk(k, cursor);
        cursor = spanStartMs(k);
      }
    }
  };
  // Only the root that ends last carries the trace's critical path.
  const last = [...roots].sort((a, b) => spanEndMs(b, now) - spanEndMs(a, now))[0];
  if (last) walk(last, Infinity);
  return path;
}

/* ───────────── search inside a trace ───────────── */

function haystack(s: SpanData): string {
  const parts = [s.name, s.kind, s.span_id, s.error ?? '', s.status];
  for (const [k, v] of Object.entries(s.attrs ?? {})) parts.push(k, typeof v === 'object' ? JSON.stringify(v) : String(v));
  for (const e of s.events ?? []) parts.push(e.name);
  if (s.input) parts.push(s.input);
  if (s.output) parts.push(s.output);
  return parts.join('\n').toLowerCase();
}

/**
 * Span ids matching a search inside one trace. Plain text matches names,
 * kinds, ids, errors, attribute keys and values, event names, input and
 * output; `key:value` matches one attribute (value as a substring).
 */
export function searchSpans(spans: SpanData[], query: string): Set<string> {
  const q = query.trim().toLowerCase();
  const out = new Set<string>();
  if (!q) return out;
  const m = /^([\w.-]+):(.*)$/.exec(q);
  for (const s of spans) {
    if (m) {
      const [, k, v] = m;
      const hit = Object.entries(s.attrs ?? {}).some(([ak, av]) => ak.toLowerCase() === k && String(typeof av === 'object' ? JSON.stringify(av) : av).toLowerCase().includes(v!.trim()));
      if (hit || (k === 'kind' && s.kind === v) || (k === 'status' && s.status === v)) out.add(s.span_id);
      continue;
    }
    if (haystack(s).includes(q)) out.add(s.span_id);
  }
  return out;
}

/** The next id after `current` in `order` that is in `targets`, wrapping; dir -1 goes backwards. */
export function nextMatch(order: string[], targets: ReadonlySet<string>, current: string | undefined, dir: 1 | -1 = 1): string | undefined {
  const hits = order.filter((id) => targets.has(id));
  if (!hits.length) return undefined;
  const at = current ? order.indexOf(current) : -1;
  if (dir === 1) return hits.find((id) => order.indexOf(id) > at) ?? hits[0];
  return [...hits].reverse().find((id) => at < 0 || order.indexOf(id) < at) ?? hits[hits.length - 1];
}

/* ───────────── model calls ───────────── */

const num = (v: unknown): number | undefined => {
  if (typeof v === 'number' && Number.isFinite(v)) return v;
  if (typeof v === 'string' && v.trim() !== '' && Number.isFinite(Number(v))) return Number(v);
  return undefined;
};

function first(span: SpanData, keys: string[]): unknown {
  const a = span.attrs ?? {};
  for (const k of keys) if (a[k] !== undefined && a[k] !== null && a[k] !== '') return a[k];
  return undefined;
}

export interface LlmCall {
  provider?: string;
  model?: string;
  responseModel?: string;
  modelSpec?: string;
  operation?: string;
  tokensIn?: number;
  tokensOut?: number;
  tokensTotal?: number;
  costUsd?: number;
  latencyMs?: number;
  attempt?: number;
  finishReason?: string;
  toolCalls: string[];
  byok?: boolean;
  inCooldown?: boolean;
  cooldownUntil?: string;
  skipped?: boolean;
  messages?: number;
  stream?: boolean;
}

/** Normalises the attributes of an llm span (gateway attempts, agent and ai SDK calls). */
export function llmCall(span: SpanData): LlmCall {
  const tc = first(span, ['tool_calls', 'llm.tool_calls']);
  const toolCalls = Array.isArray(tc) ? tc.map(String) : [];
  const tokensIn = num(first(span, ['tokens_in', 'llm.tokens_in', 'gen_ai.usage.input_tokens', 'llm.usage.prompt_tokens']));
  const tokensOut = num(first(span, ['tokens_out', 'llm.tokens_out', 'gen_ai.usage.output_tokens', 'llm.usage.completion_tokens']));
  const total = num(first(span, ['tokens_total', 'llm.tokens_total', 'llm.usage.total_tokens']));
  const latency = num(first(span, ['latency_ms', 'llm.latency_ms']));
  const dur = span.duration_ms ?? (span.end ? spanEndMs(span, Date.now()) - spanStartMs(span) : undefined);
  return {
    provider: attr(span, attrKeys.provider),
    model: attr(span, attrKeys.model),
    responseModel: (first(span, ['response_model', 'gen_ai.response.model']) as string | undefined) ?? undefined,
    modelSpec: first(span, ['model_spec']) as string | undefined,
    operation: first(span, ['operation', 'gen_ai.operation.name']) as string | undefined,
    tokensIn,
    tokensOut,
    tokensTotal: total ?? (tokensIn !== undefined || tokensOut !== undefined ? (tokensIn ?? 0) + (tokensOut ?? 0) : undefined),
    costUsd: num(first(span, ['cost_usd', 'llm.cost_usd'])),
    latencyMs: latency ?? dur,
    attempt: num(first(span, ['attempt', 'gateway.attempt', 'llm.attempt'])),
    finishReason: first(span, ['finish_reason', 'gen_ai.response.finish_reasons']) as string | undefined,
    toolCalls,
    byok: first(span, ['byok']) === true || undefined,
    inCooldown: first(span, ['in_cooldown']) === true || undefined,
    cooldownUntil: first(span, ['cooldown_until']) as string | undefined,
    skipped: first(span, ['skipped']) === true || undefined,
    messages: num(first(span, ['messages'])),
    stream: first(span, ['stream']) === true || first(span, ['operation']) === 'stream' || undefined,
  };
}

/**
 * The gateway attempts of the model call `span` belongs to: llm siblings under
 * the same parent, in start order, grouped so that a new call starts at
 * attempt 1. A call that did not fail over is a chain of one.
 */
export function failoverChain(span: SpanData, spans: SpanData[]): SpanData[] {
  if (span.kind !== 'llm') return [span];
  const siblings = spans
    .filter((s) => s.kind === 'llm' && (s.parent_id ?? '') === (span.parent_id ?? '') && (s.attrs?.model_spec ?? null) === (span.attrs?.model_spec ?? null))
    .sort((a, b) => spanStartMs(a) - spanStartMs(b));
  const groups: SpanData[][] = [];
  for (const s of siblings) {
    const a = llmCall(s).attempt;
    if (!groups.length || a === undefined || a <= 1) groups.push([s]);
    else groups[groups.length - 1]!.push(s);
  }
  return groups.find((g) => g.some((s) => s.span_id === span.span_id)) ?? [span];
}

/** Totals for a set of spans: model calls, tokens, cost, tool calls. */
export function usageTotals(spans: SpanData[]) {
  let calls = 0;
  let tokensIn = 0;
  let tokensOut = 0;
  let cost = 0;
  let hasCost = false;
  let tools = 0;
  for (const s of spans) {
    if (s.kind === 'tool') tools++;
    if (s.kind !== 'llm') continue;
    calls++;
    const c = llmCall(s);
    tokensIn += c.tokensIn ?? 0;
    tokensOut += c.tokensOut ?? 0;
    if (c.costUsd !== undefined) {
      cost += c.costUsd;
      hasCost = true;
    }
  }
  return { calls, tokensIn, tokensOut, cost: hasCost ? cost : undefined, tools };
}

export interface ChatTurn {
  role: string;
  content: string;
  toolCalls?: { name: string; args?: string }[];
  toolName?: string;
}

function textOf(content: unknown): string {
  if (typeof content === 'string') return content;
  if (Array.isArray(content))
    return content
      .map((p) => (typeof p === 'string' ? p : p && typeof p === 'object' ? String((p as Record<string, unknown>).text ?? (p as Record<string, unknown>).content ?? JSON.stringify(p)) : ''))
      .join('\n');
  if (content === undefined || content === null) return '';
  return JSON.stringify(content);
}

function turn(m: Record<string, unknown>): ChatTurn | null {
  const role = m.role ?? m.Role;
  if (typeof role !== 'string') return null;
  const calls = (m.tool_calls ?? m.ToolCalls) as unknown;
  const out: ChatTurn = { role, content: textOf(m.content ?? m.Content) };
  if (Array.isArray(calls) && calls.length)
    out.toolCalls = calls.map((c) => {
      const o = (c ?? {}) as Record<string, unknown>;
      const fn = (o.function ?? {}) as Record<string, unknown>;
      const args = o.arguments ?? o.args ?? fn.arguments;
      return { name: String(o.name ?? fn.name ?? 'tool'), args: args === undefined ? undefined : typeof args === 'string' ? args : JSON.stringify(args) };
    });
  const tn = m.tool_name ?? m.name;
  if (typeof tn === 'string' && role === 'tool') out.toolName = tn;
  return out;
}

/**
 * Chat messages in an llm span's input preview: a message array, or an
 * object with `messages` (and `system`). Null when the preview is plain text,
 * truncated or another shape: show it raw then.
 */
export function parseMessages(input: string | undefined): ChatTurn[] | null {
  if (!input) return null;
  let v: unknown;
  try {
    v = JSON.parse(input);
  } catch {
    return null;
  }
  let list: unknown[] | null = null;
  let system: string | undefined;
  if (Array.isArray(v)) list = v;
  else if (v && typeof v === 'object') {
    const o = v as Record<string, unknown>;
    if (Array.isArray(o.messages)) list = o.messages;
    if (typeof o.system === 'string' && o.system) system = o.system;
  }
  if (!list) return null;
  const turns = list.map((m) => (m && typeof m === 'object' ? turn(m as Record<string, unknown>) : null));
  if (!turns.length || turns.some((t) => t === null)) return null;
  return [...(system ? [{ role: 'system', content: system }] : []), ...(turns as ChatTurn[])];
}

/** Tool calls in a response preview (`{"tool_calls": [...]}`), if any. */
export function parseResponseToolCalls(output: string | undefined): { name: string; args?: string }[] {
  if (!output) return [];
  try {
    const v = JSON.parse(output) as Record<string, unknown>;
    const t = turn({ role: 'assistant', ...v });
    return t?.toolCalls ?? [];
  } catch {
    return [];
  }
}

/* ───────────── workflow steps ───────────── */

/** Event names that mean a step started waiting, and the ones that end the wait. */
const waitStart = /^(await\.|hook\.wait$|webhook\.wait$|sleep|wait)/;
const waitEnd = /^(signal\.received|approval\.(granted|rejected)|hook\.(resumed|cancelled)|webhook\.(received|cancelled)|timeout|.*\.timeout$|woke|resumed)/;

export interface StepWait {
  name: string;
  startMs: number;
  endMs?: number;
  resolvedBy?: string;
  attrs?: Record<string, unknown>;
}

export interface StepNode {
  span: SpanData;
  name: string;
  type?: string;
  index?: number;
  startMs: number;
  endMs: number;
  open: boolean;
  retries: SpanEvent[];
  waits: StepWait[];
  compensation: boolean;
  /** Spans inside the step that are not themselves steps (agents, tools, model calls). */
  work: SpanData[];
  children: StepNode[];
  /** 1-based execution of the run this step ran in (a resumed run has several). */
  execution: number;
}

export interface WorkflowRunTrace {
  executions: SpanData[];
  steps: StepNode[];
  startMs: number;
  endMs: number;
}

function runIdOf(s: SpanData): string | undefined {
  return attr(s, attrKeys.workflow);
}

function waitsOf(s: SpanData, endMs: number): StepWait[] {
  const out: StepWait[] = [];
  for (const e of s.events ?? []) {
    const t = parseTime(e.time)?.getTime();
    if (t === undefined) continue;
    if (waitStart.test(e.name)) out.push({ name: e.name, startMs: t, attrs: e.attrs });
    else if (waitEnd.test(e.name)) {
      const open = [...out].reverse().find((w) => w.endMs === undefined);
      if (open) {
        open.endMs = t;
        open.resolvedBy = e.name;
      }
    }
  }
  for (const w of out) if (w.endMs === undefined && s.status !== 'running') w.endMs = endMs;
  return out;
}

/**
 * The steps of one workflow run from its trace: every workflow span of the
 * run (one per execution; a resumed run continues the same trace), its step
 * spans nested as the engine ran them, with retries, waits and the work
 * inside each step.
 */
export function workflowRunTrace(spans: SpanData[], runId: string, now = Date.now()): WorkflowRunTrace {
  const byParent = new Map<string, SpanData[]>();
  for (const s of spans) {
    if (!s.parent_id) continue;
    const l = byParent.get(s.parent_id) ?? [];
    l.push(s);
    byParent.set(s.parent_id, l);
  }
  const byStart = (a: SpanData, b: SpanData) => spanStartMs(a) - spanStartMs(b);
  let executions = spans.filter((s) => s.kind === 'workflow' && runIdOf(s) === runId).sort(byStart);
  if (!executions.length) executions = spans.filter((s) => s.kind === 'workflow').sort(byStart);

  const node = (s: SpanData, execution: number): StepNode => {
    const work: SpanData[] = [];
    const children: StepNode[] = [];
    const collect = (p: SpanData) => {
      for (const c of (byParent.get(p.span_id) ?? []).sort(byStart)) {
        if (c.kind === 'step') children.push(node(c, execution));
        else {
          work.push(c);
          collect(c);
        }
      }
    };
    collect(s);
    const startMs = spanStartMs(s);
    const endMs = spanEndMs(s, now);
    const idx = s.attrs?.step_index;
    return {
      span: s,
      name: (s.attrs?.step as string | undefined) ?? (s.attrs?.['workflow.step'] as string | undefined) ?? s.name,
      type: s.attrs?.step_type as string | undefined,
      index: typeof idx === 'number' ? idx : undefined,
      startMs,
      endMs,
      open: s.status === 'running' && !s.end,
      retries: (s.events ?? []).filter((e) => /retry/i.test(e.name)),
      waits: waitsOf(s, endMs),
      compensation: /^compensate\b/.test(s.name),
      work,
      children,
      execution,
    };
  };

  const steps: StepNode[] = [];
  executions.forEach((w, i) => {
    const walk = (p: SpanData) => {
      for (const c of (byParent.get(p.span_id) ?? []).sort(byStart)) {
        if (c.kind === 'step') steps.push(node(c, i + 1));
        else if (c.kind !== 'workflow') walk(c);
      }
    };
    walk(w);
  });
  // Steps recorded without their workflow span (it was dropped or not traced).
  if (!executions.length) {
    const ids = new Set(spans.map((s) => s.span_id));
    for (const s of spans.filter((x) => x.kind === 'step' && (!x.parent_id || !ids.has(x.parent_id) || spans.find((p) => p.span_id === x.parent_id)?.kind !== 'step')).sort(byStart)) {
      if (!runId || runIdOf(s) === runId || !runIdOf(s)) steps.push(node(s, 1));
    }
  }
  const all = [...executions, ...steps.map((s) => s.span)];
  const startMs = all.length ? Math.min(...all.map(spanStartMs)) : now;
  const endMs = all.length ? Math.max(...all.map((s) => spanEndMs(s, now))) : now;
  return { executions, steps, startMs, endMs };
}

/* ───────────── trace list ───────────── */

/** Bucket edges in ms for the duration histogram; the last bucket is open-ended. */
export const durationEdges = [0, 10, 50, 100, 250, 500, 1_000, 2_500, 5_000, 10_000, 30_000, 60_000, 300_000] as const;

export interface DurationBucket {
  min: number;
  max?: number;
  count: number;
  errors: number;
}

/** Trace durations bucketed on a log-like scale, empty edges trimmed. */
export function durationHistogram(items: { duration_ms: number; errors?: number }[]): DurationBucket[] {
  const buckets: DurationBucket[] = durationEdges.map((min, i) => ({ min, max: durationEdges[i + 1], count: 0, errors: 0 }));
  for (const it of items) {
    const d = Math.max(0, it.duration_ms || 0);
    let i = durationEdges.length - 1;
    while (i > 0 && d < durationEdges[i]!) i--;
    buckets[i]!.count++;
    if (it.errors) buckets[i]!.errors++;
  }
  let lo = buckets.findIndex((b) => b.count > 0);
  let hi = buckets.length - 1 - [...buckets].reverse().findIndex((b) => b.count > 0);
  if (lo < 0) return [];
  // Keep at least five buckets so a single spike still reads as a distribution.
  while (hi - lo < 4 && (lo > 0 || hi < buckets.length - 1)) {
    if (lo > 0) lo--;
    if (hi - lo < 4 && hi < buckets.length - 1) hi++;
  }
  return buckets.slice(lo, hi + 1);
}

/** Go duration text for a bucket edge: "250ms", "2.5s", "1m0s" style values the API accepts. */
export function goDuration(ms: number): string {
  if (ms < 1000) return `${ms}ms`;
  return `${ms / 1000}s`;
}

export function percentile(values: number[], p: number): number | undefined {
  if (!values.length) return undefined;
  const sorted = [...values].sort((a, b) => a - b);
  const i = Math.min(sorted.length - 1, Math.max(0, Math.ceil((p / 100) * sorted.length) - 1));
  return sorted[i];
}

/**
 * Browser model of pkg/gateway routing: target resolution (RoutedModel.resolveTargets),
 * failover with cooldown ordering (executeWithFailover) and stat bookkeeping (recordStat).
 * Only the upstream call is simulated.
 */

export type SortStrategy = 'default' | 'latency' | 'cost' | 'uptime';

export interface SimProvider {
  name: string;
  registered: boolean;
  costPer1K: number;
  /** Mean upstream latency in ms. */
  latencyMs: number;
  /** Probability (0..1) that a call fails. */
  failureRate: number;
  /** Provider has a customer BYOK key in addition to the platform key. */
  byok: boolean;
}

export interface SimRouting {
  model: string;
  fallbacks: string[];
  only: string[];
  order: string[];
  sort: SortStrategy;
  allowBYOKFallback: boolean;
  cooldownSec: number;
}

export interface ProviderStats {
  requests: number;
  successes: number;
  failures: number;
  avgLatencyMs: number;
  totalTokens: number;
  estimatedCostUSD: number;
  cooldownUntil: number;
  lastError: string;
}

export interface Target {
  provider: string;
  model: string;
  byok: boolean;
  /** Why this target exists: primary spec, fallback spec, or Vercel proxy. */
  source: 'primary' | 'fallback' | 'proxy' | 'any';
}

export interface Attempt {
  target: Target;
  ok: boolean;
  latencyMs: number;
  tokens: number;
  error?: string;
  wasCooling: boolean;
}

export interface SimResult {
  candidates: Target[];
  attempts: Attempt[];
  ok: boolean;
  error?: string;
}

export const emptyStats = (): ProviderStats => ({
  requests: 0,
  successes: 0,
  failures: 0,
  avgLatencyMs: 0,
  totalTokens: 0,
  estimatedCostUSD: 0,
  cooldownUntil: 0,
  lastError: '',
});

export function normalizeProvider(p: string) {
  const n = p.trim().toLowerCase();
  return n === 'gemini' ? 'google' : n;
}

export function parseModelID(spec: string): [provider: string, model: string] {
  const i = spec.indexOf('/');
  return i === -1 ? ['', spec] : [normalizeProvider(spec.slice(0, i)), spec.slice(i + 1)];
}

const uptime = (s?: ProviderStats) => (!s || s.requests === 0 ? 1 : s.successes / s.requests);

export function resolveTargets(
  providers: SimProvider[],
  stats: Record<string, ProviderStats>,
  routing: SimRouting,
): Target[] {
  const registered = new Map(providers.filter((p) => p.registered).map((p) => [p.name, p]));
  const only = new Set(routing.only.map(normalizeProvider));
  const candidates: Target[] = [];
  const specs = [routing.model, ...routing.fallbacks].filter(Boolean);

  specs.forEach((spec, idx) => {
    const source = idx === 0 ? 'primary' : 'fallback';
    const [prov, model] = parseModelID(spec);
    if (prov) {
      if (only.size > 0 && !only.has(prov)) return;
      const pc = registered.get(prov);
      if (pc) {
        if (pc.byok) {
          candidates.push({ provider: prov, model, byok: true, source });
          if (routing.allowBYOKFallback) candidates.push({ provider: prov, model, byok: false, source });
        } else {
          candidates.push({ provider: prov, model, byok: false, source });
        }
      }
      if (registered.has('vercel') && prov !== 'vercel' && (only.size === 0 || only.has('vercel'))) {
        candidates.push({ provider: 'vercel', model: spec, byok: false, source: 'proxy' });
      }
      return;
    }
    // Bare model name: every registered provider (Go iterates a map, so order is random there).
    for (const name of registered.keys()) {
      if (only.size > 0 && !only.has(name)) continue;
      candidates.push({ provider: name, model, byok: false, source: 'any' });
    }
  });

  if (routing.order.length > 0) {
    const rank = new Map(routing.order.map((p, i) => [normalizeProvider(p), i]));
    return stableSort(candidates, (a, b) => {
      const ra = rank.get(a.provider);
      const rb = rank.get(b.provider);
      if (ra !== undefined && rb !== undefined) return ra - rb;
      if (ra !== undefined) return -1;
      if (rb !== undefined) return 1;
      return 0;
    });
  }
  if (routing.sort !== 'default') {
    return stableSort(candidates, (a, b) => {
      const pa = registered.get(a.provider);
      const pb = registered.get(b.provider);
      if (routing.sort === 'cost') return (pa?.costPer1K ?? 0) - (pb?.costPer1K ?? 0);
      if (routing.sort === 'latency') return (stats[a.provider]?.avgLatencyMs ?? 0) - (stats[b.provider]?.avgLatencyMs ?? 0);
      return uptime(stats[b.provider]) - uptime(stats[a.provider]);
    });
  }
  return candidates;
}

function stableSort<T>(items: T[], cmp: (a: T, b: T) => number): T[] {
  return items
    .map((item, i) => ({ item, i }))
    .sort((a, b) => cmp(a.item, b.item) || a.i - b.i)
    .map(({ item }) => item);
}

/** Runs one request, returning the trace and the updated stats (input is not mutated). */
export function simulateRequest(
  providers: SimProvider[],
  stats: Record<string, ProviderStats>,
  routing: SimRouting,
  now: number,
  random: () => number = Math.random,
): { result: SimResult; stats: Record<string, ProviderStats> } {
  const next: Record<string, ProviderStats> = Object.fromEntries(
    Object.entries(stats).map(([k, v]) => [k, { ...v }]),
  );
  const candidates = resolveTargets(providers, stats, routing);
  if (candidates.length === 0) {
    return {
      result: {
        candidates,
        attempts: [],
        ok: false,
        error: `gateway: no eligible provider registered for model "${routing.model}"`,
      },
      stats: next,
    };
  }

  const cooling = (t: Target) => (next[t.provider]?.cooldownUntil ?? 0) > now;
  const ordered = [...candidates.filter((t) => !cooling(t)), ...candidates.filter(cooling)];
  const byName = new Map(providers.map((p) => [p.name, p]));
  const attempts: Attempt[] = [];

  for (const target of ordered) {
    const pc = byName.get(target.provider)!;
    const wasCooling = cooling(target);
    const failed = random() < pc.failureRate;
    const latencyMs = Math.max(20, Math.round(pc.latencyMs * (0.7 + random() * 0.6)));
    const tokens = failed ? 0 : 120 + Math.round(random() * 280);
    const st = (next[target.provider] ??= emptyStats());

    st.requests++;
    if (failed) {
      st.failures++;
      st.lastError = `${target.provider}: upstream 503 (simulated)`;
      if (routing.cooldownSec > 0) st.cooldownUntil = now + routing.cooldownSec * 1000;
      attempts.push({ target, ok: false, latencyMs, tokens, error: st.lastError, wasCooling });
      continue;
    }
    st.cooldownUntil = 0;
    st.successes++;
    st.totalTokens += tokens;
    if (pc.costPer1K > 0) st.estimatedCostUSD += (tokens / 1000) * pc.costPer1K;
    st.avgLatencyMs = st.successes === 1 ? latencyMs : st.avgLatencyMs * 0.8 + latencyMs * 0.2;
    attempts.push({ target, ok: true, latencyMs, tokens, wasCooling });
    return { result: { candidates, attempts, ok: true }, stats: next };
  }

  return {
    result: {
      candidates,
      attempts,
      ok: false,
      error: `gateway: all providers failed for "${routing.model}"`,
    },
    stats: next,
  };
}

'use client';

import { useEffect, useMemo, useRef, useState } from 'react';
import { ArrowRight, Check, Loader2, RotateCcw, Send, Snowflake, X, Zap } from 'lucide-react';
import { cn } from '@/lib/cn';
import {
  emptyStats,
  resolveTargets,
  simulateRequest,
  type ProviderStats,
  type SimProvider,
  type SimResult,
  type SimRouting,
  type SortStrategy,
} from '@/lib/playground/gateway-sim';
import { Button, CodePanel, Field, Pill, PlaygroundFrame, Segmented, Switch, TextInput, type CodeTab } from './primitives';
import { sleep } from './sse';

const INITIAL_PROVIDERS: SimProvider[] = [
  { name: 'openai', registered: true, costPer1K: 0.005, latencyMs: 650, failureRate: 0.1, byok: false },
  { name: 'anthropic', registered: true, costPer1K: 0.008, latencyMs: 800, failureRate: 0.05, byok: false },
  { name: 'google', registered: true, costPer1K: 0.001, latencyMs: 450, failureRate: 0.15, byok: false },
  { name: 'vercel', registered: false, costPer1K: 0.003, latencyMs: 700, failureRate: 0.02, byok: false },
];

const INITIAL_ROUTING: SimRouting = {
  model: 'openai/gpt-4o',
  fallbacks: ['anthropic/claude-sonnet-4-5'],
  only: [],
  order: [],
  sort: 'default',
  allowBYOKFallback: true,
  cooldownSec: 30,
};

const splitList = (s: string) =>
  s
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean);

const usd = (n: number) => `$${n.toFixed(n < 0.01 ? 5 : 3)}`;

export function GatewaySimulator() {
  const [providers, setProviders] = useState(INITIAL_PROVIDERS);
  const [routing, setRouting] = useState(INITIAL_ROUTING);
  const [stats, setStats] = useState<Record<string, ProviderStats>>(() =>
    Object.fromEntries(INITIAL_PROVIDERS.map((p) => [p.name, emptyStats()])),
  );
  const [trace, setTrace] = useState<SimResult | null>(null);
  const [revealed, setRevealed] = useState(0);
  const [busy, setBusy] = useState(false);
  const [now, setNow] = useState(0);
  // Source of truth for back-to-back requests in a burst; mirrored into state for rendering.
  const statsRef = useRef(stats);

  // Tick for cooldown countdowns.
  useEffect(() => {
    setNow(Date.now());
    const id = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(id);
  }, []);

  const preview = useMemo(() => resolveTargets(providers, stats, routing), [providers, stats, routing]);

  async function run(times: number) {
    setBusy(true);
    for (let i = 0; i < times; i++) {
      const { result, stats: nextStats } = simulateRequest(providers, statsRef.current, routing, Date.now());
      statsRef.current = nextStats;
      setStats(nextStats);
      setTrace(result);
      // Reveal attempts one by one so the failover reads like a timeline.
      for (let a = 0; a <= result.attempts.length; a++) {
        setRevealed(a);
        await sleep(times > 1 ? 70 : 260);
      }
    }
    setBusy(false);
  }

  function reset() {
    const fresh = Object.fromEntries(providers.map((p) => [p.name, emptyStats()]));
    statsRef.current = fresh;
    setStats(fresh);
    setTrace(null);
  }

  const update = (name: string, patch: Partial<SimProvider>) =>
    setProviders((ps) => ps.map((p) => (p.name === name ? { ...p, ...patch } : p)));

  const code = useMemo<CodeTab[]>(() => goConfig(providers, routing), [providers, routing]);

  return (
    <PlaygroundFrame
      title="AI Gateway Simulator"
      description="The routing, failover, cooldown and stats logic of pkg/gateway, with upstream calls simulated."
      actions={
        <>
          <Button size="sm" onClick={() => void run(1)} disabled={busy}>
            {busy ? <Loader2 className="size-3.5 animate-spin" /> : <Send className="size-3.5" />} Send request
          </Button>
          <Button size="sm" variant="outline" onClick={() => void run(10)} disabled={busy}>
            <Zap className="size-3.5" /> Burst ×10
          </Button>
          <Button size="sm" variant="ghost" onClick={reset} disabled={busy} aria-label="Reset stats">
            <RotateCcw className="size-3.5" />
          </Button>
        </>
      }
    >
      <div className="grid @5xl:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
        {/* Configuration */}
        <div className="flex min-w-0 flex-col gap-4 border-b p-4 @5xl:border-r @5xl:border-b-0">
          <div className="grid gap-3 @xl:grid-cols-2">
            <Field label="Model spec">
              <TextInput
                value={routing.model}
                onChange={(e) => setRouting({ ...routing, model: e.target.value })}
                spellCheck={false}
                list="gw-models"
              />
            </Field>
            <Field label="Fallbacks (comma separated)">
              <TextInput
                value={routing.fallbacks.join(', ')}
                onChange={(e) => setRouting({ ...routing, fallbacks: splitList(e.target.value) })}
                spellCheck={false}
              />
            </Field>
            <Field label="Order (overrides sort)">
              <TextInput
                value={routing.order.join(', ')}
                onChange={(e) => setRouting({ ...routing, order: splitList(e.target.value) })}
                placeholder="e.g. google, openai"
                spellCheck={false}
              />
            </Field>
            <Field label="Only">
              <TextInput
                value={routing.only.join(', ')}
                onChange={(e) => setRouting({ ...routing, only: splitList(e.target.value) })}
                placeholder="all providers"
                spellCheck={false}
              />
            </Field>
          </div>
          <datalist id="gw-models">
            {['openai/gpt-4o', 'anthropic/claude-sonnet-4-5', 'google/gemini-2.5-flash', 'gpt-4o-mini'].map((m) => (
              <option key={m} value={m} />
            ))}
          </datalist>
          <div className="flex flex-wrap items-end gap-4">
            <Field label="Sort">
              <Segmented<SortStrategy>
                label="Sort strategy"
                size="sm"
                value={routing.sort}
                onChange={(sort) => setRouting({ ...routing, sort })}
                options={[
                  { value: 'default', label: 'default' },
                  { value: 'latency', label: 'latency' },
                  { value: 'cost', label: 'cost' },
                  { value: 'uptime', label: 'uptime' },
                ]}
              />
            </Field>
            <Field label={`Cooldown: ${routing.cooldownSec}s`} className="w-36">
              <input
                type="range"
                min={0}
                max={120}
                step={5}
                value={routing.cooldownSec}
                onChange={(e) => setRouting({ ...routing, cooldownSec: Number(e.target.value) })}
                className="accent-fd-primary"
              />
            </Field>
            <Switch
              checked={routing.allowBYOKFallback}
              onChange={(v) => setRouting({ ...routing, allowBYOKFallback: v })}
              label="BYOK fallback"
            />
          </div>

          <div className="overflow-x-auto rounded-xl border">
            <table className="w-full min-w-[30rem] text-left text-xs">
              <thead className="bg-fd-muted/50 text-fd-muted-foreground">
                <tr>
                  <th className="px-3 py-2 font-medium">Provider</th>
                  <th className="px-2 py-2 font-medium">$/1K</th>
                  <th className="px-2 py-2 font-medium">Latency</th>
                  <th className="px-2 py-2 font-medium">Fail rate</th>
                  <th className="px-2 py-2 font-medium">BYOK</th>
                </tr>
              </thead>
              <tbody>
                {providers.map((p) => {
                  const cooling = (stats[p.name]?.cooldownUntil ?? 0) > now;
                  return (
                    <tr key={p.name} className={cn('border-t', !p.registered && 'opacity-50')}>
                      <td className="px-3 py-2">
                        <label className="flex cursor-pointer items-center gap-2">
                          <input
                            type="checkbox"
                            checked={p.registered}
                            onChange={(e) => update(p.name, { registered: e.target.checked })}
                            className="accent-fd-primary"
                          />
                          <span className="font-mono">{p.name}</span>
                          {cooling && (
                            <Pill tone="info">
                              <Snowflake className="size-3" />
                              {Math.ceil((stats[p.name].cooldownUntil - now) / 1000)}s
                            </Pill>
                          )}
                        </label>
                      </td>
                      <td className="px-2 py-2">
                        <input
                          type="number"
                          step="0.001"
                          min={0}
                          value={p.costPer1K}
                          onChange={(e) => update(p.name, { costPer1K: Number(e.target.value) })}
                          className="w-14 rounded border bg-fd-background px-1 py-0.5 font-mono"
                          aria-label={`${p.name} cost per 1K tokens`}
                        />
                      </td>
                      <td className="px-2 py-2">
                        <div className="flex items-center gap-1.5">
                          <input
                            type="range"
                            min={100}
                            max={2500}
                            step={50}
                            value={p.latencyMs}
                            onChange={(e) => update(p.name, { latencyMs: Number(e.target.value) })}
                            className="w-14 accent-fd-primary"
                            aria-label={`${p.name} latency`}
                          />
                          <span className="w-12 font-mono tabular-nums">{p.latencyMs}ms</span>
                        </div>
                      </td>
                      <td className="px-2 py-2">
                        <div className="flex items-center gap-1.5">
                          <input
                            type="range"
                            min={0}
                            max={1}
                            step={0.05}
                            value={p.failureRate}
                            onChange={(e) => update(p.name, { failureRate: Number(e.target.value) })}
                            className="w-14 accent-fd-primary"
                            aria-label={`${p.name} failure rate`}
                          />
                          <span className="w-9 font-mono tabular-nums">{Math.round(p.failureRate * 100)}%</span>
                        </div>
                      </td>
                      <td className="px-2 py-2">
                        <input
                          type="checkbox"
                          checked={p.byok}
                          onChange={(e) => update(p.name, { byok: e.target.checked })}
                          className="accent-fd-primary"
                          aria-label={`${p.name} has BYOK key`}
                        />
                      </td>
                    </tr>
                  );
                })}
              </tbody>
            </table>
          </div>

          <div>
            <p className="mb-1.5 text-xs font-medium text-fd-muted-foreground">Resolved candidate order</p>
            {preview.length === 0 ? (
              <p className="text-xs text-fd-error">No eligible provider: the request would fail immediately.</p>
            ) : (
              <div className="flex flex-wrap items-center gap-1">
                {preview.map((t, i) => (
                  <span key={i} className="flex items-center gap-1">
                    {i > 0 && <ArrowRight className="size-3 text-fd-muted-foreground" />}
                    <TargetChip target={t} cooling={(stats[t.provider]?.cooldownUntil ?? 0) > now} />
                  </span>
                ))}
              </div>
            )}
          </div>
        </div>

        {/* Results */}
        <div className="flex min-w-0 flex-col">
          <div className="border-b p-4">
            <p className="mb-2 text-xs font-medium text-fd-muted-foreground">Last request</p>
            {!trace ? (
              <p className="text-sm text-fd-muted-foreground">
                Send a request, then raise a provider&apos;s failure rate to watch failover and cooldowns.
              </p>
            ) : (
              <ol className="flex flex-col gap-1.5">
                {trace.attempts.slice(0, revealed).map((a, i) => (
                  <li
                    key={i}
                    className={cn(
                      'animate-fade-up flex items-center gap-2 rounded-lg border px-2.5 py-1.5 text-xs',
                      a.ok ? 'border-fd-success/30 bg-fd-success/5' : 'border-fd-error/30 bg-fd-error/5',
                    )}
                  >
                    {a.ok ? <Check className="size-3.5 text-fd-success" /> : <X className="size-3.5 text-fd-error" />}
                    <span className="font-mono">
                      {a.target.provider} · {a.target.model}
                    </span>
                    {a.target.byok && <Pill>BYOK</Pill>}
                    {a.wasCooling && <Pill tone="info">was cooling</Pill>}
                    <span className="ml-auto font-mono tabular-nums text-fd-muted-foreground">
                      {a.ok ? `${a.latencyMs}ms · ${a.tokens} tok` : a.error}
                    </span>
                  </li>
                ))}
                {revealed >= trace.attempts.length && (
                  <li className={cn('px-1 pt-1 text-xs font-medium', trace.ok ? 'text-fd-success' : 'text-fd-error')}>
                    {trace.ok ? `Served after ${trace.attempts.length} attempt(s)` : trace.error}
                  </li>
                )}
              </ol>
            )}
          </div>

          <div className="overflow-x-auto border-b">
            <table className="w-full min-w-[30rem] text-left text-xs">
              <thead className="text-fd-muted-foreground">
                <tr>
                  <th className="px-4 py-2 font-medium">GET /api/gateway/stats</th>
                  <th className="px-2 py-2 text-right font-medium">req</th>
                  <th className="px-2 py-2 text-right font-medium">ok</th>
                  <th className="px-2 py-2 text-right font-medium">fail</th>
                  <th className="px-2 py-2 text-right font-medium">avg ms</th>
                  <th className="px-4 py-2 text-right font-medium">cost</th>
                </tr>
              </thead>
              <tbody className="font-mono tabular-nums">
                {providers
                  .filter((p) => p.registered)
                  .map((p) => {
                    const s = stats[p.name] ?? emptyStats();
                    const uptime = s.requests ? (s.successes / s.requests) * 100 : 100;
                    return (
                      <tr key={p.name} className="border-t">
                        <td className="px-4 py-1.5">
                          <div className="flex items-center gap-2">
                            {p.name}
                            <span className="h-1 w-14 overflow-hidden rounded-full bg-fd-muted">
                              <span
                                className="block h-full rounded-full bg-fd-success transition-all"
                                style={{ width: `${uptime}%` }}
                              />
                            </span>
                          </div>
                        </td>
                        <td className="px-2 py-1.5 text-right">{s.requests}</td>
                        <td className="px-2 py-1.5 text-right text-fd-success">{s.successes}</td>
                        <td className="px-2 py-1.5 text-right text-fd-error">{s.failures}</td>
                        <td className="px-2 py-1.5 text-right">{s.avgLatencyMs ? Math.round(s.avgLatencyMs) : '—'}</td>
                        <td className="px-4 py-1.5 text-right">{usd(s.estimatedCostUSD)}</td>
                      </tr>
                    );
                  })}
              </tbody>
            </table>
          </div>

          <CodePanel tabs={code} />
        </div>
      </div>
    </PlaygroundFrame>
  );
}

function TargetChip({ target, cooling }: { target: SimResult['candidates'][number]; cooling: boolean }) {
  return (
    <span
      className={cn(
        'inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 font-mono text-[11px]',
        target.source === 'primary' && 'border-fd-primary/40 bg-fd-primary/5',
        cooling && 'opacity-60',
      )}
      title={`${target.source}${target.byok ? ' · BYOK key' : ''}${cooling ? ' · in cooldown (tried last)' : ''}`}
    >
      {target.provider}
      <span className="text-fd-muted-foreground">{target.source === 'proxy' ? '(proxy)' : target.byok ? '(byok)' : ''}</span>
      {cooling && <Snowflake className="size-3 text-fd-info" />}
    </span>
  );
}

function goConfig(providers: SimProvider[], routing: SimRouting): CodeTab[] {
  const q = (s: string) => JSON.stringify(s);
  const list = (xs: string[]) => `[]string{${xs.map(q).join(', ')}}`;
  const routingFields = [
    routing.order.length && `\t\tOrder:     ${list(routing.order)},`,
    routing.only.length && `\t\tOnly:      ${list(routing.only)},`,
    routing.sort !== 'default' && `\t\tSort:      gateway.Sort${routing.sort[0].toUpperCase()}${routing.sort.slice(1)},`,
    routing.fallbacks.length && `\t\tFallbacks: ${list(routing.fallbacks)},`,
  ].filter(Boolean);
  const envKey: Record<string, string> = {
    openai: 'OPENAI_API_KEY',
    anthropic: 'ANTHROPIC_API_KEY',
    google: 'GEMINI_API_KEY',
    vercel: 'AI_GATEWAY_API_KEY',
  };
  const registered = providers.filter((p) => p.registered);
  const providerBlocks = registered
    .map(
      (p) => `\t\t{
\t\t\tName:      ${q(p.name)},
\t\t\tAPIKey:    os.Getenv(${q(envKey[p.name])}),${p.byok ? `\n\t\t\tBYOKKey:   os.Getenv("CUSTOMER_${p.name.toUpperCase()}_KEY"), // tried first` : ''}${p.name === 'vercel' ? `\n\t\t\tBaseURL:   gateway.DefaultVercelGatewayURL,` : ''}
\t\t\tCostPer1K: ${p.costPer1K},
\t\t},`,
    )
    .join('\n');

  const go = `gw := gateway.New(gateway.Config{
\tProviders: []gateway.ProviderConfig{
${providerBlocks}
\t},
\tRouting: gateway.RoutingOptions{
${routingFields.join('\n') || '\t\t// default routing'}
\t},
\tAllowBYOKFallback: ${routing.allowBYOKFallback},
\tCooldownDuration:  ${routing.cooldownSec} * time.Second,
})

// RoutedModel implements core.LLM and core.ToolLLM: pass it anywhere a model goes.
model := gw.Model(${q(routing.model)})
text, err := model.Generate(ctx, "Summarize today's incidents")`;

  const body = {
    model: routing.model,
    prompt: "Summarize today's incidents",
    gateway: {
      ...(routing.order.length ? { order: routing.order } : {}),
      ...(routing.only.length ? { only: routing.only } : {}),
      ...(routing.sort !== 'default' ? { sort: routing.sort } : {}),
      ...(routing.fallbacks.length ? { fallbacks: routing.fallbacks } : {}),
      ...(routing.allowBYOKFallback ? { allow_byok_fallback: true } : {}),
    },
  };

  return [
    { label: 'Go', lang: 'go', code: go },
    {
      label: 'TypeScript',
      lang: 'ts',
      code: `const res = await client.gateway.generate(${JSON.stringify(body, null, 2)});`,
    },
    {
      label: 'cURL',
      lang: 'bash',
      code: `curl -X POST http://localhost:8080/api/gateway/generate \\\n  -H 'Content-Type: application/json' \\\n  -d '${JSON.stringify(body)}'`,
    },
  ];
}

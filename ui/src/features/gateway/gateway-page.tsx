// Gateway: model providers, their health, latency and estimated cost.
// Charts use the categorical tokens and always offer the same data as a table.
import { Waypoints } from 'lucide-react';
import * as React from 'react';
import { Bar, BarChart, CartesianGrid, ResponsiveContainer, Tooltip as ChartTooltip, XAxis, YAxis } from 'recharts';
import { useCrumbs } from '@/app/breadcrumbs';
import { KpiRow, KpiTile, Page, PageBody, PageHeader, Section } from '@/components/console/page';
import { RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusPill, TonePill } from '@/components/console/status';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { Tooltip } from '@/components/ui/tooltip';
import { useGatewayProviders } from '@/data/ops';
import { count, duration, percent, tokens, usd } from '@/lib/format';
import type { GatewayProviderSummary } from '@/types/api';
import { RecentCalls } from './recent-calls';
import { providerHealth } from './health';

function MetricChart({ data, dataKey, format, label }: { data: GatewayProviderSummary[]; dataKey: 'avg_latency_ms' | 'estimated_cost_usd' | 'requests'; format: (n: number) => string; label: string }) {
  const rows = data.map((p) => ({ name: p.name, value: p.stats?.[dataKey] ?? 0, known: !!p.stats?.requests }));
  return (
    <figure className="flex flex-col gap-2" aria-label={label}>
      <div className="h-48 w-full" aria-hidden>
        <ResponsiveContainer width="100%" height="100%">
          <BarChart data={rows} margin={{ top: 8, right: 8, bottom: 0, left: 0 }}>
            <CartesianGrid vertical={false} stroke="var(--border)" />
            <XAxis dataKey="name" tickLine={false} axisLine={false} tick={{ fill: 'var(--muted-foreground)', fontSize: 11 }} />
            <YAxis tickLine={false} axisLine={false} width={56} tick={{ fill: 'var(--muted-foreground)', fontSize: 11 }} tickFormatter={(v: number) => format(v)} />
            <ChartTooltip
              cursor={{ fill: 'var(--accent)' }}
              contentStyle={{ background: 'var(--popover)', border: '1px solid var(--border)', borderRadius: 6, fontSize: 12, color: 'var(--popover-foreground)' }}
              formatter={(v) => [format(Number(v ?? 0)), label]}
            />
            <Bar dataKey="value" fill="var(--chart-1)" radius={[2, 2, 0, 0]} maxBarSize={40} />
          </BarChart>
        </ResponsiveContainer>
      </div>
      <table className="sr-only">
        <caption>{label}</caption>
        <tbody>
          {rows.map((r) => (
            <tr key={r.name}>
              <th scope="row">{r.name}</th>
              <td>{r.known ? format(r.value) : 'Unknown'}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </figure>
  );
}

function ProvidersTable({ providers }: { providers: GatewayProviderSummary[] }) {
  return (
    <div className="overflow-x-auto rounded-lg border border-border">
      <Table aria-label="Providers">
        <TableHeader>
          <TableRow>
            <TableHead>Provider</TableHead>
            <TableHead>Health</TableHead>
            <TableHead className="text-right">Priority</TableHead>
            <TableHead className="text-right">Requests</TableHead>
            <TableHead className="text-right">Success</TableHead>
            <TableHead className="text-right">Avg latency</TableHead>
            <TableHead className="text-right">Tokens</TableHead>
            <TableHead className="text-right">Est. cost</TableHead>
            <TableHead className="text-right">Per 1k</TableHead>
            <TableHead>Key</TableHead>
            <TableHead>Last error</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {providers.map((p) => {
            const h = providerHealth(p);
            const known = !!p.stats?.requests;
            const U = <span className="text-muted-foreground">Unknown</span>;
            return (
              <TableRow key={p.name}>
                <TableCell className="font-mono text-xs">{p.name}</TableCell>
                <TableCell>
                  <Tooltip content={h.reason}>
                    <span>
                      <StatusPill machine="health" value={h.value} dense />
                    </span>
                  </Tooltip>
                </TableCell>
                <TableCell className="text-right tabular-nums">{p.priority}</TableCell>
                <TableCell className="text-right tabular-nums">{count(p.stats?.requests) ?? U}</TableCell>
                <TableCell className="text-right tabular-nums">{percent(h.successRate) ?? U}</TableCell>
                <TableCell className="text-right tabular-nums">{known ? duration(p.stats.avg_latency_ms) : U}</TableCell>
                <TableCell className="text-right tabular-nums">
                  <Tooltip content={`${count(p.stats?.total_tokens) ?? 0} tokens`}>
                    <span>{known ? tokens(p.stats.total_tokens) : U}</span>
                  </Tooltip>
                </TableCell>
                <TableCell className="text-right tabular-nums">{known ? usd(p.stats.estimated_cost_usd) : U}</TableCell>
                <TableCell className="text-right tabular-nums">{usd(p.cost_per_1k) ?? U}</TableCell>
                <TableCell>{p.has_byok ? <TonePill tone="info">Own key</TonePill> : <TonePill tone="neutral">Server key</TonePill>}</TableCell>
                <TableCell className="max-w-[280px]">
                  {p.stats?.last_error ? (
                    <Tooltip content={p.stats.last_error}>
                      <span className="block truncate text-xs text-danger-text">{p.stats.last_error}</span>
                    </Tooltip>
                  ) : (
                    <span className="text-xs text-muted-foreground">None</span>
                  )}
                  {p.stats?.last_updated ? (
                    <span className="block text-2xs text-muted-foreground">
                      Updated <RelTime value={p.stats.last_updated} />
                    </span>
                  ) : null}
                </TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </div>
  );
}

export default function GatewayPage() {
  useCrumbs([{ label: 'Gateway' }]);
  const query = useGatewayProviders();
  const [view, setView] = React.useState<'chart' | 'table'>('chart');
  return (
    <Page>
      <PageHeader title="Gateway" subtitle="Model providers behind the gateway: health, latency, tokens and estimated cost since the server started." />
      <PageBody>
        <QueryState query={query} what="the gateway">
          {(providers) => {
            if (!providers.length)
              return <EmptyState icon={Waypoints}>No providers are registered. Set OPENAI_API_KEY, ANTHROPIC_API_KEY, GEMINI_API_KEY or AI_GATEWAY_API_KEY on the server.</EmptyState>;
            const reqs = providers.reduce((a, p) => a + (p.stats?.requests ?? 0), 0);
            const fails = providers.reduce((a, p) => a + (p.stats?.failures ?? 0), 0);
            const cost = providers.reduce((a, p) => a + (p.stats?.estimated_cost_usd ?? 0), 0);
            const toks = providers.reduce((a, p) => a + (p.stats?.total_tokens ?? 0), 0);
            const unhealthy = providers.filter((p) => ['down', 'degraded', 'cooling'].includes(providerHealth(p).value)).length;
            return (
              <div className="flex flex-col gap-6">
                <KpiRow>
                  <KpiTile label="Providers" value={count(providers.length)} sub={unhealthy ? `${unhealthy} degraded or down` : 'None degraded'} subTone={unhealthy ? 'warn' : undefined} />
                  <KpiTile label="Requests" value={count(reqs)} sub={reqs ? `${percent(fails / reqs, true)} failed` : 'No traffic yet'} subTone={fails ? 'danger' : undefined} />
                  <KpiTile label="Tokens" value={tokens(toks)} />
                  <KpiTile label="Estimated cost" value={usd(cost)} sub="Estimated from each provider's price per 1k tokens" />
                </KpiRow>
                <Section title="Providers">
                  <ProvidersTable providers={providers} />
                </Section>
                <Section title="Latency and cost" actions={<Segmented label="Show as" value={view} onValueChange={setView} items={[{ value: 'chart', label: 'Chart' }, { value: 'table', label: 'Table' }]} />}>
                  {view === 'chart' ? (
                    <div className="grid gap-6 lg:grid-cols-3">
                      <MetricChart data={providers} dataKey="avg_latency_ms" format={(n) => duration(n) ?? '0'} label="Average latency" />
                      <MetricChart data={providers} dataKey="estimated_cost_usd" format={(n) => usd(n) ?? '$0'} label="Estimated cost" />
                      <MetricChart data={providers} dataKey="requests" format={(n) => count(n) ?? '0'} label="Requests" />
                    </div>
                  ) : (
                    <ProvidersTable providers={providers} />
                  )}
                </Section>
              </div>
            );
          }}
        </QueryState>
        {/* Model calls come from traces, so they show even without registered providers. */}
        <RecentCalls className="mt-6" />
      </PageBody>
    </Page>
  );
}

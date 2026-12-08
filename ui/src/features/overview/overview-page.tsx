// Overview: is GoFlow healthy, how much is it doing, what failed, what is
// running now, and are the model providers answering.
import { Activity, ChartGantt, CircleCheckBig } from 'lucide-react';
import { Link } from 'react-router';
import { useCrumbs } from '@/app/breadcrumbs';
import { KindIcon } from '@/components/console/kinds';
import { KpiRow, KpiTile, Page, PageBody, PageHeader, Section } from '@/components/console/page';
import { RelTime } from '@/components/console/primitives';
import { EmptyState, UnavailableState } from '@/components/console/states';
import { StatusIcon, StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Tooltip } from '@/components/ui/tooltip';
import { useAgents, useDLQ, useEvents, useGatewayProviders, useHealth, useJobs, useQueueStats, useWorkflows } from '@/data/ops';
import { useTraces } from '@/data/traces';
import { isUnavailable } from '@/lib/api';
import { cn } from '@/lib/cn';
import { count, duration, percent } from '@/lib/format';
import { providerHealth } from '@/features/gateway/health';
import { TraceTable, tracesUnavailable } from '@/features/traces/traces-page';

function n(v: number | undefined | null): string {
  return v === undefined || v === null ? 'Unknown' : (count(v) ?? 'Unknown');
}

function RunningNow() {
  const workflows = useWorkflows();
  const agents = useAgents();
  const jobs = useJobs('running', 50);
  const items = [
    ...(workflows.data ?? []).filter((w) => w.status === 'running').map((w) => ({ kind: 'workflow', id: w.id, name: w.name ?? w.id, to: `/workflows/${encodeURIComponent(w.id)}`, since: w.started_at, sub: w.current_state })),
    ...(agents.data ?? []).filter((a) => a.status === 'running').map((a) => ({ kind: 'agent', id: a.id, name: a.id, to: `/agents/${encodeURIComponent(a.id)}`, since: a.last_run_at, sub: 'Running a task' })),
    ...(jobs.data ?? []).map((j) => ({ kind: 'job', id: j.id, name: j.type ?? j.name ?? j.id, to: `/queues/jobs/${encodeURIComponent(j.id)}`, since: j.created_at, sub: `Attempt ${j.attempts ?? 0} of ${j.max_retries ?? '?'}` })),
  ];
  if (workflows.isPending && agents.isPending && jobs.isPending) return null;
  if (!items.length) return <p className="text-sm text-muted-foreground">Nothing is running right now.</p>;
  return (
    <ul className="flex flex-col rounded-lg border border-border">
      {items.slice(0, 12).map((it) => (
        <li key={`${it.kind}-${it.id}`} className="border-b border-border last:border-b-0">
          <Link to={it.to} className="flex h-row items-center gap-3 px-3 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset">
            <StatusIcon glyph="live" tone="info" />
            <KindIcon kind={it.kind} />
            <span className="min-w-0 truncate font-medium">{it.name}</span>
            <span className="hidden truncate text-xs text-muted-foreground sm:inline">{it.sub}</span>
            <span className="ml-auto shrink-0 text-xs text-muted-foreground">
              <RelTime value={it.since} />
            </span>
          </Link>
        </li>
      ))}
    </ul>
  );
}

function GatewayHealth() {
  const providers = useGatewayProviders();
  if (providers.isPending) return null;
  if (providers.isError) return <p className="text-sm text-muted-foreground">Couldn't read the gateway.</p>;
  const list = providers.data ?? [];
  if (!list.length)
    return (
      <p className="text-sm text-muted-foreground">
        No model providers are registered. Set a provider key such as OPENAI_API_KEY on the server to route through the gateway.
      </p>
    );
  return (
    <div className="overflow-x-auto rounded-lg border border-border">
      <Table aria-label="Gateway providers">
        <TableHeader>
          <TableRow>
            <TableHead>Provider</TableHead>
            <TableHead>Health</TableHead>
            <TableHead className="text-right">Requests</TableHead>
            <TableHead className="text-right">Success</TableHead>
            <TableHead className="text-right">Avg latency</TableHead>
          </TableRow>
        </TableHeader>
        <TableBody>
          {list.map((p) => {
            const h = providerHealth(p);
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
                <TableCell className="text-right tabular-nums">{count(p.stats?.requests) ?? 'Unknown'}</TableCell>
                <TableCell className="text-right tabular-nums">{percent(h.successRate) ?? <span className="text-muted-foreground">Unknown</span>}</TableCell>
                <TableCell className="text-right tabular-nums">{p.stats?.requests ? duration(p.stats.avg_latency_ms) : <span className="text-muted-foreground">Unknown</span>}</TableCell>
              </TableRow>
            );
          })}
        </TableBody>
      </Table>
    </div>
  );
}

function RecentErrors() {
  const traces = useTraces({ status: 'error', window: '24h', limit: 8 });
  const dlq = useDLQ();
  const events = useEvents(undefined, 100);
  const failedEvents = (events.data ?? []).filter((e) => e.error || /fail|dead|error/i.test(e.type)).slice(0, 8);
  return (
    <div className="flex flex-col gap-4">
      {traces.isError && isUnavailable(traces.error) ? (
        <UnavailableState info={tracesUnavailable} error={traces.error} compact />
      ) : traces.data && traces.data.length ? (
        <div className="overflow-x-auto rounded-lg border border-border">
          <TraceTable traces={traces.data} compact />
        </div>
      ) : traces.data ? (
        <p className="flex items-center gap-2 text-sm text-muted-foreground">
          <StatusIcon glyph="check" tone="success" /> No traces with errors in the last 24 hours.
        </p>
      ) : null}
      {failedEvents.length ? (
        <ul className="flex flex-col rounded-lg border border-border" aria-label="Recent failure events">
          {failedEvents.map((e) => (
            <li key={e.id} className="flex min-h-row items-center gap-3 border-b border-border px-3 py-2 last:border-b-0">
              <StatusIcon glyph="x" tone="danger" />
              <span className="font-mono text-xs">{e.type}</span>
              <Link to={`/queues/jobs/${encodeURIComponent(e.job_id)}`} className="truncate text-sm text-primary-text hover:underline">
                {e.job_type || e.job_id}
              </Link>
              <span className="hidden min-w-0 flex-1 truncate text-xs text-muted-foreground md:inline">{e.error}</span>
              <span className="ml-auto shrink-0 text-xs text-muted-foreground">
                <RelTime value={e.timestamp} />
              </span>
            </li>
          ))}
        </ul>
      ) : null}
      {dlq.data && dlq.data.length ? (
        <p className="text-sm">
          <StatusIcon glyph="alert" tone="danger" className="mr-1.5 inline align-[-2px]" />
          {dlq.data.length === 1 ? '1 job is' : `${count(dlq.data.length)} jobs are`} in the dead-letter queue.{' '}
          <Link to="/queues?tab=dlq" className="text-primary-text hover:underline">
            Review dead letters
          </Link>
        </p>
      ) : null}
    </div>
  );
}

export function OverviewPage() {
  useCrumbs([{ label: 'Overview' }]);
  const health = useHealth();
  const stats = useQueueStats();
  const workflows = useWorkflows();
  const agents = useAgents();
  const traces = useTraces({ window: '1h', limit: 500 });
  const s = stats.data;
  const healthy = health.data?.status === 'ok';
  const runningWf = (workflows.data ?? []).filter((w) => w.status === 'running').length;
  const runningAgents = (agents.data ?? []).filter((a) => a.status === 'running').length;
  const failedWf = (workflows.data ?? []).filter((w) => w.status === 'failed').length;
  const tracesHour = traces.data;
  const traceErrors = tracesHour?.filter((t) => t.errors > 0).length;
  const runningTotal = (s?.running ?? s?.processing ?? 0) + runningWf + runningAgents;

  return (
    <Page>
      <PageHeader
        title="Overview"
        subtitle="Is GoFlow healthy, what is it doing, and what needs you."
        actions={
          <Button variant="outline" size="sm" asChild>
            <Link to="/traces?status=error">
              <ChartGantt /> Traces with errors
            </Link>
          </Button>
        }
      />
      <PageBody className="flex flex-col gap-6">
        <KpiRow>
          <KpiTile
            label="Health"
            loading={health.isPending}
            value={
              <span className="flex items-center gap-2 text-2xl">
                <StatusIcon glyph={health.isError ? 'x' : healthy ? 'check' : 'unknown'} tone={health.isError ? 'danger' : healthy ? 'success' : 'neutral'} size={20} />
                {health.isError ? 'Down' : healthy ? 'Healthy' : 'Unknown'}
              </span>
            }
            sub={health.isError ? 'GET /health failed' : 'GET /health'}
            subTone={health.isError ? 'danger' : undefined}
          />
          <KpiTile label="Running now" loading={stats.isPending && workflows.isPending} value={count(runningTotal)} sub={`${n(s?.running ?? s?.processing)} jobs · ${count(runningWf)} workflows · ${count(runningAgents)} agents`} />
          <KpiTile label="Queued" loading={stats.isPending} value={n(s?.pending)} sub={s ? `${n(s.workers_active)} workers active` : undefined} to="/queues?status=pending" />
          <KpiTile
            label="Completed"
            loading={stats.isPending}
            value={n(s?.completed_24h ?? s?.completed)}
            sub={tracesHour ? `${count(tracesHour.length)} traces in the last hour` : 'Trace count unknown'}
            to="/queues?status=completed"
          />
          <KpiTile
            label="Failures"
            loading={stats.isPending}
            value={n((s?.failed_24h ?? s?.failed ?? 0) + failedWf)}
            sub={s ? `${n(s.failed_24h ?? s.failed)} jobs · ${count(failedWf)} workflows · ${n(s.dlq_size)} dead letters` : undefined}
            subTone={s && (s.dlq_size > 0 || (s.failed_24h ?? s.failed) > 0) ? 'danger' : undefined}
            to="/queues?tab=dlq"
          />
          <KpiTile
            label="Traces with errors"
            loading={traces.isPending}
            value={traceErrors === undefined ? 'Unknown' : count(traceErrors)}
            sub={traces.isError ? (isUnavailable(traces.error) ? 'Tracing is not enabled' : "Couldn't read traces") : 'In the last hour'}
            subTone={traceErrors ? 'danger' : undefined}
            to="/traces?status=error"
          />
        </KpiRow>
        <div className="grid gap-6 xl:grid-cols-2">
          <Section title="Running now" actions={<Activity className="size-4 text-muted-foreground" aria-hidden />}>
            <RunningNow />
          </Section>
          <Section
            title="Gateway providers"
            actions={
              <Button variant="ghost" size="sm" asChild>
                <Link to="/gateway">Open gateway</Link>
              </Button>
            }
          >
            <GatewayHealth />
          </Section>
        </div>
        <Section
          title="Recent errors"
          actions={
            <Button variant="ghost" size="sm" asChild>
              <Link to="/traces?status=error&window=24h">All errors</Link>
            </Button>
          }
        >
          <RecentErrors />
        </Section>
        <RecentEvents />
      </PageBody>
    </Page>
  );
}

function RecentEvents() {
  const events = useEvents(undefined, 20);
  if (events.isError && isUnavailable(events.error)) return null;
  return (
    <Section title="Recent events">
      {events.data && events.data.length ? (
        <ol className="flex flex-col rounded-lg border border-border font-mono text-xs" role="log" aria-live="off">
          {events.data.map((e) => (
            <li key={e.id} className="flex h-8 items-center gap-3 border-b border-border px-3 last:border-b-0">
              <span className="w-20 shrink-0 text-muted-foreground tabular-nums">
                <RelTime value={e.timestamp} mode="clock" />
              </span>
              <span className={cn('w-40 shrink-0 truncate', e.error || /fail|dead/.test(e.type) ? 'text-danger-text' : 'text-foreground')}>{e.type}</span>
              <Link to={`/queues/jobs/${encodeURIComponent(e.job_id)}`} className="min-w-0 truncate text-primary-text hover:underline">
                {e.job_type || e.job_id}
              </Link>
            </li>
          ))}
        </ol>
      ) : events.data ? (
        <EmptyState icon={CircleCheckBig} className="pt-8">
          No events yet. Jobs and workflows record their events here as they run.
        </EmptyState>
      ) : null}
    </Section>
  );
}

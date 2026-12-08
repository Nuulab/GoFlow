import { CalendarClock, Inbox, Layers, RotateCcw, Trash2 } from 'lucide-react';
import * as React from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { useKeys } from '@/app/shortcuts';
import { KpiRow, KpiTile, Page, PageHeader } from '@/components/console/page';
import { RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { ConfirmDialog } from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { Tooltip } from '@/components/ui/tooltip';
import { useDLQ, useDLQActions, useJobs, useQueueStats, useRetryJob, useScheduledJobs } from '@/data/ops';
import { errorMessage } from '@/lib/api';
import { count, shortId } from '@/lib/format';
import type { DLQEntry, Job } from '@/types/api';

const jobStatuses = ['all', 'pending', 'running', 'completed', 'failed'] as const;

function JobsTable({ jobs }: { jobs: Job[] }) {
  const navigate = useNavigate();
  const retry = useRetryJob();
  const [focus, setFocus] = React.useState(0);
  const refs = React.useRef<(HTMLTableRowElement | null)[]>([]);
  const move = (d: number) => {
    const i = Math.max(0, Math.min(jobs.length - 1, focus + d));
    setFocus(i);
    refs.current[i]?.focus();
  };
  useKeys({ j: () => move(1), k: () => move(-1) });
  return (
    <Table aria-label="Jobs">
      <TableHeader>
        <TableRow>
          <TableHead className="w-[120px]">Status</TableHead>
          <TableHead>Type</TableHead>
          <TableHead className="hidden md:table-cell">Job</TableHead>
          <TableHead className="w-[90px] text-right">Attempts</TableHead>
          <TableHead className="hidden w-[80px] text-right sm:table-cell">Priority</TableHead>
          <TableHead className="hidden w-[120px] sm:table-cell">Created</TableHead>
          <TableHead className="w-[88px]">
            <span className="sr-only">Actions</span>
          </TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {jobs.map((j, i) => {
          const to = `/queues/jobs/${encodeURIComponent(j.id)}`;
          return (
            <TableRow
              key={j.id}
              ref={(el) => {
                refs.current[i] = el;
              }}
              tabIndex={i === focus ? 0 : -1}
              onFocus={() => setFocus(i)}
              onClick={() => navigate(to)}
              onKeyDown={(e) => e.key === 'Enter' && e.target === e.currentTarget && navigate(to)}
              className="cursor-pointer outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
            >
              <TableCell>
                <StatusPill machine="job" value={j.status} dense />
              </TableCell>
              <TableCell className="font-mono text-xs">{j.type ?? j.name ?? 'Unknown'}</TableCell>
              <TableCell className="hidden md:table-cell">
                <Tooltip content={j.id}>
                  <span className="font-mono text-xs text-muted-foreground">{shortId(j.id, 10)}</span>
                </Tooltip>
              </TableCell>
              <TableCell className="text-right tabular-nums">
                {j.attempts ?? 0}
                <span className="text-muted-foreground"> / {j.max_retries ?? '?'}</span>
              </TableCell>
              <TableCell className="hidden text-right tabular-nums sm:table-cell">{j.priority ?? <span className="text-muted-foreground">None</span>}</TableCell>
              <TableCell className="hidden text-muted-foreground sm:table-cell">
                <RelTime value={j.created_at} />
              </TableCell>
              <TableCell className="text-right">
                {j.status === 'failed' ? (
                  <Button
                    size="xs"
                    variant="secondary"
                    loading={retry.isPending && retry.variables === j.id}
                    onClick={(e) => {
                      e.stopPropagation();
                      retry.mutate(j.id, { onSuccess: () => toast.success(`Retried ${j.type ?? 'job'}`), onError: (err) => toast.error("Couldn't retry the job", { description: errorMessage(err) }) });
                    }}
                  >
                    Retry
                  </Button>
                ) : null}
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

function JobsTab() {
  const [params, setParams] = useSearchParams();
  const status = (params.get('status') ?? 'all') as (typeof jobStatuses)[number];
  const [q, setQ] = React.useState('');
  const query = useJobs(status);
  return (
    <>
      <div className="flex flex-wrap items-center gap-3 border-b border-border px-page py-2">
        <Segmented
          label="Job status"
          value={status}
          onValueChange={(v) => setParams((p) => {
            const n = new URLSearchParams(p);
            if (v === 'all') n.delete('status');
            else n.set('status', v);
            return n;
          }, { replace: true })}
          items={jobStatuses.map((s) => ({ value: s, label: s === 'all' ? 'All' : s.charAt(0).toUpperCase() + s.slice(1) }))}
        />
        <Input data-page-search aria-label="Search jobs by type or id" placeholder="Search" value={q} onChange={(e) => setQ(e.target.value)} className="h-7 w-48" />
      </div>
      <QueryState query={query} what="jobs" unavailable={{ what: 'The queue', enable: 'Configure a queue on the server so jobs are recorded at /api/jobs.' }}>
        {(jobs) => {
          const shown = q ? jobs.filter((j) => `${j.type} ${j.name} ${j.id}`.toLowerCase().includes(q.toLowerCase())) : jobs;
          if (!jobs.length)
            return <EmptyState icon={Layers}>{status === 'all' ? 'No jobs yet. Enqueue one with the SDK, the CLI or POST /api/queue/enqueue.' : `No ${status} jobs.`}</EmptyState>;
          if (!shown.length) return <EmptyState icon={Layers}>No jobs match “{q}”.</EmptyState>;
          return <JobsTable jobs={shown} />;
        }}
      </QueryState>
    </>
  );
}

function DLQTab() {
  const query = useDLQ();
  const { retry, retryAll, purge } = useDLQActions();
  const [confirmPurge, setConfirmPurge] = React.useState(false);
  const navigate = useNavigate();
  const entries = query.data ?? [];
  return (
    <>
      <div className="flex flex-wrap items-center gap-2 border-b border-border px-page py-2">
        <span className="text-sm text-muted-foreground">{count(entries.length)} jobs exhausted their retries.</span>
        <div className="ml-auto flex gap-2">
          <Button
            size="sm"
            variant="outline"
            disabled={!entries.length}
            loading={retryAll.isPending}
            onClick={() =>
              retryAll.mutate(undefined, {
                onSuccess: (r) => toast.success(`Moved ${count(r?.count ?? entries.length)} jobs back to the queue`),
                onError: (e) => toast.error("Couldn't retry the dead letters", { description: errorMessage(e) }),
              })
            }
          >
            <RotateCcw /> Retry all
          </Button>
          <Button size="sm" variant="outline" className="text-danger-text" disabled={!entries.length} onClick={() => setConfirmPurge(true)}>
            <Trash2 /> Purge
          </Button>
        </div>
      </div>
      <QueryState query={query} what="dead letters" unavailable={{ what: 'The dead-letter queue', enable: 'Configure a DLQ on the server to keep jobs that exhaust their retries.' }}>
        {(list: DLQEntry[]) =>
          list.length === 0 ? (
            <EmptyState icon={Inbox}>No dead letters. Jobs land here when they exhaust their retries.</EmptyState>
          ) : (
            <Table aria-label="Dead letters">
              <TableHeader>
                <TableRow>
                  <TableHead>Type</TableHead>
                  <TableHead className="hidden md:table-cell">Job</TableHead>
                  <TableHead>Error</TableHead>
                  <TableHead className="w-[80px] text-right">Attempts</TableHead>
                  <TableHead className="hidden w-[120px] sm:table-cell">Failed</TableHead>
                  <TableHead className="w-[80px]">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {list.map((d) => {
                  const id = d.id ?? d.job?.id;
                  return (
                    <TableRow key={id} className="cursor-pointer hover:bg-accent" onClick={() => id && navigate(`/queues/jobs/${encodeURIComponent(id)}`)}>
                      <TableCell className="font-mono text-xs">{d.name ?? d.job?.type ?? 'Unknown'}</TableCell>
                      <TableCell className="hidden md:table-cell">
                        <span className="font-mono text-xs text-muted-foreground">{shortId(id, 10)}</span>
                      </TableCell>
                      <TableCell className="max-w-0">
                        <Tooltip content={d.error}>
                          <span className="block truncate text-danger-text">{d.error || 'No error recorded'}</span>
                        </Tooltip>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">{d.attempts}</TableCell>
                      <TableCell className="hidden text-muted-foreground sm:table-cell">
                        <RelTime value={d.failed_at} />
                      </TableCell>
                      <TableCell className="text-right">
                        <Button
                          size="xs"
                          variant="secondary"
                          loading={retry.isPending && retry.variables === id}
                          onClick={(e) => {
                            e.stopPropagation();
                            if (id) retry.mutate(id, { onSuccess: () => toast.success('Moved the job back to the queue'), onError: (err) => toast.error("Couldn't retry", { description: errorMessage(err) }) });
                          }}
                        >
                          Retry
                        </Button>
                      </TableCell>
                    </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )
        }
      </QueryState>
      <ConfirmDialog
        open={confirmPurge}
        onOpenChange={setConfirmPurge}
        title={`Purge ${count(entries.length)} dead letters?`}
        description="Every job in the dead-letter queue is deleted. This can't be undone."
        confirmLabel="Purge dead letters"
        cancelLabel="Keep them"
        destructive
        loading={purge.isPending}
        onConfirm={() =>
          purge.mutate(undefined, {
            onSuccess: () => {
              toast.success('Purged the dead-letter queue');
              setConfirmPurge(false);
            },
            onError: (e) => toast.error("Couldn't purge", { description: errorMessage(e) }),
          })
        }
      />
    </>
  );
}

function ScheduledTab() {
  const query = useScheduledJobs();
  return (
    <QueryState
      query={query}
      what="scheduled jobs"
      unavailable={{
        what: 'Scheduled jobs',
        enable: 'This server keeps delayed jobs inside the queue but does not list them yet. Expose GET /api/queue/scheduled to see them here.',
      }}
    >
      {(jobs) =>
        jobs.length === 0 ? (
          <EmptyState icon={CalendarClock}>No scheduled jobs. Jobs enqueued with a delay wait here until they are due.</EmptyState>
        ) : (
          <Table aria-label="Scheduled jobs">
            <TableHeader>
              <TableRow>
                <TableHead>Type</TableHead>
                <TableHead>Job</TableHead>
                <TableHead>Runs</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {jobs.map((j) => (
                <TableRow key={j.id}>
                  <TableCell className="font-mono text-xs">{j.type ?? j.name}</TableCell>
                  <TableCell className="font-mono text-xs text-muted-foreground">{shortId(j.id, 10)}</TableCell>
                  <TableCell>
                    <RelTime value={j.run_at} mode="date" />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )
      }
    </QueryState>
  );
}

export function QueuesPage() {
  useCrumbs([{ label: 'Queues' }]);
  const [params, setParams] = useSearchParams();
  const tab = (params.get('tab') ?? 'jobs') as 'jobs' | 'dlq' | 'scheduled';
  const stats = useQueueStats();
  const s = stats.data;
  const n = (v: number | undefined) => (v === undefined ? 'Unknown' : (count(v) ?? 'Unknown'));
  return (
    <Page>
      <PageHeader
        title="Queues"
        subtitle="Jobs, dead letters and scheduled jobs on this server."
        toolbar={
          <Segmented
            label="Queue view"
            value={tab}
            onValueChange={(v) => setParams(v === 'jobs' ? {} : { tab: v }, { replace: true })}
            items={[
              { value: 'jobs', label: 'Jobs' },
              { value: 'dlq', label: 'Dead letters', count: s?.dlq_size },
              { value: 'scheduled', label: 'Scheduled' },
            ]}
          />
        }
      />
      <div className="min-h-0 flex-1 overflow-auto">
        <div className="px-page py-4">
          <KpiRow>
            <KpiTile label="Pending" value={n(s?.pending)} loading={stats.isPending} to="/queues?status=pending" />
            <KpiTile label="Running" value={n(s?.running ?? s?.processing)} loading={stats.isPending} to="/queues?status=running" />
            <KpiTile label="Completed" value={n(s?.completed_24h ?? s?.completed)} loading={stats.isPending} to="/queues?status=completed" />
            <KpiTile label="Failed" value={n(s?.failed_24h ?? s?.failed)} loading={stats.isPending} subTone={s?.failed ? 'danger' : undefined} sub={s?.failed ? 'Retry from the job or the dead letters' : undefined} to="/queues?status=failed" />
            <KpiTile label="Dead letters" value={n(s?.dlq_size)} loading={stats.isPending} subTone={s?.dlq_size ? 'danger' : undefined} sub={s?.dlq_size ? 'Exhausted their retries' : undefined} to="/queues?tab=dlq" />
            <KpiTile label="Workers" value={n(s?.workers_active)} loading={stats.isPending} sub={s ? `Throughput ${count(s.throughput) ?? 'unknown'}/s` : undefined} />
          </KpiRow>
        </div>
        {stats.isError ? <p className="px-page pb-2 text-sm text-muted-foreground">Couldn't read queue stats. {errorMessage(stats.error)}</p> : null}
        {tab === 'jobs' ? <JobsTab /> : tab === 'dlq' ? <DLQTab /> : <ScheduledTab />}
      </div>
    </Page>
  );
}

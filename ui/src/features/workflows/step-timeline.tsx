// The steps of a workflow run, from its trace: one row per step in the order
// the engine ran them, with a bar on the run's time axis, retries, waits
// (signals, approvals, hooks, sleeps), errors, input and output, and the
// agents, tools and model calls inside each step.
import { ChartGantt, ChevronRight, Hourglass, RotateCcw, Undo2 } from 'lucide-react';
import * as React from 'react';
import { Link } from 'react-router';
import { KindIcon, kindLabel } from '@/components/console/kinds';
import { MonoBlock } from '@/components/console/primitives';
import { TraceSummaryLine } from '@/components/console/record-trace';
import { StatusIcon, StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { Tooltip } from '@/components/ui/tooltip';
import { useTrace, useTraceFor } from '@/data/traces';
import { errorMessage, isUnavailable } from '@/lib/api';
import { cn } from '@/lib/cn';
import { count, duration } from '@/lib/format';
import { traceLink, tracesFor } from '@/lib/links';
import { usageTotals, workflowRunTrace, type StepNode, type WorkflowRunTrace } from '@/lib/trace-analysis';
import { spanEndMs, spanStartMs } from '@/lib/trace-tree';
import { statusOf, toneFill } from '@/status/status-map';
import type { SpanData } from '@/types/api';

function Bar({ node, run }: { node: StepNode; run: WorkflowRunTrace }) {
  const total = Math.max(1, run.endMs - run.startMs);
  const pct = (ms: number) => Math.min(100, Math.max(0, ((ms - run.startMs) / total) * 100));
  const s = statusOf('span', node.span.status);
  const left = pct(node.startMs);
  const width = Math.max(0.8, pct(node.endMs) - left);
  return (
    <span className="relative block h-4" aria-hidden>
      <span className={cn('absolute top-1 h-2 rounded-sm', toneFill[s.tone], node.open && 'running-stripe animate-stripe')} style={{ left: `${left}%`, width: `${width}%` }} />
      {node.waits.map((w, i) => {
        const wl = pct(w.startMs);
        const ww = Math.max(0.6, pct(w.endMs ?? node.endMs) - wl);
        return <span key={i} className="absolute top-0.5 h-3 rounded-sm border border-warn bg-warn-subtle" style={{ left: `${wl}%`, width: `${ww}%` }} />;
      })}
      {node.retries.map((r, i) => {
        const t = Date.parse(r.time);
        return Number.isFinite(t) ? <span key={i} className="absolute top-0 h-4 w-0.5 bg-warn" style={{ left: `${pct(t)}%` }} /> : null;
      })}
    </span>
  );
}

function attrText(v: unknown): string {
  if (v === undefined || v === null) return '';
  return typeof v === 'object' ? JSON.stringify(v) : String(v);
}

function WorkList({ work, traceId }: { work: SpanData[]; traceId: string }) {
  if (!work.length) return null;
  const shown = work.slice(0, 12);
  return (
    <div className="flex flex-col gap-1">
      <h4 className="text-xs font-medium text-muted-foreground">Inside this step</h4>
      <ul className="flex flex-col">
        {shown.map((w) => {
          const d = w.end ? spanEndMs(w, Date.now()) - spanStartMs(w) : undefined;
          return (
            <li key={w.span_id}>
              <Link to={traceLink(traceId, w.span_id)} className="flex h-7 items-center gap-2 rounded-sm px-1 text-xs outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring">
                <KindIcon kind={w.kind} className="size-3.5" />
                <span className="sr-only">{kindLabel(w.kind)}</span>
                <span className={cn('min-w-0 truncate', w.status === 'error' && 'text-danger-text')}>{w.name}</span>
                <StatusPill machine="span" value={w.status} dense className="ml-auto" />
                <span className="w-16 shrink-0 text-right text-muted-foreground tabular-nums">{duration(d) ?? (w.status === 'running' ? 'running' : '')}</span>
              </Link>
            </li>
          );
        })}
      </ul>
      {work.length > shown.length ? <p className="px-1 text-xs text-muted-foreground">and {work.length - shown.length} more in the trace.</p> : null}
    </div>
  );
}

function StepDetail({ node, traceId, run }: { node: StepNode; traceId: string; run: WorkflowRunTrace }) {
  const u = usageTotals(node.work);
  return (
    <div className="flex flex-col gap-3 border-t border-border py-3 pr-2 pl-8">
      <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 text-xs sm:grid-cols-[auto_1fr_auto_1fr]">
        <dt className="text-muted-foreground">Starts at</dt>
        <dd className="tabular-nums">+{duration(node.startMs - run.startMs) ?? '0 ms'}</dd>
        <dt className="text-muted-foreground">Duration</dt>
        <dd className="tabular-nums">
          {duration(node.endMs - node.startMs) ?? 'Unknown'}
          {node.open ? ' so far' : ''}
        </dd>
        {node.type ? (
          <>
            <dt className="text-muted-foreground">Type</dt>
            <dd className="font-mono">{node.type}</dd>
          </>
        ) : null}
        {run.executions.length > 1 ? (
          <>
            <dt className="text-muted-foreground">Execution</dt>
            <dd className="tabular-nums">
              {node.execution} of {run.executions.length}
            </dd>
          </>
        ) : null}
        {u.calls ? (
          <>
            <dt className="text-muted-foreground">Model calls</dt>
            <dd className="tabular-nums">
              {u.calls} · {count(u.tokensIn)} in · {count(u.tokensOut)} out
            </dd>
          </>
        ) : null}
      </dl>
      {node.span.error ? <MonoBlock value={node.span.error} wrap label="Step error" className="bg-danger-subtle" /> : null}
      {node.retries.length ? (
        <div className="flex flex-col gap-1">
          <h4 className="text-xs font-medium text-muted-foreground">Retries</h4>
          <ol className="flex flex-col gap-0.5 text-xs">
            {node.retries.map((r, i) => (
              <li key={i} className="flex flex-wrap gap-x-3">
                <span className="text-muted-foreground tabular-nums">+{duration(Date.parse(r.time) - node.startMs) ?? '?'}</span>
                <span className="font-medium text-warn-text">{r.name}</span>
                {Object.entries(r.attrs ?? {}).map(([k, v]) => (
                  <span key={k} className="font-mono text-muted-foreground">
                    {k}={attrText(v)}
                  </span>
                ))}
              </li>
            ))}
          </ol>
        </div>
      ) : null}
      {node.waits.length ? (
        <div className="flex flex-col gap-1">
          <h4 className="text-xs font-medium text-muted-foreground">Waits</h4>
          <ol className="flex flex-col gap-0.5 text-xs">
            {node.waits.map((w, i) => (
              <li key={i} className="flex flex-wrap gap-x-3">
                <span className="font-medium">{w.name}</span>
                <span className="tabular-nums">{w.endMs ? `waited ${duration(w.endMs - w.startMs)}` : 'still waiting'}</span>
                {w.resolvedBy ? <span className="text-muted-foreground">ended by {w.resolvedBy}</span> : null}
                {Object.entries(w.attrs ?? {}).map(([k, v]) => (
                  <span key={k} className="font-mono text-muted-foreground">
                    {k}={attrText(v)}
                  </span>
                ))}
              </li>
            ))}
          </ol>
        </div>
      ) : null}
      {node.span.input || node.span.output ? (
        <div className="grid gap-3 lg:grid-cols-2">
          <div className="flex min-w-0 flex-col gap-1">
            <h4 className="text-xs font-medium text-muted-foreground">Input</h4>
            <MonoBlock value={node.span.input} json label={`${node.name} input`} maxHeight="max-h-48" />
          </div>
          <div className="flex min-w-0 flex-col gap-1">
            <h4 className="text-xs font-medium text-muted-foreground">Output</h4>
            <MonoBlock value={node.span.output} json label={`${node.name} output`} maxHeight="max-h-48" emptyText={node.open ? 'Not recorded yet' : 'Not recorded'} />
          </div>
        </div>
      ) : null}
      <WorkList work={node.work} traceId={traceId} />
      {node.children.length ? (
        <div className="flex flex-col gap-1">
          <h4 className="text-xs font-medium text-muted-foreground">Nested steps</h4>
          <StepList steps={node.children} traceId={traceId} run={run} nested />
        </div>
      ) : null}
      <div>
        <Button variant="ghost" size="xs" asChild>
          <Link to={traceLink(traceId, node.span.span_id)}>
            <ChartGantt /> Show in trace
          </Link>
        </Button>
      </div>
    </div>
  );
}

function StepRow({ node, traceId, run, open, onToggle }: { node: StepNode; traceId: string; run: WorkflowRunTrace; open: boolean; onToggle: () => void }) {
  const s = statusOf('span', node.span.status);
  const d = duration(node.endMs - node.startMs);
  const waited = node.waits.reduce((a, w) => a + ((w.endMs ?? node.endMs) - w.startMs), 0);
  const id = `step-${node.span.span_id}`;
  return (
    <li className={cn('border-b border-border last:border-b-0', node.span.status === 'error' && 'shadow-[inset_2px_0_0_var(--danger)]')}>
      <button
        type="button"
        aria-expanded={open}
        aria-controls={id}
        onClick={onToggle}
        aria-label={`${node.name}: ${s.label}${node.open ? ', still running' : ''}, ${d ?? 'unknown duration'}${node.retries.length ? `, ${node.retries.length} ${node.retries.length === 1 ? 'retry' : 'retries'}` : ''}${node.waits.length ? `, waited ${duration(waited)}` : ''}`}
        className="grid min-h-9 w-full grid-cols-[16px_minmax(0,1fr)_64px] items-center gap-2 px-1 py-1 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset sm:grid-cols-[16px_minmax(0,14rem)_minmax(0,1fr)_72px]"
      >
        <ChevronRight className={cn('size-3.5 text-muted-foreground transition-transform duration-100', open && 'rotate-90')} strokeWidth={1.5} aria-hidden />
        <span className="flex min-w-0 items-center gap-1.5">
          <StatusIcon glyph={s.glyph} tone={s.tone} size={12} />
          {node.index !== undefined ? <span className="text-xs text-subtle-foreground tabular-nums">{node.index + 1}</span> : null}
          <span className={cn('truncate font-mono text-xs font-medium', node.span.status === 'error' && 'text-danger-text')}>{node.name}</span>
          {node.type && node.type !== 'action' ? <span className="hidden shrink-0 rounded-sm bg-muted px-1 text-2xs text-muted-foreground sm:inline">{node.type}</span> : null}
          {node.compensation ? (
            <Tooltip content="Compensation: undoes an earlier step after a failure">
              <Undo2 className="size-3.5 shrink-0 text-warn-text" aria-hidden />
            </Tooltip>
          ) : null}
          {node.retries.length ? (
            <span className="inline-flex shrink-0 items-center gap-0.5 text-2xs text-warn-text tabular-nums" aria-hidden>
              <RotateCcw className="size-3" /> {node.retries.length}
            </span>
          ) : null}
          {node.waits.length ? (
            <span className="inline-flex shrink-0 items-center gap-0.5 text-2xs text-muted-foreground tabular-nums" aria-hidden>
              <Hourglass className="size-3" /> {duration(waited)}
            </span>
          ) : null}
        </span>
        <span className="col-span-3 row-start-2 sm:col-span-1 sm:row-start-1 sm:col-start-3">
          <Bar node={node} run={run} />
        </span>
        <span className="text-right text-xs text-muted-foreground tabular-nums sm:col-start-4">
          {d ?? '?'}
          {node.open ? '…' : ''}
        </span>
      </button>
      {open ? (
        <div id={id}>
          <StepDetail node={node} traceId={traceId} run={run} />
        </div>
      ) : null}
    </li>
  );
}

function StepList({ steps, traceId, run, nested }: { steps: StepNode[]; traceId: string; run: WorkflowRunTrace; nested?: boolean }) {
  const [open, setOpen] = React.useState<Set<string>>(() => new Set(nested ? [] : steps.filter((s) => s.span.status === 'error').map((s) => s.span.span_id)));
  return (
    <ol aria-label={nested ? 'Nested steps' : 'Steps'} className={cn('flex flex-col', !nested && 'rounded-lg border border-border bg-card')}>
      {steps.map((n, i) => {
        const prev = steps[i - 1];
        return (
          <React.Fragment key={n.span.span_id}>
            {!nested && run.executions.length > 1 && (!prev || prev.execution !== n.execution) ? (
              <li className="border-b border-border bg-muted px-2 py-1 text-xs text-muted-foreground" aria-hidden>
                {n.execution === 1 ? 'First execution' : `Resumed, execution ${n.execution}`}
              </li>
            ) : null}
            <StepRow
              node={n}
              traceId={traceId}
              run={run}
              open={open.has(n.span.span_id)}
              onToggle={() =>
                setOpen((prevSet) => {
                  const next = new Set(prevSet);
                  if (next.has(n.span.span_id)) next.delete(n.span.span_id);
                  else next.add(n.span.span_id);
                  return next;
                })
              }
            />
          </React.Fragment>
        );
      })}
    </ol>
  );
}

function Legend() {
  return (
    <p className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground" aria-hidden>
      <span className="inline-flex items-center gap-1.5">
        <span className="h-2 w-4 rounded-sm bg-success" /> Step
      </span>
      <span className="inline-flex items-center gap-1.5">
        <span className="h-3 w-4 rounded-sm border border-warn bg-warn-subtle" /> Waiting
      </span>
      <span className="inline-flex items-center gap-1.5">
        <span className="h-3 w-0.5 bg-warn" /> Retry
      </span>
    </p>
  );
}

/** The step timeline of one run, from a trace the caller already has. */
export function StepTimelineView({ spans, traceId, runId }: { spans: SpanData[]; traceId: string; runId: string }) {
  const run = React.useMemo(() => workflowRunTrace(spans, runId), [spans, runId]);
  if (!run.steps.length) {
    return (
      <p className="text-sm text-muted-foreground">
        {run.executions.some((e) => e.status === 'running') ? 'No step has started yet.' : 'The trace of this run has no step spans.'}{' '}
        <Link to={traceLink(traceId)} className="text-primary-text underline-offset-2 hover:underline">
          Open the trace
        </Link>
      </p>
    );
  }
  const retries = run.steps.reduce((a, s) => a + s.retries.length, 0);
  const failed = run.steps.filter((s) => s.span.status === 'error').length;
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-xs text-muted-foreground tabular-nums">
          {count(run.steps.length)} step{run.steps.length === 1 ? '' : 's'}
          {failed ? <span className="text-danger-text"> · {failed} failed</span> : null}
          {retries ? ` · ${retries} ${retries === 1 ? 'retry' : 'retries'}` : ''}
          {run.executions.length > 1 ? ` · resumed ${run.executions.length - 1} time${run.executions.length === 2 ? '' : 's'}` : ''} · total {duration(run.endMs - run.startMs)}
        </p>
        <Legend />
      </div>
      <StepList steps={run.steps} traceId={traceId} run={run} />
    </div>
  );
}

/** Finds the run's trace (attr run_id) and shows its steps; live while the run is running. */
export function StepTimeline({ runId, live }: { runId: string; live: boolean }) {
  const found = useTraceFor('workflow', runId, { live });
  const traceId = found.data?.[0]?.trace_id;
  const trace = useTrace(traceId ?? '', { enabled: !!traceId, refetchInterval: live ? 2_000 : false });

  if (found.isPending || (traceId && trace.isPending)) {
    return (
      <div className="flex flex-col gap-2" aria-busy="true" aria-label="Loading steps">
        {Array.from({ length: 4 }, (_, i) => (
          <Skeleton key={i} className="h-8 w-full" />
        ))}
      </div>
    );
  }
  const err = found.error ?? trace.error;
  if (err) {
    return <p className="text-sm text-muted-foreground">{isUnavailable(err) ? 'Steps come from the run’s trace, and tracing is not enabled on this server.' : `Couldn't load the run's trace. ${errorMessage(err)}`}</p>;
  }
  if (!traceId || !trace.data) {
    return (
      <p className="text-sm text-muted-foreground">
        No trace mentions this run yet{live ? '. Steps appear as they start.' : '. Traces are kept in memory, so older runs may have been dropped.'}{' '}
        <Link to={tracesFor('workflow', runId)} className="text-primary-text underline-offset-2 hover:underline">
          Search traces
        </Link>
      </p>
    );
  }
  const spans = trace.data.spans ?? [];
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <TraceSummaryLine spans={spans} />
        <Button variant="outline" size="xs" asChild>
          <Link to={traceLink(traceId)}>
            <ChartGantt /> Open trace
          </Link>
        </Button>
      </div>
      <StepTimelineView spans={spans} traceId={traceId} runId={runId} />
      {found.data && found.data.length > 1 ? (
        <p className="text-xs text-muted-foreground">
          {found.data.length} traces mention this run; showing the newest.{' '}
          <Link to={tracesFor('workflow', runId)} className="text-primary-text underline-offset-2 hover:underline">
            See all
          </Link>
        </p>
      ) : null}
    </div>
  );
}

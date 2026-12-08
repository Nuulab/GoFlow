// The trace of a record, inline on its page: a summary (status, duration,
// spans, errors, model usage), a compact waterfall, and links to the full
// trace. Records find their traces by attribute (job_id, run_id, agent_id,
// mission.id), or pass a known trace id.
import { ChartGantt, ChevronDown } from 'lucide-react';
import * as React from 'react';
import { Link } from 'react-router';
import { MiniWaterfall, subtree } from '@/components/console/mini-waterfall';
import { RelTime } from '@/components/console/primitives';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { Skeleton } from '@/components/ui/skeleton';
import { useTrace, useTraceFor } from '@/data/traces';
import { errorMessage, isUnavailable } from '@/lib/api';
import { count, duration, tokens, usd } from '@/lib/format';
import { traceLink, tracesFor, type RecordKind } from '@/lib/links';
import { usageTotals } from '@/lib/trace-analysis';
import { rootSpan, traceBounds } from '@/lib/trace-tree';
import type { SpanData, TraceSummary } from '@/types/api';

const recordNoun: Record<RecordKind, string> = { job: 'job', workflow: 'workflow run', agent: 'agent', mission: 'mission' };

function Frame({ children, actions }: { children: React.ReactNode; actions?: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-3" data-gf="record-trace">
      {actions ? <div className="flex flex-wrap items-center justify-between gap-2">{actions}</div> : null}
      {children}
    </div>
  );
}

/** Trace status for a summary or span list: running beats error beats the root's own. */
export function traceStatus(spans: SpanData[]): string {
  if (spans.some((s) => s.status === 'running')) return 'running';
  if (spans.some((s) => s.status === 'error')) return 'error';
  return rootSpan(spans)?.status ?? '';
}

export function TraceSummaryLine({ spans, focus }: { spans: SpanData[]; focus?: SpanData }) {
  const now = Date.now();
  const bounds = traceBounds(spans, now);
  const u = usageTotals(spans);
  const errors = spans.filter((s) => s.status === 'error').length;
  const running = spans.some((s) => s.status === 'running');
  return (
    <p className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground tabular-nums">
      <StatusPill machine="span" value={traceStatus(spans)} />
      <span>
        {duration(bounds.durationMs) ?? 'Unknown'}
        {running ? ' so far' : ''}
      </span>
      <span>{count(spans.length)} spans</span>
      {errors ? <span className="text-danger-text">{count(errors)} with errors</span> : null}
      {u.calls ? (
        <span>
          {count(u.calls)} model call{u.calls === 1 ? '' : 's'}
          {u.tokensIn || u.tokensOut ? ` · ${tokens(u.tokensIn)} in · ${tokens(u.tokensOut)} out` : ''}
          {u.cost ? ` · ${usd(u.cost)}` : ''}
        </span>
      ) : null}
      {u.tools ? <span>{count(u.tools)} tool calls</span> : null}
      {focus ? (
        <span>
          started <RelTime value={focus.start} />
        </span>
      ) : null}
    </p>
  );
}

/** One known trace, inline. `rootSpanId` narrows the waterfall to that span's subtree. */
export function TraceInline({ traceId, rootSpanId, label, live }: { traceId: string; rootSpanId?: string; label: string; live?: boolean }) {
  const [running, setRunning] = React.useState(false);
  const q = useTrace(traceId, { refetchInterval: live || running ? 3_000 : false });
  const spans = React.useMemo(() => {
    const all = q.data?.spans ?? [];
    return rootSpanId ? subtree(all, rootSpanId) : all;
  }, [q.data, rootSpanId]);
  React.useEffect(() => setRunning(spans.some((s) => s.status === 'running')), [spans]);

  if (q.isPending) return <TraceSkeleton />;
  if (q.isError) {
    return (
      <p className="text-sm text-muted-foreground">
        {isUnavailable(q.error) ? 'Tracing is not enabled on this server.' : (q.error as { status?: number }).status === 404 ? 'This trace is no longer kept on the server. Traces live in memory and the oldest are dropped.' : `Couldn't load the trace. ${errorMessage(q.error)}`}
      </p>
    );
  }
  const focus = rootSpanId ? spans.find((s) => s.span_id === rootSpanId) : rootSpan(spans);
  return (
    <div className="flex flex-col gap-2">
      <TraceSummaryLine spans={spans} focus={focus} />
      <MiniWaterfall spans={spans} traceId={traceId} label={label} />
    </div>
  );
}

function TraceSkeleton() {
  return (
    <div className="flex flex-col gap-2" aria-busy="true" aria-label="Loading the trace">
      <Skeleton className="h-4 w-64" />
      {Array.from({ length: 4 }, (_, i) => (
        <Skeleton key={i} className="h-5 w-full" />
      ))}
    </div>
  );
}

function TracePicker({ traces, value, onChange }: { traces: TraceSummary[]; value: string; onChange: (id: string) => void }) {
  const cur = traces.findIndex((t) => t.trace_id === value);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="ghost" size="xs" aria-label={`Showing trace ${cur + 1} of ${traces.length}. Choose another`}>
          {cur === 0 ? 'Newest' : `${cur + 1} of ${traces.length}`}
          <ChevronDown className="text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="max-h-80 overflow-y-auto">
        <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
          {traces.map((t) => (
            <DropdownMenuRadioItem key={t.trace_id} value={t.trace_id} className="gap-2">
              <StatusPill machine="span" value={t.running ? 'running' : t.errors ? 'error' : t.root?.status} dense />
              <span className="truncate">{t.root?.name ?? t.trace_id}</span>
              <span className="ml-auto text-xs text-muted-foreground">
                <RelTime value={t.root?.start} />
              </span>
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

/**
 * The trace of a record. With `traceId` it shows that trace; otherwise it
 * searches traces by the record's attribute and shows the newest, with a
 * picker when a record has several (retries, resumed runs, agent runs).
 */
export function RecordTrace({ kind, id, traceId, live }: { kind: RecordKind; id: string; traceId?: string; live?: boolean }) {
  const found = useTraceFor(kind, traceId ? undefined : id, { live });
  const [picked, setPicked] = React.useState<string | null>(null);
  const traces = found.data ?? [];
  const current = traceId ?? picked ?? traces[0]?.trace_id;
  const noun = recordNoun[kind];

  const links = current ? (
    <>
      <span className="text-xs text-muted-foreground">{traceId || traces.length <= 1 ? '' : `${traces.length} traces mention this ${noun}`}</span>
      <span className="flex items-center gap-1">
        {!traceId && traces.length > 1 ? <TracePicker traces={traces} value={current} onChange={setPicked} /> : null}
        {!traceId && traces.length > 1 ? (
          <Button variant="ghost" size="xs" asChild>
            <Link to={tracesFor(kind, id)}>All traces</Link>
          </Button>
        ) : null}
        <Button variant="outline" size="xs" asChild>
          <Link to={traceLink(current)}>
            <ChartGantt /> Open trace
          </Link>
        </Button>
      </span>
    </>
  ) : null;

  if (!traceId && found.isPending) {
    return (
      <Frame>
        <TraceSkeleton />
      </Frame>
    );
  }
  if (!traceId && found.isError) {
    return (
      <Frame>
        <p className="text-sm text-muted-foreground">
          {isUnavailable(found.error) ? (
            <>
              Tracing is not enabled on this server. Install a recorder with <code className="font-mono text-xs">trace.SetRecorder</code> to see this {noun}'s spans.
            </>
          ) : (
            `Couldn't search traces. ${errorMessage(found.error)}`
          )}
        </p>
      </Frame>
    );
  }
  if (!current) {
    return (
      <Frame>
        <p className="text-sm text-muted-foreground">
          No trace mentions this {noun}. Traces are kept in memory, so older ones may have been dropped.{' '}
          <Link to={tracesFor(kind, id)} className="text-primary-text underline-offset-2 hover:underline">
            Search traces
          </Link>
        </p>
      </Frame>
    );
  }
  return (
    <Frame actions={links}>
      <TraceInline key={current} traceId={current} label={`Spans of the ${noun} trace`} live={live} />
    </Frame>
  );
}

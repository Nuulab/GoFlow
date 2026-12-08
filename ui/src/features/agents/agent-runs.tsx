// Recent runs of one agent, from its agent spans across every trace
// (GET /api/traces/spans?kind=agent&attr=agent_id:<id>). Picking a run shows
// that run's span subtree inline: its iterations, model calls and tools.
import { ChartGantt } from 'lucide-react';
import * as React from 'react';
import { Link } from 'react-router';
import { RelTime } from '@/components/console/primitives';
import { TraceInline } from '@/components/console/record-trace';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { useSpanSearch } from '@/data/traces';
import { errorMessage, isUnavailable } from '@/lib/api';
import { cn } from '@/lib/cn';
import { duration } from '@/lib/format';
import { recordAttr, traceLink, tracesFor } from '@/lib/links';
import { spanEndMs, spanStartMs } from '@/lib/trace-tree';
import type { SpanData } from '@/types/api';

function runLabel(s: SpanData): string {
  const input = (s.input ?? '').replace(/\s+/g, ' ').trim();
  return input ? (input.length > 90 ? `${input.slice(0, 90)}…` : input) : s.name;
}

export function AgentRuns({ agentId }: { agentId: string }) {
  const q = useSpanSearch({ kind: 'agent', attr: recordAttr('agent', agentId), limit: 20 });
  const runs = q.data ?? [];
  const [picked, setPicked] = React.useState<string | null>(null);
  const current = runs.find((r) => r.span_id === picked) ?? runs[0];

  if (q.isPending) {
    return (
      <div className="flex flex-col gap-2" aria-busy="true" aria-label="Loading runs">
        {Array.from({ length: 3 }, (_, i) => (
          <Skeleton key={i} className="h-8 w-full" />
        ))}
      </div>
    );
  }
  if (q.isError) {
    return <p className="text-sm text-muted-foreground">{isUnavailable(q.error) ? 'Runs come from traces, and tracing is not enabled on this server.' : `Couldn't read runs. ${errorMessage(q.error)}`}</p>;
  }
  if (!runs.length) {
    return (
      <p className="text-sm text-muted-foreground">
        No traced runs of this agent yet. Run a task above, or{' '}
        <Link to={tracesFor('agent', agentId)} className="text-primary-text underline-offset-2 hover:underline">
          search traces
        </Link>
        .
      </p>
    );
  }
  return (
    <div className="flex flex-col gap-3">
      <ol aria-label="Recent runs" className="flex flex-col rounded-lg border border-border bg-card">
        {runs.map((r) => {
          const on = r.span_id === current?.span_id;
          const d = r.end ? spanEndMs(r, Date.now()) - spanStartMs(r) : undefined;
          const it = r.attrs?.iterations;
          const tc = r.attrs?.tool_calls;
          return (
            <li key={r.span_id} className="border-b border-border last:border-b-0">
              <button
                type="button"
                aria-pressed={on}
                onClick={() => setPicked(r.span_id)}
                className={cn('grid min-h-9 w-full grid-cols-[auto_minmax(0,1fr)_auto] items-center gap-x-3 px-2 py-1 text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset', on && 'bg-accent')}
              >
                <StatusPill machine="span" value={r.status} dense />
                <span className="flex min-w-0 flex-col">
                  <span className="truncate text-sm">{runLabel(r)}</span>
                  <span className="text-xs text-muted-foreground tabular-nums">
                    {typeof it === 'number' ? `${it} iteration${it === 1 ? '' : 's'}` : null}
                    {typeof tc === 'number' ? ` · ${tc} tool call${tc === 1 ? '' : 's'}` : null}
                    {r.error ? <span className="text-danger-text"> · {r.error.slice(0, 80)}</span> : null}
                  </span>
                </span>
                <span className="flex flex-col items-end text-xs text-muted-foreground tabular-nums">
                  <span>{d !== undefined ? duration(d) : 'running'}</span>
                  <RelTime value={r.start} />
                </span>
              </button>
            </li>
          );
        })}
      </ol>
      {current ? (
        <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <span className="text-xs text-muted-foreground">Selected run</span>
            <Button variant="outline" size="xs" asChild>
              <Link to={traceLink(current.trace_id, current.span_id)}>
                <ChartGantt /> Open in trace
              </Link>
            </Button>
          </div>
          <TraceInline key={current.span_id} traceId={current.trace_id} rootSpanId={current.span_id} label="Spans of the selected run" live={current.status === 'running'} />
        </div>
      ) : null}
    </div>
  );
}

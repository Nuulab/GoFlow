// The gateway's recent model calls, from llm spans across every trace
// (GET /api/traces/spans?kind=llm). Each row is one provider attempt; a
// failover shows as attempt 2+ on the same call. Rows open the span in its
// trace, where the inspector shows the prompt, response and failover chain.
import { ChartGantt, RotateCcw } from 'lucide-react';
import * as React from 'react';
import { useNavigate } from 'react-router';
import { RelTime } from '@/components/console/primitives';
import { UnavailableState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { Skeleton } from '@/components/ui/skeleton';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { Tooltip } from '@/components/ui/tooltip';
import { useSpanSearch } from '@/data/traces';
import { errorMessage, isUnavailable } from '@/lib/api';
import { cn } from '@/lib/cn';
import { duration, tokens, usd } from '@/lib/format';
import { traceLink } from '@/lib/links';
import { llmCall } from '@/lib/trace-analysis';
import { tracesUnavailable } from '@/features/traces/traces-page';

export function RecentCalls({ className }: { className?: string }) {
  const [only, setOnly] = React.useState<'all' | 'error'>('all');
  const q = useSpanSearch({ kind: 'llm', status: only === 'error' ? 'error' : undefined, window: '24h', limit: 50 });
  const navigate = useNavigate();
  const filter = <Segmented label="Show" value={only} onValueChange={(v) => setOnly(v as 'all' | 'error')} items={[{ value: 'all', label: 'All' }, { value: 'error', label: 'Failed' }]} />;

  let body: React.ReactNode;
  if (q.isPending) body = <Skeleton className="h-32 w-full" />;
  else if (q.isError) body = isUnavailable(q.error) ? <UnavailableState info={tracesUnavailable} error={q.error} compact /> : <p className="text-sm text-muted-foreground">Couldn't read model calls. {errorMessage(q.error)}</p>;
  else if (!q.data.length) body = <p className="text-sm text-muted-foreground">{only === 'error' ? 'No failed model calls in the last 24 hours.' : 'No model calls traced in the last 24 hours.'}</p>;
  else
    body = (
      <div className="overflow-x-auto rounded-lg border border-border">
        <Table aria-label="Recent model calls">
          <TableHeader>
            <TableRow>
              <TableHead className="w-[88px]">Status</TableHead>
              <TableHead>Model</TableHead>
              <TableHead className="hidden w-[120px] text-right md:table-cell">Tokens</TableHead>
              <TableHead className="hidden w-[80px] text-right sm:table-cell">Cost</TableHead>
              <TableHead className="w-[80px] text-right">Latency</TableHead>
              <TableHead className="hidden w-[110px] sm:table-cell">When</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {q.data.map((s) => {
              const c = llmCall(s);
              const to = traceLink(s.trace_id, s.span_id);
              const model = [c.provider, c.model].filter(Boolean).join('/') || s.name;
              return (
                <TableRow
                  key={s.span_id}
                  tabIndex={0}
                  className="cursor-pointer outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                  onClick={() => navigate(to)}
                  onKeyDown={(e) => e.key === 'Enter' && navigate(to)}
                  aria-label={`${model}, ${s.status}, ${duration(c.latencyMs) ?? 'unknown latency'}. Open in its trace`}
                >
                  <TableCell>
                    <StatusPill machine="span" value={s.status} dense />
                  </TableCell>
                  <TableCell className="max-w-0">
                    <span className="flex min-w-0 items-center gap-2">
                      <span className="truncate font-mono text-xs">{model}</span>
                      {c.attempt && c.attempt > 1 ? (
                        <Tooltip content={`Failover: attempt ${c.attempt} of this call`}>
                          <span className="inline-flex shrink-0 items-center gap-0.5 text-2xs text-warn-text">
                            <RotateCcw className="size-3" aria-hidden /> {c.attempt}
                          </span>
                        </Tooltip>
                      ) : null}
                      {s.error ? <span className="hidden truncate text-xs text-danger-text lg:inline">{s.error}</span> : null}
                    </span>
                  </TableCell>
                  <TableCell className="hidden text-right text-xs tabular-nums md:table-cell">{c.tokensIn !== undefined || c.tokensOut !== undefined ? `${tokens(c.tokensIn ?? 0)} / ${tokens(c.tokensOut ?? 0)}` : <span className="text-muted-foreground">–</span>}</TableCell>
                  <TableCell className="hidden text-right text-xs tabular-nums sm:table-cell">{c.costUsd ? usd(c.costUsd) : <span className="text-muted-foreground">–</span>}</TableCell>
                  <TableCell className="text-right text-xs tabular-nums">{duration(c.latencyMs) ?? <span className="text-muted-foreground">–</span>}</TableCell>
                  <TableCell className="hidden text-xs text-muted-foreground sm:table-cell">
                    <RelTime value={s.start} />
                  </TableCell>
                </TableRow>
              );
            })}
          </TableBody>
        </Table>
      </div>
    );
  return (
    <section aria-labelledby="recent-calls-title" className={cn('flex flex-col gap-3', className)}>
      <div className="flex min-h-7 flex-wrap items-center justify-between gap-3">
        <h2 id="recent-calls-title" className="flex items-center gap-2 text-md font-semibold">
          <ChartGantt className="size-4 text-muted-foreground" aria-hidden /> Recent model calls
        </h2>
        {filter}
      </div>
      <p className="-mt-1 text-xs text-muted-foreground">Each row is one provider attempt, from the traces of the last 24 hours. Open a row to see its prompt, response and failover chain.</p>
      {body}
    </section>
  );
}

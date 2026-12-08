// Traces explorer: search and filter every recorded run (kind, status, text,
// attribute, time). Filters live in the URL so a view can be linked.
import { ChartGantt, ChevronDown, Pause, Play, Search, X } from 'lucide-react';
import * as React from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { useCrumbs } from '@/app/breadcrumbs';
import { useKeys } from '@/app/shortcuts';
import { KindIcon, kindLabel, spanKinds } from '@/components/console/kinds';
import { Page, PageHeader } from '@/components/console/page';
import { RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState, SkeletonRows } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { Tooltip } from '@/components/ui/tooltip';
import { useTracePages } from '@/data/traces';
import { cn } from '@/lib/cn';
import { count, duration, shortId, timeWindows } from '@/lib/format';
import type { UseQueryResult } from '@tanstack/react-query';
import { useDebounced } from '@/lib/hooks';
import type { TraceSummary } from '@/types/api';
import { DurationHistogram } from './duration-histogram';

export const tracesUnavailable = {
  what: 'Tracing',
  enable: (
    <>
      Install a recorder with <code className="font-mono">trace.SetRecorder</code> and mount the traces API at <code className="font-mono">/api/traces</code>. Runs
      recorded after that appear here.
    </>
  ),
};

function KindMenu({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" aria-label={`Kind: ${value ? kindLabel(value) : 'All kinds'}`}>
          {value ? <KindIcon kind={value} /> : null}
          <span className="text-muted-foreground">Kind</span>
          <span>{value ? kindLabel(value) : 'All'}</span>
          <ChevronDown className="text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
          <DropdownMenuRadioItem value="">All kinds</DropdownMenuRadioItem>
          {spanKinds.map((k) => (
            <DropdownMenuRadioItem key={k} value={k}>
              <KindIcon kind={k} /> {kindLabel(k)}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function WindowMenu({ value, onChange }: { value: string; onChange: (v: string) => void }) {
  const label = timeWindows.find((w) => w.value === value)?.label ?? 'Last hour';
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" aria-label={`Time: ${label}`}>
          {label}
          <ChevronDown className="text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
          {timeWindows.map((w) => (
            <DropdownMenuRadioItem key={w.value} value={w.value}>
              {w.label}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function TraceDuration({ t }: { t: TraceSummary }) {
  const d = duration(t.duration_ms);
  if (t.running > 0) {
    return (
      <span className="text-info-text tabular-nums">
        {d ?? 'Running'}
        <span className="text-muted-foreground"> so far</span>
      </span>
    );
  }
  return <span className="tabular-nums">{d ?? <span className="text-muted-foreground">Unknown</span>}</span>;
}

export function TraceTable({ traces, compact }: { traces: TraceSummary[]; compact?: boolean }) {
  const navigate = useNavigate();
  const [focus, setFocus] = React.useState(0);
  const refs = React.useRef<(HTMLTableRowElement | null)[]>([]);
  useKeys(
    {
      j: () => {
        const n = Math.min(traces.length - 1, focus + 1);
        setFocus(n);
        refs.current[n]?.focus();
      },
      k: () => {
        const n = Math.max(0, focus - 1);
        setFocus(n);
        refs.current[n]?.focus();
      },
    },
    !compact,
  );
  return (
    <Table aria-label="Traces">
      <TableHeader>
        <TableRow>
          <TableHead className="w-[88px] sm:w-[120px]">Status</TableHead>
          <TableHead>Root span</TableHead>
          {!compact && <TableHead className="hidden w-[150px] lg:table-cell">Trace</TableHead>}
          {!compact && <TableHead className="hidden w-[120px] md:table-cell">Kinds</TableHead>}
          <TableHead className="hidden w-[72px] text-right sm:table-cell">Spans</TableHead>
          <TableHead className="w-[64px] text-right">Errors</TableHead>
          <TableHead className="w-[96px] text-right">Duration</TableHead>
          <TableHead className="hidden w-[120px] sm:table-cell">Started</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {traces.map((t, i) => {
          const to = `/traces/${encodeURIComponent(t.trace_id)}`;
          // The run's outcome is its root span's: a run that recovered from a failed
          // span (a retry, a gateway failover) is Ok, with the failures counted under Errors.
          const status = t.running > 0 ? 'running' : (t.root?.status ?? (t.errors > 0 ? 'error' : ''));
          return (
            <TableRow
              key={t.trace_id}
              ref={(el) => {
                refs.current[i] = el;
              }}
              tabIndex={i === focus ? 0 : -1}
              onFocus={() => setFocus(i)}
              onClick={(e) => (e.metaKey || e.ctrlKey ? window.open(`/console${to}`, '_blank') : navigate(to))}
              onKeyDown={(e) => {
                if (e.key === 'Enter') navigate(to);
              }}
              aria-label={`${t.root?.name ?? t.trace_id}, ${t.errors} errors, ${duration(t.duration_ms) ?? 'unknown duration'}`}
              className="cursor-pointer outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
            >
              <TableCell>
                <StatusPill machine="span" value={status} dense />
              </TableCell>
              <TableCell className="max-w-0">
                <div className="flex min-w-0 items-center gap-2">
                  <KindIcon kind={t.root?.kind ?? 'internal'} />
                  <Link to={to} className="truncate font-medium outline-none hover:underline" tabIndex={-1} onClick={(e) => e.stopPropagation()}>
                    {t.root?.name ?? 'Unnamed trace'}
                  </Link>
                </div>
              </TableCell>
              {!compact && (
                <TableCell className="hidden lg:table-cell">
                  <Tooltip content={t.trace_id}>
                    <span className="font-mono text-xs text-muted-foreground">{shortId(t.trace_id, 8)}</span>
                  </Tooltip>
                </TableCell>
              )}
              {!compact && (
                <TableCell className="hidden md:table-cell">
                  <span className="flex items-center gap-1" aria-label={(t.kinds ?? []).map(kindLabel).join(', ')}>
                    {(t.kinds ?? []).slice(0, 6).map((k) => (
                      <Tooltip key={k} content={kindLabel(k)}>
                        <span>
                          <KindIcon kind={k} />
                        </span>
                      </Tooltip>
                    ))}
                  </span>
                </TableCell>
              )}
              <TableCell className="hidden text-right tabular-nums sm:table-cell">{count(t.spans) ?? 'Unknown'}</TableCell>
              <TableCell className={cn('text-right tabular-nums', t.errors > 0 ? 'font-medium text-danger-text' : 'text-muted-foreground')}>{count(t.errors) ?? 0}</TableCell>
              <TableCell className="text-right">
                <TraceDuration t={t} />
              </TableCell>
              <TableCell className="hidden text-muted-foreground sm:table-cell">
                <RelTime value={t.root?.start} />
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

export function TracesPage() {
  useCrumbs([{ label: 'Traces' }]);
  const [params, setParams] = useSearchParams();
  const kind = params.get('kind') ?? '';
  const status = params.get('status') ?? '';
  const attr = params.get('attr') ?? '';
  const win = params.get('window') ?? '1h';
  const minD = params.get('min') ?? '';
  const maxD = params.get('max') ?? '';
  const [q, setQ] = React.useState(params.get('q') ?? '');
  const [attrDraft, setAttrDraft] = React.useState(attr);
  const [live, setLive] = React.useState(true);
  const dq = useDebounced(q, 300);

  const set = React.useCallback(
    (patch: Record<string, string>) => {
      setParams(
        (prev) => {
          const next = new URLSearchParams(prev);
          for (const [k, v] of Object.entries(patch)) {
            if (v) next.set(k, v);
            else next.delete(k);
          }
          return next;
        },
        { replace: true },
      );
    },
    [setParams],
  );

  React.useEffect(() => {
    if ((params.get('q') ?? '') !== dq) set({ q: dq });
  }, [dq, params, set]);
  React.useEffect(() => setAttrDraft(attr), [attr]);

  const pages = useTracePages({ kind, status, q: dq, attr, window: win, minDuration: minD, maxDuration: maxD, limit: 100 }, { live });
  // QueryState reads one list; older pages are appended as they load.
  const query = { ...pages, data: pages.data ? pages.data.pages.flatMap((p) => p.traces) : undefined } as unknown as UseQueryResult<TraceSummary[]>;
  const filtered = !!(kind || status || dq || attr || minD || maxD || win !== '1h');
  const traces = query.data ?? [];
  const errors = traces.filter((t) => t.errors > 0).length;
  const running = traces.filter((t) => t.running > 0).length;
  const durLabel = minD && maxD ? `${minD} to ${maxD}` : minD ? `${minD} or more` : maxD ? `under ${maxD}` : '';

  return (
    <Page>
      <PageHeader
        title="Traces"
        subtitle="Every run as a tree of spans: jobs, workflows, steps, agents, tools and model calls."
        actions={
          <Tooltip content={live ? 'Pause refreshing' : 'Refresh every 5 seconds'}>
            <Button variant="outline" size="sm" onClick={() => setLive((v) => !v)} aria-pressed={live}>
              {live ? <Pause /> : <Play />}
              {live ? 'Pause' : 'Resume'}
            </Button>
          </Tooltip>
        }
        toolbar={
          <>
            <Segmented
              label="Status"
              value={status || 'all'}
              onValueChange={(v) => set({ status: v === 'all' ? '' : v })}
              items={[
                { value: 'all', label: 'All' },
                { value: 'running', label: 'Running' },
                { value: 'error', label: 'Errors' },
                { value: 'ok', label: 'Ok' },
              ]}
            />
            <KindMenu value={kind} onChange={(v) => set({ kind: v })} />
            <WindowMenu value={win} onChange={(v) => set({ window: v === '1h' ? '' : v })} />
            <form
              className="flex items-center"
              onSubmit={(e) => {
                e.preventDefault();
                set({ attr: attrDraft.trim() });
              }}
            >
              <Input
                aria-label="Attribute filter, key:value"
                placeholder="key:value"
                value={attrDraft}
                onChange={(e) => setAttrDraft(e.target.value)}
                onBlur={() => attrDraft.trim() !== attr && set({ attr: attrDraft.trim() })}
                className="h-7 w-44 font-mono text-xs"
              />
            </form>
            <div className="relative">
              <Search className="pointer-events-none absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-muted-foreground" aria-hidden />
              <Input
                data-page-search
                aria-label="Search traces by name, id or attribute value"
                placeholder="Search"
                value={q}
                onChange={(e) => setQ(e.target.value)}
                className="h-7 w-48 pl-7 transition-[width] duration-150 focus:w-72"
              />
            </div>
            {durLabel ? (
              <Button variant="secondary" size="sm" onClick={() => set({ min: '', max: '' })} aria-label={`Duration ${durLabel}. Remove this filter`}>
                Duration {durLabel} <X />
              </Button>
            ) : null}
            {filtered ? (
              <Button
                variant="ghost"
                size="sm"
                onClick={() => {
                  setQ('');
                  setAttrDraft('');
                  setParams(new URLSearchParams(), { replace: true });
                }}
              >
                <X /> Clear
              </Button>
            ) : null}
          </>
        }
      />
      <div className="min-h-0 flex-1 overflow-auto">
        {traces.length ? <DurationHistogram traces={traces} range={{ min: minD || undefined, max: maxD || undefined }} onRange={(r) => set({ min: r.min ?? '', max: r.max ?? '' })} /> : null}
        <QueryState query={query} what="traces" unavailable={tracesUnavailable} skeleton={<SkeletonRows rows={8} />}>
          {(data) =>
            data.length === 0 ? (
              filtered ? (
                <EmptyState
                  icon={ChartGantt}
                  action={
                    <Button variant="ghost" onClick={() => setParams(new URLSearchParams(), { replace: true })}>
                      Clear filters
                    </Button>
                  }
                >
                  No traces match these filters.
                </EmptyState>
              ) : (
                <EmptyState icon={ChartGantt}>No traces in the last hour. Runs appear here as jobs, workflows and agents run.</EmptyState>
              )
            ) : (
              <>
                <TraceTable traces={data} />
                <div className="flex flex-wrap items-center justify-between gap-2 px-page py-3">
                  <p className="text-xs text-muted-foreground" aria-live="polite">
                    {count(data.length)} traces · {count(errors)} with errors · {count(running)} running
                    {pages.hasNextPage ? ' · older traces match too' : ''}
                  </p>
                  {pages.hasNextPage ? (
                    <Button variant="outline" size="sm" loading={pages.isFetchingNextPage} onClick={() => void pages.fetchNextPage()}>
                      Load older traces
                    </Button>
                  ) : null}
                </div>
              </>
            )
          }
        </QueryState>
      </div>
    </Page>
  );
}

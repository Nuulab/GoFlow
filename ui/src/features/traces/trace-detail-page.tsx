// Trace detail: the waterfall of the span tree with live updates over SSE,
// and the span inspector. Search inside the trace, the critical path, error
// navigation and export. Deep link: /console/traces/:traceId?span=<spanId>
// (&q=<search>&critical=1).
import { ChartGantt, ChevronDown, ChevronsDownUp, ChevronsUpDown, ChevronUp, CircleAlert, Copy, Download, Link2, Route, Search, Share2 } from 'lucide-react';
import * as React from 'react';
import { useParams, useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { useKeys } from '@/app/shortcuts';
import { KindIcon, kindLabel } from '@/components/console/kinds';
import { Page, PageHeader } from '@/components/console/page';
import { CopyButton, RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusIcon, StatusPill } from '@/components/console/status';
import { Waterfall } from '@/components/console/waterfall';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuItem, DropdownMenuSeparator, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { Input } from '@/components/ui/input';
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet';
import { Segmented } from '@/components/ui/toggle-group';
import { Tooltip } from '@/components/ui/tooltip';
import { downloadTrace, useTrace, useTraceStream } from '@/data/traces';
import { errorMessage } from '@/lib/api';
import { cn } from '@/lib/cn';
import { count, duration, shortId, tokens, usd } from '@/lib/format';
import { useDebounced, useMediaQuery } from '@/lib/hooks';
import { announce } from '@/lib/live-region';
import { pushRecent } from '@/lib/recents';
import { criticalPath, nextMatch, searchSpans, traceparent, usageTotals } from '@/lib/trace-analysis';
import { buildRows, parentIds, rootSpan, traceBounds } from '@/lib/trace-tree';
import type { SpanData } from '@/types/api';
import { SpanInspector, SpanInspectorEmpty } from './span-inspector';
import { tracesUnavailable } from './traces-page';

const zooms = [1, 2, 4, 8] as const;

function LiveBadge({ state, running }: { state: string; running: number }) {
  if (!running) return null;
  if (state === 'open') {
    return (
      <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
        <StatusIcon glyph="live" tone="info" size={12} />
        Live · {running} running
      </span>
    );
  }
  return (
    <Tooltip content="The live stream isn't available, so the trace refreshes every 3 seconds.">
      <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
        <StatusIcon glyph="pie-2" tone="info" size={12} />
        Refreshing · {running} running
      </span>
    </Tooltip>
  );
}

function ExportMenu({ traceId, root }: { traceId: string; root?: SpanData }) {
  const tp = root ? traceparent(traceId, root.span_id) : null;
  const copy = async (text: string, what: string) => {
    try {
      await navigator.clipboard.writeText(text);
      toast.success(`Copied ${what}`);
    } catch {
      toast.error(`Couldn't copy the ${what}`);
    }
  };
  const download = (format: 'json' | 'otlp') =>
    downloadTrace(traceId, format).then(
      () => announce(`Downloaded the trace as ${format === 'otlp' ? 'OTLP JSON' : 'JSON'}`),
      (e) => toast.error("Couldn't export the trace", { description: errorMessage(e) }),
    );
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm">
          <Share2 /> Share and export
          <ChevronDown className="text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end">
        <DropdownMenuItem onSelect={() => void copy(traceId, 'trace id')}>
          <Copy /> Copy trace id
        </DropdownMenuItem>
        <DropdownMenuItem disabled={!tp} onSelect={() => tp && void copy(tp, 'traceparent')}>
          <Copy /> Copy traceparent
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => void copy(window.location.href, 'link')}>
          <Link2 /> Copy link to this view
        </DropdownMenuItem>
        <DropdownMenuSeparator />
        <DropdownMenuItem onSelect={() => void download('json')}>
          <Download /> Download JSON
        </DropdownMenuItem>
        <DropdownMenuItem onSelect={() => void download('otlp')}>
          <Download /> Download OTLP JSON
        </DropdownMenuItem>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function TraceSearch({
  value,
  onChange,
  matches,
  position,
  onStep,
}: {
  value: string;
  onChange: (v: string) => void;
  matches: number;
  position: number;
  onStep: (dir: 1 | -1) => void;
}) {
  return (
    <div className="flex items-center gap-1" role="search" aria-label="Search this trace">
      <div className="relative">
        <Search className="pointer-events-none absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-muted-foreground" aria-hidden />
        <Input
          data-page-search
          aria-label="Search spans in this trace: name, attribute, error, input or output; key:value for one attribute"
          placeholder="Search spans"
          value={value}
          onChange={(e) => onChange(e.target.value)}
          onKeyDown={(e) => {
            if (e.key === 'Enter') {
              e.preventDefault();
              onStep(e.shiftKey ? -1 : 1);
            }
            if (e.key === 'Escape' && value) {
              e.preventDefault();
              e.stopPropagation();
              onChange('');
            }
          }}
          className="h-7 w-44 pl-7 sm:w-56"
        />
      </div>
      {value ? (
        <>
          <span className="min-w-14 text-xs text-muted-foreground tabular-nums" aria-live="polite">
            {!matches ? 'No matches' : position > 0 ? `${position} of ${matches}` : `${matches} match${matches === 1 ? '' : 'es'}`}
          </span>
          <Button variant="ghost" size="icon-sm" aria-label="Previous match (Shift+N)" disabled={!matches} onClick={() => onStep(-1)}>
            <ChevronUp />
          </Button>
          <Button variant="ghost" size="icon-sm" aria-label="Next match (N)" disabled={!matches} onClick={() => onStep(1)}>
            <ChevronDown />
          </Button>
        </>
      ) : null}
    </div>
  );
}

function TraceView({ traceId, spans }: { traceId: string; spans: SpanData[] }) {
  const [params, setParams] = useSearchParams();
  const selectedId = params.get('span') ?? undefined;
  const [collapsed, setCollapsed] = React.useState<Set<string>>(() => new Set());
  const [zoom, setZoom] = React.useState<(typeof zooms)[number]>(1);
  const [reveal, setReveal] = React.useState<string | null>(selectedId ?? null);
  const [search, setSearch] = React.useState(params.get('q') ?? '');
  const [showCritical, setShowCritical] = React.useState(params.get('critical') === '1');
  const dSearch = useDebounced(search, 150);
  const running = spans.filter((s) => s.status === 'running').length;
  const [now, setNow] = React.useState(() => Date.now());
  const wide = useMediaQuery('(min-width: 1024px)');

  React.useEffect(() => {
    if (!running) return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [running]);

  const stream = useTraceStream(traceId, running > 0);
  const root = rootSpan(spans);
  const bounds = React.useMemo(() => traceBounds(spans, now), [spans, now]);
  const rows = React.useMemo(() => buildRows(spans, collapsed, now), [spans, collapsed, now]);
  const order = React.useMemo(() => buildRows(spans, new Set(), now).map((r) => r.span.span_id), [spans, now]);
  const errors = spans.filter((s) => s.status === 'error');
  const errorIds = React.useMemo(() => new Set(errors.map((s) => s.span_id)), [errors]);
  const matches = React.useMemo(() => searchSpans(spans, dSearch), [spans, dSearch]);
  const critical = React.useMemo(() => (showCritical ? criticalPath(spans, now) : null), [showCritical, spans, now]);
  const selected = selectedId ? spans.find((s) => s.span_id === selectedId) : undefined;

  useCrumbs([{ label: 'Traces', to: '/traces' }, { label: root?.name ?? shortId(traceId) ?? traceId }]);

  React.useEffect(() => {
    if (root) pushRecent({ kind: 'trace', id: traceId, label: root.name, to: `/traces/${encodeURIComponent(traceId)}` });
  }, [root, traceId]);

  const setParam = React.useCallback(
    (patch: Record<string, string | null>) => {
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
    if ((params.get('q') ?? '') !== dSearch) setParam({ q: dSearch || null });
  }, [dSearch, params, setParam]);
  React.useEffect(() => {
    if ((params.get('critical') === '1') !== showCritical) setParam({ critical: showCritical ? '1' : null });
  }, [showCritical, params, setParam]);

  // A selected span must be visible: expand its ancestors.
  const expandTo = React.useCallback(
    (id: string) => {
      const byId = new Map(spans.map((s) => [s.span_id, s]));
      let cur = byId.get(id);
      const toOpen: string[] = [];
      const guard = new Set<string>();
      while (cur?.parent_id && !guard.has(cur.parent_id)) {
        guard.add(cur.parent_id);
        toOpen.push(cur.parent_id);
        cur = byId.get(cur.parent_id);
      }
      setCollapsed((prev) => {
        if (!toOpen.some((p) => prev.has(p))) return prev;
        const next = new Set(prev);
        toOpen.forEach((p) => next.delete(p));
        return next;
      });
    },
    [spans],
  );
  React.useEffect(() => {
    if (selectedId) expandTo(selectedId);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [selectedId]);

  const select = React.useCallback((id: string | null) => setParam({ span: id }), [setParam]);
  const jump = React.useCallback(
    (id: string) => {
      expandTo(id);
      select(id);
      setReveal(id);
    },
    [expandTo, select],
  );

  const toggle = React.useCallback((id: string) => {
    setCollapsed((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }, []);

  const step = (delta: number) => {
    const idx = rows.findIndex((r) => r.span.span_id === selectedId);
    const next = rows[Math.max(0, Math.min(rows.length - 1, (idx < 0 ? 0 : idx) + delta))];
    if (next) jump(next.span.span_id);
  };

  const gotoError = (dir: 1 | -1) => {
    const target = nextMatch(order, errorIds, selectedId, dir);
    if (!target) return announce('No errors in this trace');
    jump(target);
    announce(`Error ${order.filter((id) => errorIds.has(id)).indexOf(target) + 1} of ${errorIds.size}`);
  };
  const gotoMatch = (dir: 1 | -1) => {
    const target = nextMatch(order, matches, selectedId, dir);
    if (target) jump(target);
  };
  const matchOrder = order.filter((id) => matches.has(id));
  const matchPos = selectedId ? matchOrder.indexOf(selectedId) + 1 : 0;

  useKeys({
    '[': () => step(-1),
    ']': () => step(1),
    e: () => gotoError(1),
    E: () => gotoError(-1),
    n: () => dSearch && gotoMatch(1),
    N: () => dSearch && gotoMatch(-1),
    c: () => setShowCritical((v) => !v),
    Escape: () => selectedId && select(null),
    '+': () => setZoom((z) => zooms[Math.min(zooms.length - 1, zooms.indexOf(z) + 1)]!),
    '=': () => setZoom((z) => zooms[Math.min(zooms.length - 1, zooms.indexOf(z) + 1)]!),
    '-': () => setZoom((z) => zooms[Math.max(0, zooms.indexOf(z) - 1)]!),
  });

  const status = running ? 'running' : errors.length ? 'error' : (root?.status ?? '');
  const kinds = [...new Set(spans.map((s) => s.kind))];
  const usage = React.useMemo(() => usageTotals(spans), [spans]);
  const inspector = selected ? (
    <SpanInspector span={selected} spans={spans} traceStartMs={bounds.startMs} now={now} onClose={() => select(null)} onSelect={jump} onPrev={() => step(-1)} onNext={() => step(1)} />
  ) : (
    <SpanInspectorEmpty />
  );

  return (
    <Page>
      <PageHeader
        title={root?.name ?? 'Trace'}
        keyText={
          <span className="inline-flex items-center gap-0.5">
            <Tooltip content={traceId}>
              <span>{shortId(traceId, 8)}</span>
            </Tooltip>
            <CopyButton value={traceId} label="Copy trace id" />
          </span>
        }
        subtitle={
          root ? (
            <>
              {kindLabel(root.kind)} started <RelTime value={root.start} />, {duration(bounds.durationMs) ?? 'unknown duration'}
              {running ? ' so far' : ''}, {count(spans.length)} spans
              {errors.length ? `, ${count(errors.length)} with errors` : ''}
              {usage.calls ? `, ${count(usage.calls)} model call${usage.calls === 1 ? '' : 's'}${usage.tokensIn + usage.tokensOut ? ` (${tokens(usage.tokensIn + usage.tokensOut)} tokens${usage.cost ? `, ${usd(usage.cost)}` : ''})` : ''}` : ''}.
            </>
          ) : undefined
        }
        actions={<ExportMenu traceId={traceId} root={root} />}
        meta={
          <>
            <StatusPill machine="span" value={status} variant="pill" />
            <span className="flex flex-wrap items-center gap-1" aria-label={`Kinds: ${kinds.map(kindLabel).join(', ')}`}>
              {kinds.map((k) => (
                <Tooltip key={k} content={kindLabel(k)}>
                  <span className="inline-flex h-5 items-center gap-1 rounded-sm border border-border px-1.5 text-xs text-muted-foreground">
                    <KindIcon kind={k} className="size-3" />
                    {spans.filter((s) => s.kind === k).length}
                  </span>
                </Tooltip>
              ))}
            </span>
            <LiveBadge state={stream} running={running} />
          </>
        }
        toolbar={
          <>
            <TraceSearch value={search} onChange={setSearch} matches={matches.size} position={matchPos} onStep={gotoMatch} />
            <Segmented
              label="Zoom"
              value={String(zoom)}
              onValueChange={(v) => setZoom(Number(v) as (typeof zooms)[number])}
              items={zooms.map((z) => ({ value: String(z), label: z === 1 ? 'Fit' : `${z}×`, title: z === 1 ? 'Fit the trace to the width' : `Zoom ${z}× (+ and -)` }))}
            />
            <div className="flex items-center gap-1">
              <Tooltip content="Expand all">
                <Button variant="outline" size="icon-sm" aria-label="Expand all" onClick={() => setCollapsed(new Set())}>
                  <ChevronsUpDown />
                </Button>
              </Tooltip>
              <Tooltip content="Collapse all">
                <Button variant="outline" size="icon-sm" aria-label="Collapse all" onClick={() => setCollapsed(new Set(parentIds(spans).filter((id) => id !== root?.span_id)))}>
                  <ChevronsDownUp />
                </Button>
              </Tooltip>
            </div>
            <Tooltip content="Highlight the spans that decided when the trace finished (C)">
              <Button variant="outline" size="sm" aria-pressed={showCritical} onClick={() => setShowCritical((v) => !v)} className={cn(showCritical && 'bg-accent')}>
                <Route /> Critical path
              </Button>
            </Tooltip>
            <div className="flex items-center gap-1" role="group" aria-label="Errors">
              <Tooltip content="Previous error (Shift+E)">
                <Button variant="outline" size="icon-sm" aria-label="Previous error" onClick={() => gotoError(-1)} disabled={!errors.length}>
                  <ChevronUp />
                </Button>
              </Tooltip>
              <Tooltip content="Next error (E)">
                <Button variant="outline" size="sm" onClick={() => gotoError(1)} disabled={!errors.length}>
                  <CircleAlert className={errors.length ? 'text-danger-text' : undefined} />
                  {errors.length ? `Next error · ${errors.length}` : 'No errors'}
                </Button>
              </Tooltip>
            </div>
            {critical ? (
              <span className="text-xs text-muted-foreground tabular-nums" aria-live="polite">
                {count(critical.size)} spans on the critical path
              </span>
            ) : null}
          </>
        }
      />
      <div className="flex min-h-0 flex-1">
        <div className="flex min-w-0 flex-1 flex-col">
          {rows.length ? (
            <Waterfall
              rows={rows}
              bounds={bounds}
              now={now}
              selectedId={selectedId}
              collapsed={collapsed}
              onToggle={toggle}
              onSelect={select}
              zoom={zoom}
              label={`Spans of trace ${root?.name ?? traceId}`}
              revealId={reveal}
              onRevealed={() => setReveal(null)}
              matches={dSearch ? matches : undefined}
              critical={critical}
            />
          ) : (
            <EmptyState icon={ChartGantt}>This trace has no spans yet. They appear as soon as the run records them.</EmptyState>
          )}
        </div>
        {wide ? (
          <div className="w-[400px] shrink-0 border-l border-border xl:w-[440px]">{inspector}</div>
        ) : (
          <Sheet open={!!selected} onOpenChange={(o) => !o && select(null)}>
            <SheetContent width={480} hideClose className="p-0" aria-describedby={undefined}>
              <SheetTitle className="sr-only">{selected?.name ?? 'Span'}</SheetTitle>
              {inspector}
            </SheetContent>
          </Sheet>
        )}
      </div>
    </Page>
  );
}

export function TraceDetailPage() {
  const { traceId = '' } = useParams();
  const query = useTrace(traceId);
  const running = (query.data?.spans ?? []).some((s) => s.status === 'running');
  // Fallback polling while spans are open, in case the stream is unavailable.
  const { refetch } = query;
  React.useEffect(() => {
    if (!running) return;
    const t = setInterval(() => void refetch(), 3000);
    return () => clearInterval(t);
  }, [running, refetch]);
  useCrumbs(query.data ? null : [{ label: 'Traces', to: '/traces' }, { label: shortId(traceId) ?? 'Trace', mono: true }]);

  return (
    <QueryState
      query={query}
      what="this trace"
      unavailable={tracesUnavailable}
      notFound={
        <>
          Trace <span className="font-mono">{traceId}</span> isn't recorded on this server. Traces are kept in memory, so older ones may have been dropped.
        </>
      }
    >
      {(data) => <TraceView traceId={traceId} spans={data.spans ?? []} />}
    </QueryState>
  );
}

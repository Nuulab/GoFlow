// The trace waterfall: the timeline in waterfall mode.
// Rows are spans in tree order, time runs left to right, bars are coloured by
// state and always carry their state glyph, so state never rests on colour.
// Rows are virtualised; the label column and the time header are sticky.
import { useVirtualizer } from '@tanstack/react-virtual';
import { ChevronRight } from 'lucide-react';
import * as React from 'react';
import { KindIcon, kindLabel } from '@/components/console/kinds';
import { StatusIcon } from '@/components/console/status';
import { Tooltip } from '@/components/ui/tooltip';
import { cn } from '@/lib/cn';
import { duration } from '@/lib/format';
import { usePrefs } from '@/lib/prefs';
import { tickStep, type SpanRow, type TraceBounds } from '@/lib/trace-tree';
import { statusOf, toneFill } from '@/status/status-map';

export interface WaterfallProps {
  rows: SpanRow[];
  bounds: TraceBounds;
  now: number;
  selectedId?: string;
  collapsed: ReadonlySet<string>;
  onToggle: (spanId: string) => void;
  onSelect: (spanId: string) => void;
  /** 1 fits the trace to the width; 2, 4, 8 widen it with horizontal scroll. */
  zoom: number;
  label: string;
  /** Span to bring into view and focus once (deep links, "next error"). */
  revealId?: string | null;
  onRevealed?: () => void;
  /** Spans matching a search inside the trace: their labels are highlighted. */
  matches?: ReadonlySet<string>;
  /** When set, spans on the critical path are outlined and the rest dimmed. */
  critical?: ReadonlySet<string> | null;
}

const LABEL_W = 320;
const LABEL_W_NARROW = 200;
/** Left gutter of the track, so the glyph before the first bar never clips. */
const PAD = 20;

function rowName(r: SpanRow, offsetMs: number, extra = ''): string {
  const s = statusOf('span', r.span.status);
  const d = duration(r.endMs - r.startMs) ?? 'unknown duration';
  return `${r.span.name}, ${kindLabel(r.span.kind)}, ${s.label}${r.open ? ', still running' : ''}, ${d}, starts at +${duration(offsetMs) ?? '0 ms'}${
    r.childCount ? `, ${r.childCount} child span${r.childCount === 1 ? '' : 's'}` : ''
  }${r.span.status !== 'error' && r.errorsBelow ? `, ${r.errorsBelow} error${r.errorsBelow === 1 ? '' : 's'} below` : ''}${extra}`;
}

export function Waterfall({ rows, bounds, now, selectedId, collapsed, onToggle, onSelect, zoom, label, revealId, onRevealed, matches, critical }: WaterfallProps) {
  const prefs = usePrefs();
  const rowH = prefs.density === 'compact' ? 28 : 32;
  const barH = prefs.density === 'compact' ? 12 : 16;
  const scrollRef = React.useRef<HTMLDivElement>(null);
  const [width, setWidth] = React.useState(960);
  const [focusId, setFocusId] = React.useState<string | null>(null);

  React.useLayoutEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    const ro = new ResizeObserver(() => setWidth(el.clientWidth));
    ro.observe(el);
    setWidth(el.clientWidth);
    return () => ro.disconnect();
  }, []);

  const labelW = width < 640 ? LABEL_W_NARROW : LABEL_W;
  const trackW = Math.max(240, (width - labelW - PAD) * zoom);
  const span = Math.max(bounds.durationMs, 1);
  // Leave room on the right for the duration label of the last bar.
  const scale = (trackW - PAD - 72) / span;
  const x = (ms: number) => Math.max(0, (ms - bounds.startMs) * scale);
  const hasOpen = rows.some((r) => r.open);

  const virtualizer = useVirtualizer({
    count: rows.length,
    getScrollElement: () => scrollRef.current,
    estimateSize: () => rowH,
    overscan: 10,
    paddingStart: 32,
  });

  const indexOf = React.useCallback((id: string | null | undefined) => (id ? rows.findIndex((r) => r.span.span_id === id) : -1), [rows]);

  const focusRow = React.useCallback(
    (idx: number) => {
      const r = rows[idx];
      if (!r) return;
      setFocusId(r.span.span_id);
      virtualizer.scrollToIndex(idx, { align: 'auto' });
      requestAnimationFrame(() => {
        scrollRef.current?.querySelector<HTMLElement>(`[data-row-id="${CSS.escape(r.span.span_id)}"]`)?.focus({ preventScroll: true });
      });
    },
    [rows, virtualizer],
  );

  React.useEffect(() => {
    if (!revealId) return;
    const idx = indexOf(revealId);
    if (idx >= 0) {
      setFocusId(revealId);
      virtualizer.scrollToIndex(idx, { align: 'center' });
      onRevealed?.();
    }
  }, [revealId, indexOf, virtualizer, onRevealed]);

  const activeId = focusId && indexOf(focusId) >= 0 ? focusId : (selectedId ?? rows[0]?.span.span_id ?? null);

  const onKeyDown = (e: React.KeyboardEvent) => {
    if (e.metaKey || e.ctrlKey || e.altKey) return;
    const idx = indexOf(activeId);
    const r = rows[idx];
    switch (e.key) {
      case 'ArrowDown':
      case 'j':
        e.preventDefault();
        focusRow(Math.min(rows.length - 1, idx + 1));
        break;
      case 'ArrowUp':
      case 'k':
        e.preventDefault();
        focusRow(Math.max(0, idx - 1));
        break;
      case 'Home':
        e.preventDefault();
        focusRow(0);
        break;
      case 'End':
        e.preventDefault();
        focusRow(rows.length - 1);
        break;
      case 'ArrowRight':
        if (!r) break;
        e.preventDefault();
        if (r.childCount && collapsed.has(r.span.span_id)) onToggle(r.span.span_id);
        else if (r.childCount) focusRow(idx + 1);
        break;
      case 'ArrowLeft':
        if (!r) break;
        e.preventDefault();
        if (r.childCount && !collapsed.has(r.span.span_id)) onToggle(r.span.span_id);
        else if (r.path.length) focusRow(indexOf(r.path[r.path.length - 1]));
        break;
      case 'Enter':
      case ' ':
        if (!r) break;
        e.preventDefault();
        onSelect(r.span.span_id);
        break;
      default:
    }
  };

  const step = tickStep(span / zoom, Math.max(3, Math.floor(trackW / zoom / 140)));
  const ticks: number[] = [];
  for (let t = 0; t <= span + 1 && ticks.length < 400; t += step) ticks.push(t);

  return (
    <div
      ref={scrollRef}
      role="treegrid"
      aria-label={label}
      aria-rowcount={rows.length}
      onKeyDown={onKeyDown}
      className="relative min-h-0 flex-1 overflow-auto"
      style={{ scrollPaddingTop: 32 }}
      data-gf="waterfall"
    >
      <div className="relative" style={{ width: labelW + trackW + PAD, height: virtualizer.getTotalSize() }}>
        {/* Sticky time header */}
        <div role="row" className="sticky top-0 z-10 flex h-8 border-b border-border bg-background">
          <div role="columnheader" className="sticky left-0 z-10 flex shrink-0 items-center border-r border-border bg-background px-3 text-xs font-medium text-muted-foreground" style={{ width: labelW }}>
            Span
          </div>
          <div role="columnheader" aria-label="Time from the start of the trace" className="relative shrink-0" style={{ width: trackW }}>
            {ticks.map((t) => (
              <span key={t} className="absolute top-0 flex h-full items-center pl-1 text-2xs whitespace-nowrap text-muted-foreground tabular-nums" style={{ left: t * scale + PAD }}>
                {t === 0 ? '0' : duration(t)}
              </span>
            ))}
            {hasOpen && now >= bounds.startMs ? (
              <span className="absolute top-1.5 rounded-sm bg-primary px-1 text-2xs font-medium text-primary-foreground" style={{ left: Math.min(x(now) + PAD, trackW - 32) }}>
                Now
              </span>
            ) : null}
          </div>
        </div>

        {/* Grid lines and the now marker, behind the rows */}
        <div aria-hidden className="pointer-events-none absolute top-8 bottom-0" style={{ left: labelW, width: trackW }}>
          {ticks.map((t) => (
            <span key={t} className="absolute top-0 bottom-0 w-px bg-border" style={{ left: t * scale + PAD }} />
          ))}
          {hasOpen ? <span className="absolute top-0 bottom-0 w-px bg-primary" style={{ left: x(now) + PAD }} /> : null}
        </div>

        {virtualizer.getVirtualItems().map((vi) => {
          const r = rows[vi.index]!;
          const id = r.span.span_id;
          const s = statusOf('span', r.span.status);
          const selected = id === selectedId;
          const isCollapsed = collapsed.has(id);
          const left = x(r.startMs) + PAD;
          const w = Math.max(2, (r.endMs - r.startMs) * scale);
          const d = duration(r.endMs - r.startMs);
          const labelRight = left + w + 72 <= trackW;
          const match = matches?.has(id) ?? false;
          const onPath = critical ? critical.has(id) : false;
          const dim = !!critical && !onPath;
          return (
            <div
              key={id}
              role="row"
              data-row-id={id}
              aria-level={r.depth + 1}
              aria-expanded={r.childCount ? !isCollapsed : undefined}
              aria-selected={selected}
              aria-label={rowName(r, r.startMs - bounds.startMs, `${match ? ', matches the search' : ''}${onPath ? ', on the critical path' : ''}`)}
              data-match={match || undefined}
              data-critical={onPath || undefined}
              tabIndex={id === activeId ? 0 : -1}
              onFocus={() => setFocusId(id)}
              onClick={() => onSelect(id)}
              className={cn(
                'absolute left-0 flex cursor-default outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset',
                selected ? 'bg-accent' : 'hover:bg-accent',
              )}
              style={{ top: vi.start, height: rowH, width: labelW + trackW + PAD }}
            >
              <div
                role="gridcell"
                className={cn(
                  'sticky left-0 z-[5] flex shrink-0 items-center gap-1.5 border-r border-border pr-2',
                  selected ? 'bg-accent' : match ? 'bg-warn-subtle' : 'bg-background',
                  r.span.status === 'error' && 'shadow-[inset_2px_0_0_var(--danger)]',
                  dim && 'text-muted-foreground',
                )}
                style={{ width: labelW, paddingLeft: 8 + r.depth * 16 }}
              >
                {r.childCount ? (
                  <button
                    type="button"
                    tabIndex={-1}
                    aria-label={isCollapsed ? `Expand ${r.span.name}` : `Collapse ${r.span.name}`}
                    onClick={(e) => {
                      e.stopPropagation();
                      onToggle(id);
                    }}
                    className="inline-flex size-5 shrink-0 items-center justify-center rounded-sm text-muted-foreground hover:bg-muted hover:text-foreground"
                  >
                    <ChevronRight className={cn('size-3.5 transition-transform duration-100', !isCollapsed && 'rotate-90')} strokeWidth={1.5} />
                  </button>
                ) : (
                  <span className="w-5 shrink-0" />
                )}
                <KindIcon kind={r.span.kind} />
                <span className={cn('min-w-0 truncate text-sm', r.depth === 0 && 'font-medium')}>{r.span.name}</span>
                {isCollapsed && r.childCount ? <span className="shrink-0 text-xs text-muted-foreground tabular-nums">+{r.childCount}</span> : null}
                {isCollapsed && r.errorsBelow && r.span.status !== 'error' ? (
                  <span className="ml-auto flex shrink-0 items-center gap-1 text-xs text-danger-text" aria-hidden>
                    <StatusIcon glyph="x" tone="danger" size={12} />
                    {r.errorsBelow}
                  </span>
                ) : null}
              </div>
              <div role="gridcell" className="relative shrink-0" style={{ width: trackW }}>
                <Tooltip
                  content={
                    <span className="flex flex-col gap-0.5">
                      <span className="font-medium">{r.span.name}</span>
                      <span>
                        {s.label} · {d ?? 'Unknown'}
                        {r.open ? ' so far' : ''}
                      </span>
                      <span>Starts at +{duration(r.startMs - bounds.startMs) ?? '0 ms'}</span>
                      {r.span.events?.length ? <span>{r.span.events.length} events</span> : null}
                    </span>
                  }
                >
                  {(() => {
                    const bar = (
                      <span
                        className={cn(
                          'relative shrink-0 rounded-sm',
                          toneFill[s.tone],
                          r.open && 'running-stripe animate-stripe',
                          dim && 'opacity-30',
                          onPath && 'outline-2 outline-offset-1 outline-foreground/70',
                        )}
                        style={{ width: w, height: barH }}
                        data-status={r.span.status}
                      >
                        {(r.span.events ?? []).slice(0, 40).map((ev, i) => {
                          const t = Date.parse(ev.time);
                          if (!Number.isFinite(t)) return null;
                          const ex = Math.min(w - 1, Math.max(0, (t - r.startMs) * scale));
                          return <span key={i} className="absolute top-0.5 bottom-0.5 w-px bg-background" style={{ left: ex }} aria-hidden />;
                        })}
                      </span>
                    );
                    const glyph = <StatusIcon glyph={s.glyph} tone={s.tone} size={12} />;
                    const text = <span className="text-xs whitespace-nowrap text-muted-foreground tabular-nums">{d}</span>;
                    // Glyph at the bar's left end; the duration after the bar, or before the glyph near the right edge.
                    return labelRight ? (
                      <div className="absolute top-0 flex h-full items-center gap-1" style={{ left: Math.max(0, left - 16) }}>
                        {glyph}
                        {bar}
                        {text}
                      </div>
                    ) : (
                      <div className="absolute top-0 flex h-full items-center gap-1" style={{ right: Math.max(0, trackW - left - w) }}>
                        {text}
                        {glyph}
                        {bar}
                      </div>
                    );
                  })()}
                </Tooltip>
              </div>
            </div>
          );
        })}
      </div>
    </div>
  );
}

// Timeline (Gantt) for missions: rows grouped by project,
// one bar per mission from its start to its end (or now), stages as child
// rows, a now line, zoom levels, and the same rows as a table. Bars are read
// only: mission times are recorded, never scheduled by hand.
import { ChevronRight } from 'lucide-react';
import * as React from 'react';
import { StatusIcon } from '@/components/console/status';
import { Tooltip } from '@/components/ui/tooltip';
import { cn } from '@/lib/cn';
import { duration, shortDate } from '@/lib/format';
import { usePrefs } from '@/lib/prefs';
import { statusOf, toneFill, type MachineName } from '@/status/status-map';

export interface TimelineBar {
  start: number;
  end: number | null;
  status: string;
  machine: MachineName;
}

export interface TimelineRow {
  id: string;
  label: React.ReactNode;
  /** Plain text for accessible names and tooltips. */
  text: string;
  bar?: TimelineBar;
  children?: TimelineRow[];
  onOpen?: () => void;
}

export interface TimelineGroup {
  id: string;
  label: React.ReactNode;
  text: string;
  rows: TimelineRow[];
}

export type TimelineZoom = 'hour' | 'day' | 'week' | 'month';

const HOUR = 3_600_000;
const DAY = 24 * HOUR;
const zoomScale: Record<TimelineZoom, { pxPerMs: number; fine: number; label: string }> = {
  hour: { pxPerMs: 160 / HOUR, fine: HOUR / 4, label: 'Hour' },
  day: { pxPerMs: 16 / HOUR, fine: 3 * HOUR, label: 'Day' },
  week: { pxPerMs: 48 / DAY, fine: DAY, label: 'Week' },
  month: { pxPerMs: 6 / DAY, fine: 7 * DAY, label: 'Month' },
};
export const timelineZooms = (Object.keys(zoomScale) as TimelineZoom[]).map((z) => ({ value: z, label: zoomScale[z].label }));

const LABEL_W = 280;

function fineLabel(t: number, zoom: TimelineZoom): string {
  const d = new Date(t);
  const hm = `${String(d.getHours()).padStart(2, '0')}:${String(d.getMinutes()).padStart(2, '0')}`;
  if (zoom === 'hour') return d.getMinutes() === 0 ? hm : '';
  if (zoom === 'day') return hm;
  if (zoom === 'week') return `${['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'][d.getDay()]} ${d.getDate()}`;
  return String(d.getDate());
}

function alignDown(t: number, step: number, zoom: TimelineZoom): number {
  const d = new Date(t);
  if (zoom === 'week' || zoom === 'month') {
    d.setHours(0, 0, 0, 0);
    if (zoom === 'month') d.setDate(d.getDate() - ((d.getDay() + 6) % 7)); // Monday
    return d.getTime();
  }
  const offset = d.getTimezoneOffset() * 60_000;
  return Math.floor((t - offset) / step) * step + offset;
}

interface FlatRow {
  kind: 'group' | 'row' | 'child';
  id: string;
  depth: number;
  row?: TimelineRow;
  group?: TimelineGroup;
}

export function Timeline({
  groups,
  zoom,
  now,
  label,
  scrollToNowSignal,
}: {
  groups: TimelineGroup[];
  zoom: TimelineZoom;
  now: number;
  label: string;
  /** Change this number to scroll to now (the `0` key). */
  scrollToNowSignal?: number;
}) {
  const prefs = usePrefs();
  const rowH = prefs.density === 'compact' ? 28 : 32;
  const barH = prefs.density === 'compact' ? 12 : 16;
  const [collapsed, setCollapsed] = React.useState<Set<string>>(new Set());
  const [expanded, setExpanded] = React.useState<Set<string>>(new Set());
  const [focus, setFocus] = React.useState(0);
  const scrollRef = React.useRef<HTMLDivElement>(null);

  const bars = groups.flatMap((g) => g.rows.flatMap((r) => [r.bar, ...(r.children ?? []).map((c) => c.bar)])).filter((b): b is TimelineBar => !!b);
  const { pxPerMs, fine } = zoomScale[zoom];
  const minStart = bars.length ? Math.min(...bars.map((b) => b.start)) : now - DAY;
  const maxEnd = Math.max(now, ...bars.map((b) => b.end ?? now));
  const start = alignDown(minStart - fine, fine, zoom);
  const end = maxEnd + fine * 2;
  const width = Math.max(600, (end - start) * pxPerMs);
  const x = (t: number) => (t - start) * pxPerMs;

  const flat: FlatRow[] = [];
  for (const g of groups) {
    flat.push({ kind: 'group', id: `g:${g.id}`, depth: 0, group: g });
    if (collapsed.has(g.id)) continue;
    for (const r of g.rows) {
      flat.push({ kind: 'row', id: r.id, depth: 1, row: r });
      if (expanded.has(r.id)) for (const c of r.children ?? []) flat.push({ kind: 'child', id: `${r.id}:${c.id}`, depth: 2, row: c });
    }
  }

  const ticks: number[] = [];
  for (let t = start; t <= end && ticks.length < 2000; t += fine) ticks.push(t);
  const days: number[] = [];
  {
    const d = new Date(start);
    d.setHours(0, 0, 0, 0);
    if (zoom === 'month' || zoom === 'week') d.setDate(1);
    for (let t = d.getTime(); t <= end && days.length < 400; ) {
      if (t >= start) days.push(t);
      const n = new Date(t);
      if (zoom === 'month' || zoom === 'week') n.setMonth(n.getMonth() + 1);
      else n.setDate(n.getDate() + 1);
      t = n.getTime();
    }
  }

  React.useEffect(() => {
    const el = scrollRef.current;
    if (!el) return;
    el.scrollLeft = Math.max(0, x(now) - (el.clientWidth - LABEL_W) * 0.7);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [zoom, scrollToNowSignal]);

  const focusAt = (i: number) => {
    const n = Math.max(0, Math.min(flat.length - 1, i));
    setFocus(n);
    requestAnimationFrame(() => scrollRef.current?.querySelector<HTMLElement>(`[data-tl-index="${n}"]`)?.focus());
  };

  const onKeyDown = (e: React.KeyboardEvent) => {
    const r = flat[focus];
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      focusAt(focus + 1);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      focusAt(focus - 1);
    } else if (e.key === 'ArrowRight' && r) {
      e.preventDefault();
      if (r.kind === 'group') setCollapsed((p) => new Set([...p].filter((x) => x !== r.group!.id)));
      if (r.kind === 'row' && r.row?.children?.length) setExpanded((p) => new Set(p).add(r.row!.id));
    } else if (e.key === 'ArrowLeft' && r) {
      e.preventDefault();
      if (r.kind === 'group') setCollapsed((p) => new Set(p).add(r.group!.id));
      if (r.kind === 'row') setExpanded((p) => new Set([...p].filter((x) => x !== r.row!.id)));
    } else if (e.key === 'Enter' && r?.row?.onOpen) {
      e.preventDefault();
      r.row.onOpen();
    }
  };

  return (
    <div ref={scrollRef} role="grid" aria-label={label} aria-rowcount={flat.length} onKeyDown={onKeyDown} className="relative min-h-0 flex-1 overflow-auto" data-gf="timeline">
      <div className="relative" style={{ width: LABEL_W + width }}>
        <div role="row" className="sticky top-0 z-10 flex border-b border-border bg-background">
          <div role="columnheader" className="sticky left-0 z-10 flex h-12 shrink-0 items-end border-r border-border bg-background px-3 pb-1.5 text-xs font-medium text-muted-foreground" style={{ width: LABEL_W }}>
            Project / mission
          </div>
          <div role="columnheader" aria-label="Time" className="relative h-12 shrink-0" style={{ width }}>
            {days.map((t) => (
              <span key={`d${t}`} className="absolute top-0 flex h-6 items-center border-l border-border pl-1 text-2xs whitespace-nowrap text-muted-foreground tabular-nums" style={{ left: x(t) }}>
                {zoom === 'month' || zoom === 'week' ? new Date(t).toLocaleString('en-GB', { month: 'short', year: 'numeric' }) : shortDate(t)}
              </span>
            ))}
            {ticks.map((t) => {
              const l = fineLabel(t, zoom);
              return l ? (
                <span key={t} className="absolute top-6 flex h-6 items-center pl-1 text-2xs whitespace-nowrap text-muted-foreground tabular-nums" style={{ left: x(t) }}>
                  {l}
                </span>
              ) : null;
            })}
            <span className="absolute top-6 z-[1] rounded-sm bg-primary px-1 text-2xs font-medium text-primary-foreground" style={{ left: x(now) + 2 }}>
              Now
            </span>
          </div>
        </div>
        <div aria-hidden className="pointer-events-none absolute top-12 bottom-0" style={{ left: LABEL_W, width }}>
          {ticks.map((t) => (
            <span key={t} className={cn('absolute top-0 bottom-0 w-px', fineLabel(t, zoom) ? 'bg-border' : 'bg-border/50')} style={{ left: x(t) }} />
          ))}
          <span className="absolute top-0 bottom-0 w-px bg-primary" style={{ left: x(now) }} />
        </div>
        {flat.map((f, i) => {
          if (f.kind === 'group') {
            const g = f.group!;
            const open = !collapsed.has(g.id);
            return (
              <div
                key={f.id}
                role="row"
                data-tl-index={i}
                tabIndex={i === focus ? 0 : -1}
                aria-expanded={open}
                aria-level={1}
                onFocus={() => setFocus(i)}
                onClick={() => setCollapsed((p) => (open ? new Set(p).add(g.id) : new Set([...p].filter((x) => x !== g.id))))}
                className="relative flex cursor-default bg-muted outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                style={{ height: rowH }}
              >
                <div role="rowheader" className="sticky left-0 z-[5] flex shrink-0 items-center gap-1.5 bg-muted px-2" style={{ width: LABEL_W }}>
                  <ChevronRight className={cn('size-3.5 text-muted-foreground transition-transform duration-100', open && 'rotate-90')} strokeWidth={1.5} aria-hidden />
                  <span className="truncate text-sm font-medium">{g.label}</span>
                  <span className="text-xs text-muted-foreground tabular-nums">{g.rows.length}</span>
                </div>
              </div>
            );
          }
          const r = f.row!;
          const b = r.bar;
          const s = b ? statusOf(b.machine, b.status) : null;
          const barStart = b ? x(b.start) : 0;
          const barW = b ? Math.max(3, ((b.end ?? now) - b.start) * pxPerMs) : 0;
          const d = b ? duration((b.end ?? now) - b.start) : null;
          const canExpand = f.kind === 'row' && !!r.children?.length;
          const isExpanded = expanded.has(r.id);
          const name = `${r.text}${s ? `, ${s.label}` : ''}${d ? `, ${d}${b && b.end === null ? ' so far' : ''}` : ''}${b ? `, from ${shortDate(b.start, true)}` : ''}`;
          return (
            <div
              key={f.id}
              role="row"
              data-tl-index={i}
              tabIndex={i === focus ? 0 : -1}
              aria-level={f.depth + 1}
              aria-expanded={canExpand ? isExpanded : undefined}
              aria-label={name}
              onFocus={() => setFocus(i)}
              onClick={() => r.onOpen?.()}
              className={cn('relative flex outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset', r.onOpen && 'cursor-pointer')}
              style={{ height: rowH }}
            >
              <div role="rowheader" className="sticky left-0 z-[5] flex shrink-0 items-center gap-1.5 border-r border-border bg-background pr-2" style={{ width: LABEL_W, paddingLeft: 8 + (f.depth - 1) * 16 }}>
                {canExpand ? (
                  <button
                    type="button"
                    tabIndex={-1}
                    aria-label={isExpanded ? 'Hide stages' : 'Show stages'}
                    onClick={(e) => {
                      e.stopPropagation();
                      setExpanded((p) => (isExpanded ? new Set([...p].filter((x) => x !== r.id)) : new Set(p).add(r.id)));
                    }}
                    className="inline-flex size-5 shrink-0 items-center justify-center rounded-sm text-muted-foreground hover:bg-muted"
                  >
                    <ChevronRight className={cn('size-3.5 transition-transform duration-100', isExpanded && 'rotate-90')} strokeWidth={1.5} />
                  </button>
                ) : (
                  <span className="w-5 shrink-0" />
                )}
                <span className="flex min-w-0 items-center gap-1.5 truncate text-sm">{r.label}</span>
              </div>
              {b && s ? (
                <Tooltip content={name}>
                  <div className="absolute top-0 flex h-full items-center gap-1" style={{ left: LABEL_W + Math.max(0, barStart - 16) }}>
                    <StatusIcon glyph={s.glyph} tone={s.tone} size={12} />
                    <span className={cn('rounded-sm', toneFill[s.tone], b.end === null && s.tone === 'info' && 'running-stripe animate-stripe')} style={{ width: barW, height: f.kind === 'child' ? barH - 4 : barH }} />
                    <span className="text-xs whitespace-nowrap text-muted-foreground tabular-nums">{d}</span>
                  </div>
                </Tooltip>
              ) : null}
            </div>
          );
        })}
      </div>
    </div>
  );
}

/** The table alternative of the timeline (Show as table). */
export function TimelineTable({ groups, now }: { groups: TimelineGroup[]; now: number }) {
  return (
    <div className="min-h-0 flex-1 overflow-auto">
      <table className="w-full border-separate border-spacing-0 text-sm" aria-label="Missions timeline as a table">
        <thead className="sticky top-0 bg-background">
          <tr>
            {['Project', 'Mission', 'Status', 'Started', 'Ended', 'Duration'].map((h) => (
              <th key={h} scope="col" className="h-8 border-b border-border px-3 text-left text-xs font-medium text-muted-foreground">
                {h}
              </th>
            ))}
          </tr>
        </thead>
        <tbody>
          {groups.flatMap((g) =>
            g.rows.map((r) => (
              <tr key={r.id} className="hover:bg-accent" onClick={() => r.onOpen?.()}>
                <td className="h-row border-b border-border px-3">{g.text}</td>
                <td className="border-b border-border px-3">{r.label}</td>
                <td className="border-b border-border px-3">{r.bar ? <StatusPillInline machine={r.bar.machine} value={r.bar.status} /> : null}</td>
                <td className="border-b border-border px-3 tabular-nums">{r.bar ? shortDate(r.bar.start, true) : 'Unknown'}</td>
                <td className="border-b border-border px-3 tabular-nums">{r.bar?.end ? shortDate(r.bar.end, true) : <span className="text-muted-foreground">Not yet</span>}</td>
                <td className="border-b border-border px-3 tabular-nums">{r.bar ? duration((r.bar.end ?? now) - r.bar.start) : 'Unknown'}</td>
              </tr>
            )),
          )}
        </tbody>
      </table>
    </div>
  );
}

function StatusPillInline({ machine, value }: { machine: MachineName; value: string }) {
  const s = statusOf(machine, value);
  return (
    <span className="inline-flex items-center gap-1.5 text-xs text-muted-foreground">
      <StatusIcon glyph={s.glyph} tone={s.tone} />
      {s.label}
    </span>
  );
}

// The board: one column per status in status-map order, on the
// --board canvas, 288px columns, flat cards with a hairline. Columns for
// values the map doesn't know are appended, never dropped.
import * as React from 'react';
import { StatusIcon } from '@/components/console/status';
import { cn } from '@/lib/cn';
import { statusOf, statusOrder, type MachineName } from '@/status/status-map';

export interface BoardProps<T> {
  machine: MachineName;
  items: T[];
  statusOf: (item: T) => string;
  keyOf: (item: T) => string;
  renderCard: (item: T) => React.ReactNode;
  /** Statuses always shown as columns even when empty. Others appear only when they hold cards. */
  columns?: string[];
  label: string;
  emptyHint?: (statusLabel: string) => string;
}

const PAGE = 50;

export function Board<T>({ machine, items, statusOf: getStatus, keyOf, renderCard, columns, label, emptyHint }: BoardProps<T>) {
  const groups = new Map<string, T[]>();
  for (const it of items) {
    const s = (getStatus(it) || 'unknown').toLowerCase();
    groups.set(s, [...(groups.get(s) ?? []), it]);
  }
  const order = statusOrder(machine);
  const base = columns ?? order.filter((s) => groups.has(s));
  const extra = [...groups.keys()].filter((s) => !base.includes(s)).sort((a, b) => {
    const ia = order.indexOf(a);
    const ib = order.indexOf(b);
    return (ia < 0 ? 999 : ia) - (ib < 0 ? 999 : ib);
  });
  const cols = [...base, ...extra];
  const [shown, setShown] = React.useState<Record<string, number>>({});

  return (
    <div role="region" aria-label={label} className="flex min-h-0 flex-1 gap-2 overflow-x-auto bg-board px-page py-3" data-gf="board">
      {cols.map((status) => {
        const s = statusOf(machine, status);
        const list = groups.get(status) ?? [];
        const limit = shown[status] ?? PAGE;
        return (
          <section key={status} aria-label={`${s.label}, ${list.length}`} className="flex w-[288px] shrink-0 flex-col [[data-density=compact]_&]:w-[272px]">
            <header className="sticky top-0 flex h-9 shrink-0 items-center gap-2 px-1">
              <StatusIcon glyph={s.glyph} tone={s.tone} />
              <h3 className="text-sm font-medium">{s.label}</h3>
              <span className="text-xs text-muted-foreground tabular-nums">{list.length}</span>
            </header>
            <ol className="flex min-h-0 flex-1 flex-col gap-2 overflow-y-auto pb-2">
              {list.length === 0 ? <li className="px-1 text-xs text-subtle-foreground">{emptyHint ? emptyHint(s.label) : `Nothing in ${s.label}`}</li> : null}
              {list.slice(0, limit).map((it) => (
                <li key={keyOf(it)}>{renderCard(it)}</li>
              ))}
              {list.length > limit ? (
                <li>
                  <button
                    type="button"
                    className="h-7 w-full rounded-lg text-sm text-muted-foreground outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
                    onClick={() => setShown((p) => ({ ...p, [status]: limit + PAGE }))}
                  >
                    Show {Math.min(PAGE, list.length - limit)} more
                  </button>
                </li>
              ) : null}
            </ol>
          </section>
        );
      })}
    </div>
  );
}

/** A board card: --board-card surface, hairline, 12px padding, hover border --input. */
export function BoardCard({ children, className, ...props }: React.ComponentProps<'div'>) {
  return (
    <div
      data-gf="board-card"
      className={cn(
        'flex min-h-[72px] flex-col gap-2 rounded-lg border border-border bg-board-card p-3 transition-colors duration-100 hover:border-input has-[a:focus-visible]:ring-2 has-[a:focus-visible]:ring-ring [[data-density=compact]_&]:min-h-14',
        className,
      )}
      {...props}
    >
      {children}
    </div>
  );
}

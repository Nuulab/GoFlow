import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { NewNode } from '../core/store';
import type { Catalog } from '../core/types';
import { DND_TYPE } from './canvas';
import { ActionIcon, categoryColor, Icon, logicMeta } from './icons';

export interface PaletteItem {
  key: string;
  spec: NewNode;
  name: string;
  description: string;
  icon: string;
  color: string;
  group: string;
}

const LOGIC_ITEMS: { type: NewNode['type']; description: string }[] = [
  { type: 'condition', description: 'Branch into Yes / No paths' },
  { type: 'parallel', description: 'Run several lanes at the same time' },
  { type: 'delay', description: 'Pause for a duration or until a time' },
  { type: 'wait_for_event', description: 'Pause until another event arrives' },
];

export function paletteItems(catalog: Catalog): PaletteItem[] {
  const items: PaletteItem[] = LOGIC_ITEMS.map((l) => {
    const m = logicMeta(l.type)!;
    return { key: `logic:${l.type}`, spec: { type: l.type }, name: m.label, description: l.description, icon: m.icon, color: m.color, group: 'Logic' };
  });
  for (const a of catalog.actions) {
    items.push({
      key: `action:${a.kind}`,
      spec: { type: 'action', action: a.kind },
      name: a.name,
      description: a.description ?? '',
      icon: a.icon ?? 'bolt',
      color: categoryColor(a.category),
      group: a.category || 'Actions',
    });
  }
  return items;
}

function score(it: PaletteItem, q: string): number {
  if (!q) return 1;
  const name = it.name.toLowerCase();
  const hay = `${name} ${it.description} ${it.group} ${it.spec.action ?? ''}`.toLowerCase();
  if (name.startsWith(q)) return 3;
  if (name.includes(q)) return 2;
  return q.split(/\s+/).every((w) => hay.includes(w)) ? 1 : 0;
}

export interface PaletteProps {
  catalog: Catalog;
  /** Click / Enter adds the item (the editor decides where). */
  onPick: (spec: NewNode) => void;
  /** Shown above the list when inserting at a specific place. */
  context?: string;
  onClose?: () => void;
  autoFocus?: boolean;
}

export function Palette(p: PaletteProps) {
  const [q, setQ] = useState('');
  const [active, setActive] = useState(0);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const all = useMemo(() => paletteItems(p.catalog), [p.catalog]);
  const query = q.trim().toLowerCase();
  const shown = useMemo(
    () =>
      all
        .map((it) => ({ it, s: score(it, query) }))
        .filter((x) => x.s > 0)
        .sort((a, b) => (query ? b.s - a.s : 0))
        .map((x) => x.it),
    [all, query],
  );
  const groups = useMemo(() => {
    if (query) return [['Results', shown] as const];
    const m = new Map<string, PaletteItem[]>();
    for (const it of shown) {
      if (!m.has(it.group)) m.set(it.group, []);
      m.get(it.group)!.push(it);
    }
    return [...m.entries()];
  }, [shown, query]);
  const flat = groups.flatMap(([, items]) => items);

  useEffect(() => setActive(0), [query]);
  useEffect(() => {
    if (p.autoFocus) input.current?.focus();
  }, [p.autoFocus, p.context]);
  useEffect(() => {
    list.current?.querySelector('[aria-selected="true"]')?.scrollIntoView?.({ block: 'nearest' });
  }, [active]);

  const onKey = (e: KeyboardEvent) => {
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActive((a) => Math.min(flat.length - 1, a + 1));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActive((a) => Math.max(0, a - 1));
    } else if (e.key === 'Enter') {
      e.preventDefault();
      if (flat[active]) p.onPick(flat[active].spec);
    } else if (e.key === 'Escape' && p.onClose) {
      e.preventDefault();
      e.stopPropagation();
      p.onClose();
    }
  };

  let idx = -1;
  return (
    <aside class="palette" aria-label="Steps">
      <div class="search">
        <Icon name="search" size={14} />
        <input
          ref={input}
          class="input"
          type="search"
          placeholder="Search actions and logic"
          value={q}
          role="combobox"
          aria-expanded="true"
          aria-controls="gf-palette-list"
          aria-activedescendant={flat[active] ? `gf-pi-${active}` : undefined}
          aria-label="Search steps"
          onInput={(e) => setQ((e.target as HTMLInputElement).value)}
          onKeyDown={onKey as any}
        />
      </div>
      {p.context && (
        <div class="ptip" style={{ margin: '0 12px 4px', display: 'flex', alignItems: 'center', gap: '8px' }}>
          <Icon name="plus" size={13} /> <span style={{ flex: 1 }}>{p.context}</span>
          {p.onClose && (
            <button class="btn sm icon ghost" aria-label="Cancel" onClick={p.onClose}>
              <Icon name="x" size={13} />
            </button>
          )}
        </div>
      )}
      <div class="list" id="gf-palette-list" role="listbox" aria-label="Available steps" ref={list}>
        {groups.map(([group, items]) => (
          <div key={group} role="group" aria-label={group}>
            <h3>{group}</h3>
            {items.map((it) => {
              idx++;
              const i = idx;
              return (
                <button
                  key={it.key}
                  id={`gf-pi-${i}`}
                  class="pitem"
                  role="option"
                  aria-selected={i === active}
                  draggable
                  tabIndex={-1}
                  title={`${it.name}: drag onto the canvas or click to add`}
                  onMouseEnter={() => setActive(i)}
                  onClick={() => p.onPick(it.spec)}
                  onDragStart={(e) => {
                    e.dataTransfer?.setData(DND_TYPE, JSON.stringify(it.spec));
                    e.dataTransfer!.effectAllowed = 'copy';
                  }}
                >
                  <ActionIcon icon={it.icon} color={it.color} />
                  <span class="meta">
                    <span class="name" style={{ display: 'block' }}>{it.name}</span>
                    {it.description && <span class="desc">{it.description}</span>}
                  </span>
                </button>
              );
            })}
          </div>
        ))}
        {!flat.length && (
          <div class="empty">
            No steps match “{q}”.
            <br />
            Try another word, or ask your admin for more actions.
          </div>
        )}
      </div>
      <div class="ptip hide-narrow">
        Drag a step onto a <b>+</b> on the canvas, or press <span class="kbd">Enter</span> to add it after the selected step.
      </div>
    </aside>
  );
}

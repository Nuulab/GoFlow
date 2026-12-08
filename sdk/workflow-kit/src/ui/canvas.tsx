import { Fragment, type ComponentChildren } from 'preact';
import { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'preact/hooks';
import type { Layout } from '../core/layout';
import type { InsertTarget, NewNode, Selection } from '../core/store';
import { TRIGGER_SOURCE, type Catalog, type Definition, type Issue, type Position, type Run } from '../core/types';
import { nodeDuration, nodeMeta, StatusIcon, triggerMeta, type NodeMeta } from './common';
import { ActionIcon, Icon } from './icons';

export const DND_TYPE = 'application/x-goflow-node';

export interface CanvasProps {
  def: Definition;
  layout: Layout;
  catalog: Catalog;
  issues?: Issue[];
  selection?: Selection;
  run?: Run | null;
  readonly?: boolean;
  touch?: boolean;
  /** Changing it re-fits the view (e.g. a different workflow or run). */
  fitKey?: string;
  label?: string;
  onSelect?: (sel: Selection) => void;
  onOpen?: (sel: Selection) => void;
  onInsert?: (target: InsertTarget) => void;
  onDrop?: (spec: NewNode, target: InsertTarget) => void;
  onConnect?: (from: string, to: string, handle?: string) => void;
  onMove?: (id: string, at: Position) => void;
  onDelete?: (sel: Selection) => void;
  onAutoLayout?: () => void;
  children?: ComponentChildren;
  activeTarget?: string;
}

interface View {
  x: number;
  y: number;
  k: number;
}

const MIN_K = 0.25;
const MAX_K = 2;
const clamp = (v: number, a: number, b: number) => Math.min(b, Math.max(a, v));

export function Canvas(p: CanvasProps) {
  const ref = useRef<HTMLDivElement>(null);
  const [view, setView] = useState<View>({ x: 0, y: 40, k: 1 });
  const [animate, setAnimate] = useState(false);
  const [size, setSize] = useState({ w: 800, h: 600 });
  const [panning, setPanning] = useState(false);
  const [drag, setDrag] = useState<{ id: string; dx: number; dy: number } | null>(null);
  const [wire, setWire] = useState<{ from: string; handle?: string; x: number; y: number } | null>(null);
  const [dropHint, setDropHint] = useState<string | null>(null);
  const viewRef = useRef(view);
  viewRef.current = view;

  // Track the canvas size.
  useLayoutEffect(() => {
    const el = ref.current!;
    const measure = () => setSize({ w: el.clientWidth || 800, h: el.clientHeight || 600 });
    measure();
    if (typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  /** Fits the graph. comfortable keeps text readable (tall graphs start at the top; the minimap shows the rest). */
  const fit = useCallback(
    (smooth = true, comfortable = false) => {
      const b = p.layout.bounds;
      const pad = size.w < 600 ? 20 : 48;
      let k = Math.min((size.w - pad * 2) / Math.max(b.w, 1), (size.h - pad * 2) / Math.max(b.h, 1), 1);
      if (comfortable) k = Math.max(k, size.w < 600 ? 0.55 : 0.8);
      k = clamp(k, MIN_K, 1);
      const h = b.h * k;
      setAnimate(smooth);
      setView({ k, x: size.w / 2 - (b.x + b.w / 2) * k, y: h + pad * 2 <= size.h ? (size.h - h) / 2 - b.y * k : pad - b.y * k });
    },
    [p.layout.bounds.x, p.layout.bounds.y, p.layout.bounds.w, p.layout.bounds.h, size.w, size.h],
  );

  // Fit when a different workflow/run loads, and on resize until the user moves the view.
  const fitted = useRef<string | undefined>(undefined);
  const touched = useRef(false);
  useEffect(() => {
    if (size.w <= 1) return;
    if (fitted.current !== p.fitKey || !touched.current) {
      fitted.current = p.fitKey;
      touched.current = false;
      fit(false, true);
    }
  }, [p.fitKey, size.w, size.h, fit]);

  useEffect(() => {
    if (!animate) return;
    const t = setTimeout(() => setAnimate(false), 300);
    return () => clearTimeout(t);
  }, [animate, view]);

  const zoomAt = (k: number, cx = size.w / 2, cy = size.h / 2, smooth = false) => {
    touched.current = true;
    const v = viewRef.current;
    const nk = clamp(k, MIN_K, MAX_K);
    setAnimate(smooth);
    setView({ k: nk, x: cx - ((cx - v.x) / v.k) * nk, y: cy - ((cy - v.y) / v.k) * nk });
  };

  const toWorld = (clientX: number, clientY: number): Position => {
    const r = ref.current!.getBoundingClientRect();
    const v = viewRef.current;
    return { x: (clientX - r.left - v.x) / v.k, y: (clientY - r.top - v.y) / v.k };
  };

  /** Keep a node in view (keyboard navigation). */
  const reveal = (id: string) => {
    const b = p.layout.boxes[id];
    if (!b) return;
    const v = viewRef.current;
    const sx = b.x * v.k + v.x;
    const sy = b.y * v.k + v.y;
    let { x, y } = v;
    if (sx < 24) x += 24 - sx;
    if (sx + b.w * v.k > size.w - 24) x -= sx + b.w * v.k - (size.w - 24);
    if (sy < 24) y += 24 - sy;
    if (sy + b.h * v.k > size.h - 24) y -= sy + b.h * v.k - (size.h - 24);
    if (x !== v.x || y !== v.y) {
      touched.current = true;
      setAnimate(true);
      setView({ ...v, x, y });
    }
  };

  // Wheel: pinch / ctrl+wheel zooms at the pointer, plain wheel pans.
  useEffect(() => {
    const el = ref.current!;
    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      const r = el.getBoundingClientRect();
      if (e.ctrlKey || e.metaKey) {
        zoomAt(viewRef.current.k * Math.exp(-e.deltaY * 0.01), e.clientX - r.left, e.clientY - r.top);
      } else {
        touched.current = true;
        setAnimate(false);
        setView((v) => ({ ...v, x: v.x - e.deltaX, y: v.y - e.deltaY }));
      }
    };
    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  }, [size.w, size.h]);

  /* ───── pointer: pan background, drag nodes, connect ports ───── */
  const gesture = useRef<{ kind: 'pan' | 'node' | 'wire'; id?: string; handle?: string; sx: number; sy: number; vx: number; vy: number; moved: boolean; pointers: Map<number, Position>; pinch?: number } | null>(null);
  const pointers = useRef(new Map<number, Position>());

  const onPointerDown = (e: PointerEvent) => {
    if (e.button !== 0 && e.pointerType === 'mouse') return;
    const t = e.target as HTMLElement;
    pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (pointers.current.size === 2 && gesture.current) {
      const [a, b] = [...pointers.current.values()];
      gesture.current = { ...gesture.current, kind: 'pan', pinch: Math.hypot(a.x - b.x, a.y - b.y) };
      return;
    }
    if (t.closest('button.ins, button.slot, .overlay-ctl, .minimap, input, textarea, select, .edge-hit')) return;
    const port = t.closest<HTMLElement>('.port.out');
    const nodeEl = t.closest<HTMLElement>('.node');
    const v = viewRef.current;
    if (port && !p.readonly) {
      const w = toWorld(e.clientX, e.clientY);
      gesture.current = { kind: 'wire', id: port.dataset.id, handle: port.dataset.handle || undefined, sx: e.clientX, sy: e.clientY, vx: v.x, vy: v.y, moved: false, pointers: pointers.current };
      setWire({ from: port.dataset.id!, handle: port.dataset.handle || undefined, x: w.x, y: w.y });
    } else if (nodeEl) {
      gesture.current = { kind: 'node', id: nodeEl.dataset.id, sx: e.clientX, sy: e.clientY, vx: v.x, vy: v.y, moved: false, pointers: pointers.current };
    } else {
      gesture.current = { kind: 'pan', sx: e.clientX, sy: e.clientY, vx: v.x, vy: v.y, moved: false, pointers: pointers.current };
    }
    (e.currentTarget as HTMLElement).setPointerCapture?.(e.pointerId);
  };

  const onPointerMove = (e: PointerEvent) => {
    const g = gesture.current;
    if (pointers.current.has(e.pointerId)) pointers.current.set(e.pointerId, { x: e.clientX, y: e.clientY });
    if (!g) return;
    const dx = e.clientX - g.sx;
    const dy = e.clientY - g.sy;
    if (!g.moved && Math.hypot(dx, dy) < 4) return;
    g.moved = true;
    if (g.pinch && pointers.current.size === 2) {
      const [a, b] = [...pointers.current.values()];
      const d = Math.hypot(a.x - b.x, a.y - b.y);
      const r = ref.current!.getBoundingClientRect();
      zoomAt(viewRef.current.k * (d / g.pinch), (a.x + b.x) / 2 - r.left, (a.y + b.y) / 2 - r.top);
      g.pinch = d;
      return;
    }
    if (g.kind === 'pan') {
      touched.current = true;
      setPanning(true);
      setAnimate(false);
      setView((v) => ({ ...v, x: g.vx + dx, y: g.vy + dy }));
    } else if (g.kind === 'node' && !p.readonly) {
      setDrag({ id: g.id!, dx: dx / viewRef.current.k, dy: dy / viewRef.current.k });
    } else if (g.kind === 'wire') {
      const w = toWorld(e.clientX, e.clientY);
      setWire((cur) => (cur ? { ...cur, x: w.x, y: w.y } : cur));
    }
  };

  const onPointerUp = (e: PointerEvent) => {
    pointers.current.delete(e.pointerId);
    const g = gesture.current;
    gesture.current = null;
    setPanning(false);
    if (!g) return;
    if (g.kind === 'wire') {
      setWire(null);
      const root = ref.current!.getRootNode() as ShadowRoot | Document;
      const el = (root as any).elementFromPoint?.(e.clientX, e.clientY) as HTMLElement | null;
      const target = el?.closest<HTMLElement>('.node')?.dataset.id;
      if (target && target !== g.id && target !== TRIGGER_SOURCE) p.onConnect?.(g.id!, target, g.handle);
      return;
    }
    if (g.kind === 'node') {
      if (g.moved && drag && !p.readonly) {
        const b = p.layout.boxes[g.id!];
        if (b) p.onMove?.(g.id!, { x: b.x + drag.dx, y: b.y + drag.dy });
        setDrag(null);
        return;
      }
      setDrag(null);
      p.onSelect?.(g.id === TRIGGER_SOURCE ? { kind: 'trigger' } : { kind: 'node', id: g.id! });
      return;
    }
    if (!g.moved) p.onSelect?.(null);
  };

  /* ───── drop from the palette ───── */
  const nearestTarget = (clientX: number, clientY: number): { target: InsertTarget; key: string } => {
    const w = toWorld(clientX, clientY);
    let best: { target: InsertTarget; key: string; d: number } | null = null;
    for (const eg of p.layout.edges) {
      const d = Math.hypot(eg.mid.x - w.x, eg.mid.y - w.y);
      if (d < 48 && (!best || d < best.d)) best = { target: { kind: 'edge', edgeId: eg.id }, key: `edge:${eg.id}`, d };
    }
    for (const s of p.layout.slots) {
      const d = Math.hypot(s.at.x - w.x, s.at.y - w.y);
      if (d < 56 && (!best || d < best.d)) best = { target: slotTarget(s), key: s.key, d };
    }
    if (best) return best;
    for (const [id, b] of Object.entries(p.layout.boxes)) {
      if (w.x >= b.x && w.x <= b.x + b.w && w.y >= b.y && w.y <= b.y + b.h + 30) {
        const n = p.def.nodes.find((x) => x.id === id);
        if (id === TRIGGER_SOURCE || (n && n.type !== 'condition' && n.type !== 'parallel')) return { target: { kind: 'after', from: id }, key: `after:${id}` };
      }
    }
    return { target: { kind: 'free', at: { x: w.x - 124, y: w.y - 32 } }, key: 'free' };
  };

  const onDragOver = (e: DragEvent) => {
    if (p.readonly || !e.dataTransfer?.types.includes(DND_TYPE)) return;
    e.preventDefault();
    e.dataTransfer.dropEffect = 'copy';
    setDropHint(nearestTarget(e.clientX, e.clientY).key);
  };
  const onDrop = (e: DragEvent) => {
    const raw = e.dataTransfer?.getData(DND_TYPE);
    setDropHint(null);
    if (!raw || p.readonly) return;
    e.preventDefault();
    p.onDrop?.(JSON.parse(raw), nearestTarget(e.clientX, e.clientY).target);
  };

  /* ───── keyboard ───── */
  const order = useMemo(
    () =>
      Object.entries(p.layout.boxes)
        .sort(([, a], [, b]) => a.y - b.y || a.x - b.x)
        .map(([id]) => id),
    [p.layout],
  );

  const focusNode = (id: string) => {
    const el = ref.current?.querySelector<HTMLElement>(`.node[data-id="${CSS.escape(id)}"]`);
    el?.focus();
    reveal(id);
    p.onSelect?.(id === TRIGGER_SOURCE ? { kind: 'trigger' } : { kind: 'node', id });
  };

  const onNodeKey = (e: KeyboardEvent, id: string) => {
    const sel: Selection = id === TRIGGER_SOURCE ? { kind: 'trigger' } : { kind: 'node', id };
    const b = p.layout.boxes[id];
    const pick = (pred: (bx: { x: number; y: number }) => boolean, score: (bx: { x: number; y: number }) => number) => {
      let best: string | undefined;
      let bs = Infinity;
      for (const [oid, ob] of Object.entries(p.layout.boxes)) {
        if (oid === id || !pred(ob)) continue;
        const s = score(ob);
        if (s < bs) {
          bs = s;
          best = oid;
        }
      }
      return best;
    };
    switch (e.key) {
      case 'Enter':
      case ' ':
        e.preventDefault();
        p.onOpen?.(sel);
        return;
      case 'Delete':
      case 'Backspace':
        if (!p.readonly && id !== TRIGGER_SOURCE) {
          e.preventDefault();
          p.onDelete?.(sel);
        }
        return;
      case 'ArrowDown': {
        e.preventDefault();
        const next = p.def.edges.find((x) => x.from === id)?.to ?? pick((o) => o.y > b.y + 4, (o) => (o.y - b.y) + Math.abs(o.x - b.x) * 2);
        if (next) focusNode(next);
        return;
      }
      case 'ArrowUp': {
        e.preventDefault();
        const prev = p.def.edges.find((x) => x.to === id)?.from ?? pick((o) => o.y < b.y - 4, (o) => (b.y - o.y) + Math.abs(o.x - b.x) * 2);
        if (prev) focusNode(prev);
        return;
      }
      case 'ArrowLeft':
      case 'ArrowRight': {
        e.preventDefault();
        const dir = e.key === 'ArrowRight' ? 1 : -1;
        const side = pick((o) => (o.x - b.x) * dir > 4, (o) => Math.abs(o.x - b.x) + Math.abs(o.y - b.y) * 3);
        if (side) focusNode(side);
        return;
      }
      case 'Home':
        e.preventDefault();
        if (order[0]) focusNode(order[0]);
        return;
      case 'End':
        e.preventDefault();
        if (order.length) focusNode(order[order.length - 1]);
        return;
    }
  };

  const onCanvasKey = (e: KeyboardEvent) => {
    if ((e.target as HTMLElement) !== ref.current) return;
    const step = e.shiftKey ? 120 : 40;
    const pan = (dx: number, dy: number) => {
      e.preventDefault();
      touched.current = true;
      setAnimate(true);
      setView((v) => ({ ...v, x: v.x + dx, y: v.y + dy }));
    };
    if (e.key === 'ArrowLeft') pan(step, 0);
    else if (e.key === 'ArrowRight') pan(-step, 0);
    else if (e.key === 'ArrowUp') pan(0, step);
    else if (e.key === 'ArrowDown') pan(0, -step);
    else if (e.key === 'Enter' && order[0]) {
      e.preventDefault();
      focusNode(order[0]);
    }
  };

  // Global zoom keys are wired by the editor through these handlers.
  useEffect(() => {
    const el = ref.current as any;
    el.__zoom = (dir: number) => zoomAt(viewRef.current.k * (dir > 0 ? 1.2 : 1 / 1.2), undefined, undefined, true);
    el.__fit = () => fit(true);
    el.__focus = (id: string) => focusNode(id);
  });

  /* ───── run overlay helpers ───── */
  const run = p.run;
  const runDone = !!run && ['completed', 'failed', 'cancelled'].includes(run.status);
  const edgeState = (from: string, to: string, handle?: string): string => {
    if (!run) return '';
    const s = from === TRIGGER_SOURCE ? 'completed' : run.nodes[from]?.status;
    const t = run.nodes[to]?.status;
    if (!t) return '';
    if (t === 'skipped' || (from !== TRIGGER_SOURCE && run.nodes[from]?.branch && handle && run.nodes[from]?.branch !== handle)) return 'dim';
    if (s === 'completed' && (t === 'running' || t === 'sleeping' || t === 'waiting')) return 'live';
    if (s === 'completed' && (t === 'completed' || t === 'failed')) return 'done';
    if (s === 'skipped' || s === 'pending') return 'dim';
    return '';
  };

  const issuesBy = useMemo(() => {
    const m = new Map<string, { errors: number; warnings: number; first?: string }>();
    for (const i of p.issues ?? []) {
      const key = i.node_id || (i.field?.startsWith('trigger') ? TRIGGER_SOURCE : '');
      if (!key) continue;
      const cur = m.get(key) ?? { errors: 0, warnings: 0 };
      if (i.severity === 'error') cur.errors++;
      else cur.warnings++;
      cur.first ??= i.message;
      m.set(key, cur);
    }
    return m;
  }, [p.issues]);

  const badEdges = useMemo(() => new Set((p.issues ?? []).filter((i) => i.edge_id && i.severity === 'error').map((i) => i.edge_id!)), [p.issues]);

  const nodes = order.map((id) => {
    const isTrigger = id === TRIGGER_SOURCE;
    const n = isTrigger ? undefined : p.def.nodes.find((x) => x.id === id);
    if (!isTrigger && !n) return null;
    const meta: NodeMeta = isTrigger ? triggerMeta(p.def) : nodeMeta(n!, p.catalog);
    const b = p.layout.boxes[id];
    const dx = drag?.id === id ? drag.dx : 0;
    const dy = drag?.id === id ? drag.dy : 0;
    const selected = isTrigger ? p.selection?.kind === 'trigger' : p.selection?.kind === 'node' && p.selection.id === id;
    const iss = issuesBy.get(id);
    const nr = !isTrigger && run ? run.nodes[id] : undefined;
    const status = isTrigger && run ? 'completed' : nr?.status;
    const cls = ['node', isTrigger ? 'trigger' : '', selected ? 'sel' : '', drag?.id === id ? 'dragging' : '', n?.disabled ? 'disabled' : '', status ? `st-${status}` : '', runDone ? 'run-done' : ''].filter(Boolean).join(' ');
    const stateLabel = status ? `, ${status}${nr?.error ? `: ${nr.error}` : ''}` : '';
    const issueLabel = iss ? `, ${iss.errors ? `${iss.errors} error${iss.errors > 1 ? 's' : ''}` : ''}${iss.warnings ? ` ${iss.warnings} warning${iss.warnings > 1 ? 's' : ''}` : ''}` : '';
    return (
      <div
        key={id}
        class={cls}
        data-id={id}
        role="button"
        tabIndex={0}
        aria-pressed={selected}
        aria-label={`${meta.kind}: ${meta.title}. ${meta.subtitle}${stateLabel}${issueLabel}`}
        title={iss?.first}
        style={{ left: `${b.x + dx}px`, top: `${b.y + dy}px`, width: `${b.w}px`, height: `${b.h}px`, '--c': meta.color } as any}
        onKeyDown={(e) => onNodeKey(e, id)}
        onDblClick={() => p.onOpen?.(isTrigger ? { kind: 'trigger' } : { kind: 'node', id })}
        onFocus={() => reveal(id)}
      >
        {!isTrigger && <span class="port in" aria-hidden="true" />}
        <ActionIcon icon={meta.icon} color={meta.color} />
        <span class="meta">
          <span class="title" style={{ display: 'block' }}>{meta.title}</span>
          <span class="sub" style={{ display: 'block' }}>{meta.subtitle}</span>
        </span>
        {status && (
          <span class="state">
            {nr && nodeDuration(nr) && status !== 'skipped' && <span>{nodeDuration(nr)}</span>}
            {nr?.attempts && nr.attempts > 1 ? <span title="attempts">×{nr.attempts}</span> : null}
            <StatusIcon status={status} />
          </span>
        )}
        {!run && iss && <span class={`badge${iss.errors ? '' : ' warn'}`} aria-hidden="true">{iss.errors || '!'}</span>}
        {!p.readonly && n?.type === 'condition' ? (
          <>
            <span class="port out t" data-id={id} data-handle="true" title="Drag to connect the Yes branch" aria-hidden="true" />
            <span class="port out f" data-id={id} data-handle="false" title="Drag to connect the No branch" aria-hidden="true" />
          </>
        ) : !p.readonly ? (
          <span class="port out" data-id={id} title="Drag to connect" aria-hidden="true" />
        ) : null}
      </div>
    );
  });

  const k = view.k;
  return (
    <div
      ref={ref}
      class={`canvas${panning ? ' panning' : ''}${wire ? ' connecting' : ''}${dropHint ? ' drop' : ''}${p.touch ? ' touch' : ''}`}
      tabIndex={0}
      role="application"
      aria-roledescription="workflow canvas"
      aria-label={p.label ?? 'Workflow canvas. Tab to move between steps, arrow keys to follow connections, Enter to edit.'}
      style={{ backgroundSize: `${20 * k}px ${20 * k}px`, backgroundPosition: `${view.x}px ${view.y}px` }}
      onPointerDown={onPointerDown as any}
      onPointerMove={onPointerMove as any}
      onPointerUp={onPointerUp as any}
      onPointerCancel={onPointerUp as any}
      onDragOver={onDragOver as any}
      onDragLeave={() => setDropHint(null)}
      onDrop={onDrop as any}
      onKeyDown={onCanvasKey as any}
    >
      <div class={`world${animate ? ' animate' : ''}`} style={{ transform: `translate(${view.x}px, ${view.y}px) scale(${k})` }}>
        <svg class="edges" aria-hidden="true">
          <defs>
            <marker id="gf-arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
              <path d="M0 1 L9 5 L0 9 z" fill="var(--gf-edge)" />
            </marker>
          </defs>
          {p.layout.edges.map((eg) => {
            const st = edgeState(eg.edge.from, eg.edge.to, eg.edge.handle);
            const sel = p.selection?.kind === 'edge' && p.selection.id === eg.id;
            return (
              <g key={eg.id} class={`edgeg ${st}${sel ? ' sel' : ''}${badEdges.has(eg.id) ? ' bad' : ''}`}>
                <path class="edge" d={eg.d} marker-end="url(#gf-arrow)" />
                {!p.readonly && (
                  <path
                    class="edge-hit"
                    d={eg.d}
                    onPointerDown={(e) => {
                      e.stopPropagation();
                      p.onSelect?.({ kind: 'edge', id: eg.id });
                    }}
                  />
                )}
              </g>
            );
          })}
          {wire && p.layout.boxes[wire.from] && (() => {
            const b = p.layout.boxes[wire.from];
            const sx = b.x + (wire.handle === 'true' ? b.w * 0.3 : wire.handle === 'false' ? b.w * 0.7 : b.w / 2);
            const sy = b.y + b.h;
            const dy = Math.max(Math.abs(wire.y - sy) / 2, 30);
            return <path class="wire" d={`M${sx},${sy} C${sx},${sy + dy} ${wire.x},${wire.y - dy} ${wire.x},${wire.y}`} />;
          })()}
        </svg>
        {p.layout.edges.map((eg) =>
          eg.label && eg.labelAt ? (
            <span key={`l-${eg.id}`} class={`edge-label ${eg.label === 'Yes' ? 'yes' : 'no'}`} style={{ left: `${eg.labelAt.x}px`, top: `${eg.labelAt.y}px` }}>
              {eg.label}
            </span>
          ) : null,
        )}
        {nodes}
        {!p.readonly &&
          p.layout.edges.map((eg) => (
            <button
              key={`i-${eg.id}`}
              class={`ins${dropHint === `edge:${eg.id}` || p.activeTarget === `edge:${eg.id}` ? ' on' : ''}`}
              style={{ left: `${eg.mid.x}px`, top: `${eg.mid.y}px` }}
              aria-label={`Insert a step between ${eg.edge.from === TRIGGER_SOURCE ? 'the trigger' : eg.edge.from} and ${eg.edge.to}`}
              onClick={(e) => {
                e.stopPropagation();
                p.onInsert?.({ kind: 'edge', edgeId: eg.id });
              }}
            >
              <Icon name="plus" size={13} stroke={2.5} />
            </button>
          ))}
        {!p.readonly &&
          p.layout.slots.map((s) => {
            const b = p.layout.boxes[s.from];
            const label = s.kind === 'lane' ? 'Lane' : s.kind === 'branch' ? (s.handle === 'true' ? 'Yes' : 'No') : s.from === TRIGGER_SOURCE ? 'Add first step' : 'Add step';
            return (
              <Fragment key={s.key}>
                {b && s.kind !== 'lane' && (
                  <span class="slotline" style={{ left: `${s.at.x}px`, top: `${b.y + b.h}px`, height: `${Math.max(0, s.at.y - 13 - (b.y + b.h))}px` }} />
                )}
                <button
                  class={`slot${dropHint === s.key || p.activeTarget === s.key ? ' on' : ''}`}
                  style={{ left: `${s.at.x}px`, top: `${s.at.y}px` }}
                  aria-label={s.kind === 'lane' ? `Add a parallel lane to ${s.from}` : s.kind === 'branch' ? `Add a step on the ${label} branch of ${s.from}` : `${label} after ${s.from === TRIGGER_SOURCE ? 'the trigger' : s.from}`}
                  onClick={(e) => {
                    e.stopPropagation();
                    p.onInsert?.(slotTarget(s));
                  }}
                >
                  <Icon name="plus" size={13} stroke={2.5} />
                  {label}
                </button>
              </Fragment>
            );
          })}
      </div>

      {p.children}

      <div class="overlay-ctl">
        <div class="btngroup" role="group" aria-label="Zoom">
          <button class="btn sm icon" aria-label="Zoom out" title="Zoom out (−)" onClick={() => zoomAt(k / 1.2, undefined, undefined, true)}>
            <Icon name="zoom-out" size={14} />
          </button>
          <button class="btn sm zoomval" aria-label="Fit to screen" title="Fit (0)" onClick={() => fit(true)}>
            {Math.round(k * 100)}%
          </button>
          <button class="btn sm icon" aria-label="Zoom in" title="Zoom in (+)" onClick={() => zoomAt(k * 1.2, undefined, undefined, true)}>
            <Icon name="zoom-in" size={14} />
          </button>
        </div>
        <button class="btn sm icon" aria-label="Fit to screen" title="Fit to screen (0)" onClick={() => fit(true)} style={{ background: 'var(--gf-surface)', boxShadow: 'var(--gf-shadow-1)' }}>
          <Icon name="fit" size={14} />
        </button>
        {p.onAutoLayout && p.def.layout === 'manual' && (
          <button class="btn sm" onClick={p.onAutoLayout} title="Tidy up (auto layout)" style={{ background: 'var(--gf-surface)', boxShadow: 'var(--gf-shadow-1)' }}>
            <Icon name="layout" size={14} /> Tidy up
          </button>
        )}
      </div>
      <Minimap layout={p.layout} view={view} size={size} run={run} selection={p.selection} issues={issuesBy} onJump={(x, y) => { setAnimate(true); setView((v) => ({ ...v, x: size.w / 2 - x * v.k, y: size.h / 2 - y * v.k })); }} />
    </div>
  );
}

function slotTarget(s: Layout['slots'][number]): InsertTarget {
  if (s.kind === 'lane') return { kind: 'lane', from: s.from };
  if (s.kind === 'branch') return { kind: 'branch', from: s.from, handle: s.handle as 'true' | 'false' };
  return { kind: 'after', from: s.from };
}

function Minimap(props: { layout: Layout; view: View; size: { w: number; h: number }; run?: Run | null; selection?: Selection; issues: Map<string, { errors: number }>; onJump: (x: number, y: number) => void }) {
  const { layout, view, size } = props;
  const b = layout.bounds;
  const pad = 40;
  const vb = { x: b.x - pad, y: b.y - pad, w: b.w + pad * 2, h: b.h + pad * 2 };
  const vp = { x: -view.x / view.k, y: -view.y / view.k, w: size.w / view.k, h: size.h / view.k };
  const ux = Math.min(vb.x, vp.x);
  const uy = Math.min(vb.y, vp.y);
  const uw = Math.max(vb.x + vb.w, vp.x + vp.w) - ux;
  const uh = Math.max(vb.y + vb.h, vp.y + vp.h) - uy;
  const svg = useRef<SVGSVGElement>(null);
  const jump = (e: PointerEvent) => {
    const r = svg.current!.getBoundingClientRect();
    const s = Math.max(uw / r.width, uh / r.height);
    const ox = (r.width * s - uw) / 2;
    const oy = (r.height * s - uh) / 2;
    props.onJump(ux - ox + (e.clientX - r.left) * s, uy - oy + (e.clientY - r.top) * s);
  };
  return (
    <svg
      ref={svg}
      class="minimap"
      viewBox={`${ux} ${uy} ${uw} ${uh}`}
      preserveAspectRatio="xMidYMid meet"
      role="img"
      aria-label="Minimap: click to move the view"
      onPointerDown={(e) => {
        e.stopPropagation();
        jump(e as any);
      }}
      onPointerMove={(e) => (e as any).buttons === 1 && jump(e as any)}
    >
      {Object.entries(layout.boxes).map(([id, bx]) => {
        const st = props.run?.nodes[id]?.status;
        const sel = props.selection && ((props.selection.kind === 'node' && props.selection.id === id) || (props.selection.kind === 'trigger' && id === TRIGGER_SOURCE));
        const cls = sel ? 'sel' : st === 'completed' ? 'ok' : st === 'failed' || props.issues.get(id)?.errors ? 'err' : st === 'running' ? 'run' : '';
        return <rect key={id} class={`n ${cls}`} x={bx.x} y={bx.y} width={bx.w} height={bx.h} rx={10} />;
      })}
      <rect class="vp" x={vp.x} y={vp.y} width={vp.w} height={vp.h} rx={6} />
    </svg>
  );
}

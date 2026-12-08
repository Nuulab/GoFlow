import { Graph, type PlanItem } from './graph';
import { TRIGGER_SOURCE, type Definition, type Position, type WorkflowEdge } from './types';

/** Geometry of the canvas, computed from a definition. */

export const NODE_W = 248;
export const NODE_H = 64;
const V_GAP = 56;
const H_GAP = 40;
const EMPTY_W = 112;

export interface Box {
  x: number;
  y: number;
  w: number;
  h: number;
}

export interface EdgeGeometry {
  id: string;
  edge: WorkflowEdge;
  d: string;
  mid: Position;
  /** "Yes" / "No" for condition branches. */
  label?: string;
  labelAt?: Position;
}

/** A "+" slot where a step can be added: below a leaf, on an empty branch, or a new lane. */
export interface AddSlot {
  key: string;
  at: Position;
  from: string;
  handle?: string;
  kind: 'after' | 'branch' | 'lane';
}

export interface Layout {
  boxes: Record<string, Box>;
  edges: EdgeGeometry[];
  slots: AddSlot[];
  bounds: Box;
}

export function edgeKey(e: WorkflowEdge): string {
  return e.id || `e_${e.from.replace(/^\$/, '')}_${e.to}${e.handle ? `_${e.handle}` : ''}`;
}

interface Block {
  w: number;
  h: number;
  place(cx: number, top: number): void;
}

/** Computes positions: structured (branch-aware) auto layout, manual positions, or a layered fallback. */
export function computeLayout(def: Definition): Layout {
  const g = new Graph(def);
  const boxes: Record<string, Box> = {};
  const laneX = new Map<string, number>(); // edge key → x of the empty branch it runs through
  let structured = false;

  if (!g.cycle()) {
    try {
      const plan = g.plan();
      const block = seqBlock(plan, g, boxes, laneX);
      boxes[TRIGGER_SOURCE] = { x: -NODE_W / 2, y: 0, w: NODE_W, h: NODE_H };
      block.place(0, NODE_H + V_GAP);
      structured = true;
    } catch {
      structured = false;
    }
  }
  // Unreachable or unplanned nodes: layered fallback for the rest.
  const missing = def.nodes.filter((n) => !boxes[n.id]);
  if (!structured || missing.length) layered(def, g, boxes, structured);

  if (def.layout === 'manual') {
    for (const n of def.nodes) if (n.position) boxes[n.id] = { ...boxes[n.id], x: n.position.x, y: n.position.y, w: NODE_W, h: NODE_H };
    const tp = def.meta?.trigger_position as Position | undefined;
    if (tp) boxes[TRIGGER_SOURCE] = { x: tp.x, y: tp.y, w: NODE_W, h: NODE_H };
    laneX.clear();
  }

  const edges: EdgeGeometry[] = [];
  for (const e of def.edges) {
    const s = boxes[e.from];
    const t = boxes[e.to];
    if (!s || !t) continue;
    const key = edgeKey(e);
    const sx = s.x + s.w / 2;
    const sy = s.y + s.h;
    const tx = t.x + t.w / 2;
    const ty = t.y;
    const lx = laneX.get(key);
    let d: string;
    let mid: Position;
    if (lx !== undefined && Math.abs(lx - sx) > 1) {
      const y1 = sy + V_GAP * 0.75;
      const y2 = ty - V_GAP * 0.75;
      d = `M${sx},${sy} C${sx},${sy + V_GAP * 0.45} ${lx},${y1 - V_GAP * 0.4} ${lx},${y1} L${lx},${Math.max(y1, y2)} C${lx},${y2 + V_GAP * 0.4} ${tx},${ty - V_GAP * 0.45} ${tx},${ty}`;
      mid = { x: lx, y: (y1 + Math.max(y1, y2)) / 2 };
    } else {
      const dy = Math.max(Math.abs(ty - sy) * 0.5, 24);
      d = `M${sx},${sy} C${sx},${sy + dy} ${tx},${ty - dy} ${tx},${ty}`;
      mid = bezierPoint(sx, sy, sx, sy + dy, tx, ty - dy, tx, ty, e.handle ? 0.62 : 0.5);
    }
    const geo: EdgeGeometry = { id: key, edge: e, d, mid };
    if (e.handle === 'true' || e.handle === 'false') {
      geo.label = e.handle === 'true' ? 'Yes' : 'No';
      const dir = Math.sign((lx ?? tx) - sx) || (e.handle === 'true' ? -1 : 1);
      geo.labelAt = { x: sx + dir * 30, y: sy + 14 };
    }
    edges.push(geo);
  }

  // Add slots.
  const slots: AddSlot[] = [];
  const slot = (from: string, kind: AddSlot['kind'], at: Position, handle?: string) => slots.push({ key: `${kind}:${from}:${handle ?? ''}`, from, kind, at, handle });
  const tb = boxes[TRIGGER_SOURCE];
  if (tb && !g.firstTarget(TRIGGER_SOURCE)) slot(TRIGGER_SOURCE, 'after', { x: tb.x + tb.w / 2, y: tb.y + tb.h + 34 });
  for (const n of def.nodes) {
    const b = boxes[n.id];
    if (!b) continue;
    const cx = b.x + b.w / 2;
    const bottom = b.y + b.h;
    if (n.type === 'condition') {
      if (!g.target(n.id, 'true')) slot(n.id, 'branch', { x: cx - 64, y: bottom + 34 }, 'true');
      if (!g.target(n.id, 'false')) slot(n.id, 'branch', { x: cx + 64, y: bottom + 34 }, 'false');
    } else if (n.type === 'parallel') {
      slot(n.id, 'lane', { x: b.x + b.w + 22, y: b.y + b.h / 2 });
      if (!g.outEdges(n.id).length) slot(n.id, 'after', { x: cx, y: bottom + 34 });
    } else if (!g.outEdges(n.id).length) {
      slot(n.id, 'after', { x: cx, y: bottom + 34 });
    }
  }

  // Bounds.
  let minX = Infinity;
  let minY = Infinity;
  let maxX = -Infinity;
  let maxY = -Infinity;
  for (const b of Object.values(boxes)) {
    minX = Math.min(minX, b.x);
    minY = Math.min(minY, b.y);
    maxX = Math.max(maxX, b.x + b.w);
    maxY = Math.max(maxY, b.y + b.h);
  }
  for (const s of slots) {
    minX = Math.min(minX, s.at.x - 20);
    maxX = Math.max(maxX, s.at.x + 20);
    maxY = Math.max(maxY, s.at.y + 20);
  }
  if (!Number.isFinite(minX)) {
    minX = -NODE_W / 2;
    minY = 0;
    maxX = NODE_W / 2;
    maxY = NODE_H;
  }
  return { boxes, edges, slots, bounds: { x: minX, y: minY, w: maxX - minX, h: maxY - minY } };
}

function bezierPoint(x0: number, y0: number, x1: number, y1: number, x2: number, y2: number, x3: number, y3: number, t: number): Position {
  const u = 1 - t;
  return {
    x: u * u * u * x0 + 3 * u * u * t * x1 + 3 * u * t * t * x2 + t * t * t * x3,
    y: u * u * u * y0 + 3 * u * u * t * y1 + 3 * u * t * t * y2 + t * t * t * y3,
  };
}

function seqBlock(items: PlanItem[], g: Graph, boxes: Record<string, Box>, laneX: Map<string, number>): Block {
  const blocks = items.map((it) => itemBlock(it, g, boxes, laneX));
  const w = Math.max(0, ...blocks.map((b) => b.w));
  const h = blocks.reduce((acc, b, i) => acc + b.h + (i > 0 ? V_GAP : 0), 0);
  return {
    w,
    h,
    place(cx, top) {
      let y = top;
      for (const b of blocks) {
        b.place(cx, y);
        y += b.h + V_GAP;
      }
    },
  };
}

function itemBlock(it: PlanItem, g: Graph, boxes: Record<string, Box>, laneX: Map<string, number>): Block {
  const id = it.node.id;
  if (!it.branches.length) {
    return { w: NODE_W, h: NODE_H, place: (cx, top) => (boxes[id] = { x: cx - NODE_W / 2, y: top, w: NODE_W, h: NODE_H }) };
  }
  const branches = it.branches.map((b) => (b.length ? seqBlock(b, g, boxes, laneX) : { w: EMPTY_W, h: 0, place() {} }));
  const area = branches.reduce((a, b) => a + b.w, 0) + H_GAP * (branches.length - 1);
  const w = Math.max(NODE_W, area);
  const inner = Math.max(24, ...branches.map((b) => b.h));
  // The successor of each branch, in the order branches were planned.
  const heads = it.node.type === 'condition' ? [g.target(id, 'true'), g.target(id, 'false')] : [...new Set(g.outEdges(id).map((e) => e.to))];
  return {
    w,
    h: NODE_H + V_GAP + inner,
    place(cx, top) {
      boxes[id] = { x: cx - NODE_W / 2, y: top, w: NODE_W, h: NODE_H };
      let x = cx - area / 2;
      branches.forEach((b, i) => {
        const bcx = x + b.w / 2;
        if (b.h > 0) b.place(bcx, top + NODE_H + V_GAP);
        else {
          // Empty branch: the edge from the header straight to the join runs down this column.
          const handle = it.node.type === 'condition' ? (i === 0 ? 'true' : 'false') : undefined;
          for (const e of g.outEdges(id)) {
            if ((handle === undefined || e.handle === handle) && e.to === heads[i]) laneX.set(edgeKey(e), bcx);
          }
        }
        x += b.w + H_GAP;
      });
    },
  };
}

function layered(def: Definition, g: Graph, boxes: Record<string, Box>, keepPlaced: boolean) {
  const depth = new Map<string, number>();
  const reach = g.reachable();
  // Longest path from the trigger, bounded so cycles terminate.
  const queue: [string, number][] = [[TRIGGER_SOURCE, 0]];
  const limit = def.nodes.length + 2;
  while (queue.length) {
    const [id, d] = queue.shift()!;
    if ((depth.get(id) ?? -1) >= d || d > limit) continue;
    depth.set(id, d);
    for (const e of g.outEdges(id)) if (g.nodes.has(e.to)) queue.push([e.to, d + 1]);
  }
  if (!keepPlaced) boxes[TRIGGER_SOURCE] = { x: -NODE_W / 2, y: 0, w: NODE_W, h: NODE_H };
  const layers = new Map<number, string[]>();
  for (const n of def.nodes) {
    if (keepPlaced && boxes[n.id]) continue;
    if (!reach.has(n.id)) continue;
    const d = depth.get(n.id) ?? 1;
    if (!layers.has(d)) layers.set(d, []);
    layers.get(d)!.push(n.id);
  }
  for (const [d, ids] of layers) {
    ids.forEach((id, i) => {
      const cx = (i - (ids.length - 1) / 2) * (NODE_W + H_GAP);
      boxes[id] = { x: cx - NODE_W / 2, y: d * (NODE_H + V_GAP), w: NODE_W, h: NODE_H };
    });
  }
  // Unconnected steps go in a column to the right.
  let maxX = -Infinity;
  for (const b of Object.values(boxes)) maxX = Math.max(maxX, b.x + b.w);
  if (!Number.isFinite(maxX)) maxX = NODE_W / 2;
  let y = NODE_H + V_GAP;
  for (const n of def.nodes) {
    if (boxes[n.id]) continue;
    boxes[n.id] = { x: maxX + H_GAP * 2, y, w: NODE_W, h: NODE_H };
    y += NODE_H + 28;
  }
}

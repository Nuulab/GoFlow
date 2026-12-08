import { TRIGGER_SOURCE, type Definition, type WorkflowEdge, type WorkflowNode } from './types';

/** Graph analysis mirroring pkg/workflowkit/graph.go. */

export const EXIT = '$end';

export interface PlanItem {
  node: WorkflowNode;
  branches: PlanItem[][];
}

export class PlanError extends Error {
  constructor(readonly code: string, message: string, readonly nodeId?: string) {
    super(message);
  }
}

const handleRank = (h?: string) => (h === 'true' ? 0 : h === 'false' ? 1 : 2);

export class Graph {
  readonly nodes = new Map<string, WorkflowNode>();
  readonly order = new Map<string, number>();
  readonly out = new Map<string, WorkflowEdge[]>();
  readonly in = new Map<string, WorkflowEdge[]>();

  constructor(readonly def: Definition) {
    def.nodes.forEach((n, i) => {
      if (!this.nodes.has(n.id)) {
        this.nodes.set(n.id, n);
        this.order.set(n.id, i);
      }
    });
    for (const e of def.edges) {
      if (!this.out.has(e.from)) this.out.set(e.from, []);
      this.out.get(e.from)!.push(e);
      if (!this.in.has(e.to)) this.in.set(e.to, []);
      this.in.get(e.to)!.push(e);
    }
    for (const list of this.out.values()) {
      list.sort((a, b) => handleRank(a.handle) - handleRank(b.handle) || (this.order.get(a.to) ?? 0) - (this.order.get(b.to) ?? 0));
    }
  }

  outEdges(id: string): WorkflowEdge[] {
    return this.out.get(id) ?? [];
  }

  inEdges(id: string): WorkflowEdge[] {
    return this.in.get(id) ?? [];
  }

  target(id: string, handle: string | undefined): string {
    for (const e of this.outEdges(id)) {
      if ((e.handle ?? '') === (handle ?? '') && this.nodes.has(e.to)) return e.to;
    }
    return '';
  }

  firstTarget(id: string): string {
    return this.outEdges(id).find((e) => this.nodes.has(e.to))?.to ?? '';
  }

  successors(id: string): string[] {
    if (id === TRIGGER_SOURCE) return [this.firstTarget(id) || EXIT];
    const n = this.nodes.get(id);
    if (!n) return [];
    if (n.type === 'condition') return [this.target(id, 'true') || EXIT, this.target(id, 'false') || EXIT];
    if (n.type === 'parallel') {
      const seen = new Set<string>();
      for (const e of this.outEdges(id)) if (this.nodes.has(e.to)) seen.add(e.to);
      return seen.size ? [...seen] : [EXIT];
    }
    return [this.firstTarget(id) || EXIT];
  }

  sortedIds(): string[] {
    return [...this.nodes.keys()].sort((a, b) => this.order.get(a)! - this.order.get(b)!);
  }

  reachable(): Set<string> {
    const seen = new Set<string>();
    const stack = [TRIGGER_SOURCE];
    while (stack.length) {
      const id = stack.pop()!;
      for (const e of this.outEdges(id)) {
        if (this.nodes.has(e.to) && !seen.has(e.to)) {
          seen.add(e.to);
          stack.push(e.to);
        }
      }
    }
    return seen;
  }

  /** Edges of one cycle, or undefined. */
  cycle(): WorkflowEdge[] | undefined {
    const color = new Map<string, number>();
    const path: WorkflowEdge[] = [];
    let found: WorkflowEdge[] | undefined;
    const visit = (id: string): boolean => {
      color.set(id, 1);
      for (const e of this.outEdges(id)) {
        if (!this.nodes.has(e.to)) continue;
        const c = color.get(e.to) ?? 0;
        if (c === 1) {
          let start = path.length;
          for (let i = path.length - 1; i >= 0; i--) {
            if (path[i].from === e.to) {
              start = i;
              break;
            }
          }
          found = [...path.slice(start), e];
          return true;
        }
        if (c === 0) {
          path.push(e);
          if (visit(e.to)) return true;
          path.pop();
        }
      }
      color.set(id, 2);
      return false;
    };
    for (const id of [TRIGGER_SOURCE, ...this.sortedIds()]) {
      if (!color.get(id) && visit(id)) return found;
    }
    return undefined;
  }

  topo(): string[] {
    const order: string[] = [];
    const seen = new Set<string>();
    const visit = (id: string) => {
      if (seen.has(id)) return;
      seen.add(id);
      for (const s of this.successors(id)) if (s !== EXIT) visit(s);
      order.push(id);
    };
    visit(TRIGGER_SOURCE);
    return order.reverse();
  }

  postDominators(topo = this.topo()): Map<string, Set<string>> {
    const pdom = new Map<string, Set<string>>([[EXIT, new Set([EXIT])]]);
    for (let i = topo.length - 1; i >= 0; i--) {
      const id = topo[i];
      let acc: Set<string> | undefined;
      for (const s of this.successors(id)) {
        const ps = pdom.get(s) ?? new Set([EXIT]);
        if (!acc) acc = new Set(ps);
        else for (const k of [...acc]) if (!ps.has(k)) acc.delete(k);
      }
      acc ??= new Set([EXIT]);
      acc.add(id);
      pdom.set(id, acc);
    }
    return pdom;
  }

  /** Where the branches of a condition or parallel node meet (EXIT if they don't). */
  join(id: string, pdom = this.postDominators()): string {
    let best = EXIT;
    let size = -1;
    for (const p of pdom.get(id) ?? []) {
      if (p === id) continue;
      const n = pdom.get(p)?.size ?? 0;
      if (n > size || (n === size && p < best)) {
        best = p;
        size = n;
      }
    }
    return best;
  }

  /** Structured plan; throws PlanError for tangled branches. Graph must be acyclic. */
  plan(): PlanItem[] {
    const pdom = this.postDominators();
    let budget = 20 * this.nodes.size + 100;
    const build = (start: string, stop: string): PlanItem[] => {
      const seq: PlanItem[] = [];
      let cur = start;
      while (cur && cur !== stop && cur !== EXIT) {
        if (--budget < 0) throw new PlanError('too_complex', "the workflow's branches are too tangled to run; simplify how branches merge");
        const n = this.nodes.get(cur)!;
        const item: PlanItem = { node: n, branches: [] };
        if (n.type === 'condition' || n.type === 'parallel') {
          const j = this.join(cur, pdom);
          const sets: Set<string>[] = [];
          for (const s of this.successors(cur)) {
            const b = build(s, j);
            item.branches.push(b);
            if (n.type === 'parallel') sets.push(collectIds(b));
          }
          for (let i = 0; i < sets.length; i++) {
            for (let k = i + 1; k < sets.length; k++) {
              for (const x of sets[i]) {
                if (sets[k].has(x)) throw new PlanError('lanes_overlap', `parallel lanes must only meet at one node where they all join; "${x}" is reached from two lanes`, cur);
              }
            }
          }
          seq.push(item);
          cur = j;
        } else {
          seq.push(item);
          cur = this.successors(cur)[0];
        }
      }
      return seq;
    };
    return build(this.successors(TRIGGER_SOURCE)[0], EXIT);
  }

  ancestors(id: string): Set<string> {
    const seen = new Set<string>();
    const stack = [id];
    while (stack.length) {
      const cur = stack.pop()!;
      for (const e of this.inEdges(cur)) {
        if (this.nodes.has(e.from) && !seen.has(e.from)) {
          seen.add(e.from);
          stack.push(e.from);
        }
      }
    }
    seen.delete(id);
    return seen;
  }
}

export function collectIds(items: PlanItem[], set = new Set<string>()): Set<string> {
  for (const it of items) {
    set.add(it.node.id);
    for (const b of it.branches) collectIds(b, set);
  }
  return set;
}

/** For each node, the nodes certain to have completed before it. */
export function guaranteed(items: PlanItem[]): Map<string, Set<string>> {
  const out = new Map<string, Set<string>>();
  const walk = (items: PlanItem[], before: Set<string>): Set<string> => {
    let cur = new Set(before);
    for (const it of items) {
      const id = it.node.id;
      const prev = out.get(id);
      if (prev) {
        for (const k of [...prev]) if (!cur.has(k)) prev.delete(k);
      } else {
        out.set(id, new Set(cur));
      }
      if (it.node.type === 'parallel') {
        const after = new Set(cur).add(id);
        for (const lane of it.branches) for (const k of walk(lane, after)) after.add(k);
        cur = after;
      } else if (it.node.type === 'condition') {
        const inner = new Set(cur).add(id);
        for (const b of it.branches) walk(b, inner);
        cur = inner;
      } else {
        cur.add(id);
      }
    }
    return cur;
  };
  walk(items, new Set());
  return out;
}

import { Graph } from './graph';
import { computeLayout, edgeKey, type Layout } from './layout';
import { validate, variables } from './validate';
import { TRIGGER_SOURCE, type Catalog, type Definition, type Issue, type NodeType, type Position, type Trigger, type Variable, type WorkflowEdge, type WorkflowNode } from './types';

/**
 * Headless editor state: the definition being edited, selection, undo/redo,
 * dirty tracking and derived data (issues, variables, layout). Framework
 * agnostic: subscribe() and render however you like. The web components use it.
 */

export type Selection = { kind: 'node'; id: string } | { kind: 'trigger' } | { kind: 'edge'; id: string } | null;

export interface EditorState {
  def: Definition;
  selection: Selection;
  dirty: boolean;
  issues: Issue[];
  variables: Record<string, Variable[]>;
  layout: Layout;
  canUndo: boolean;
  canRedo: boolean;
  /** Increments on every change, for cheap memoization. */
  revision: number;
}

export interface NewNode {
  type: NodeType;
  action?: string;
  name?: string;
  inputs?: Record<string, unknown>;
}

/** Where to add a node: on an edge, after a node (or the trigger), on a condition branch, as a new parallel lane, or free on the canvas. */
export type InsertTarget =
  | { kind: 'edge'; edgeId: string }
  | { kind: 'after'; from: string }
  | { kind: 'branch'; from: string; handle: 'true' | 'false' }
  | { kind: 'lane'; from: string }
  | { kind: 'free'; at: Position };

const clone = <T>(v: T): T => (typeof structuredClone === 'function' ? structuredClone(v) : JSON.parse(JSON.stringify(v)));

export function emptyDefinition(name = 'Untitled workflow'): Definition {
  return { name, trigger: { type: 'event', event: '' }, nodes: [], edges: [], enabled: false };
}

const DEFAULTS: Record<string, Partial<WorkflowNode>> = {
  condition: { condition: { match: 'all', rules: [{ left: '', op: 'eq', right: '' }] } },
  delay: { delay: '1h' },
  wait_for_event: { event: '', timeout: '1d' },
  parallel: {},
};

export class EditorStore {
  private state: EditorState;
  private catalog: Catalog;
  private undoStack: Definition[] = [];
  private redoStack: Definition[] = [];
  private listeners = new Set<(s: EditorState) => void>();
  private savedJSON: string;
  private coalesceKey = '';
  private coalesceAt = 0;

  constructor(def: Definition = emptyDefinition(), catalog: Catalog = { actions: [], events: [] }) {
    this.catalog = catalog;
    const d = normalize(clone(def));
    this.savedJSON = canonicalJSON(d);
    this.state = this.derive(d, null, 0);
  }

  get(): EditorState {
    return this.state;
  }

  subscribe(fn: (s: EditorState) => void): () => void {
    this.listeners.add(fn);
    return () => this.listeners.delete(fn);
  }

  private emit() {
    for (const fn of this.listeners) fn(this.state);
  }

  private derive(def: Definition, selection: Selection, revision: number): EditorState {
    return {
      def,
      selection,
      dirty: canonicalJSON(def) !== this.savedJSON,
      issues: validate(def, this.catalog),
      variables: variables(def, this.catalog),
      layout: computeLayout(def),
      canUndo: this.undoStack.length > 0,
      canRedo: this.redoStack.length > 0,
      revision,
    };
  }

  setCatalog(catalog: Catalog) {
    this.catalog = catalog;
    this.state = this.derive(this.state.def, this.state.selection, this.state.revision + 1);
    this.emit();
  }

  getCatalog(): Catalog {
    return this.catalog;
  }

  /** Replaces the definition (e.g. after loading); clears history unless keepHistory. */
  load(def: Definition, opts: { clean?: boolean; keepHistory?: boolean } = {}) {
    const d = normalize(clone(def));
    if (opts.clean !== false) this.savedJSON = canonicalJSON(d);
    if (!opts.keepHistory) {
      this.undoStack = [];
      this.redoStack = [];
    }
    const sel = this.state.selection;
    const keep = sel && (sel.kind === 'trigger' || (sel.kind === 'node' && d.nodes.some((n) => n.id === sel.id))) ? sel : null;
    this.state = this.derive(d, keep, this.state.revision + 1);
    this.emit();
  }

  /** Records the saved version: the definition is no longer dirty. Server fields (id, version, timestamps) are merged in. */
  markSaved(saved: Definition) {
    const d = clone(this.state.def);
    d.id = saved.id;
    d.version = saved.version;
    d.tenant_id = saved.tenant_id;
    d.created_at = saved.created_at;
    d.updated_at = saved.updated_at;
    d.enabled = saved.enabled;
    d.trigger = { ...d.trigger, webhook_token: saved.trigger?.webhook_token };
    d.edges = saved.edges ?? d.edges;
    this.savedJSON = canonicalJSON(saved);
    this.state = this.derive(d, this.state.selection, this.state.revision + 1);
    this.state.dirty = canonicalJSON(d) !== this.savedJSON;
    this.emit();
  }

  select(selection: Selection) {
    this.state = { ...this.state, selection };
    this.emit();
  }

  /**
   * Applies a change as one undo step. Changes with the same coalesce key
   * within 800 ms (typing in a field, dragging a node) merge into one step.
   */
  update(mutate: (d: Definition) => void, opts: { coalesce?: string; select?: Selection } = {}) {
    const before = this.state.def;
    const next = clone(before);
    mutate(next);
    normalize(next);
    if (canonicalJSON(next) === canonicalJSON(before)) {
      if (opts.select !== undefined) this.select(opts.select);
      return;
    }
    const now = Date.now();
    const merge = opts.coalesce && opts.coalesce === this.coalesceKey && now - this.coalesceAt < 800;
    if (!merge) {
      this.undoStack.push(before);
      if (this.undoStack.length > 200) this.undoStack.shift();
    }
    this.coalesceKey = opts.coalesce ?? '';
    this.coalesceAt = now;
    this.redoStack = [];
    let sel = opts.select !== undefined ? opts.select : this.state.selection;
    if (sel?.kind === 'node') {
      const sid = sel.id;
      if (!next.nodes.some((n) => n.id === sid)) sel = null;
    }
    this.state = this.derive(next, sel, this.state.revision + 1);
    this.emit();
  }

  undo() {
    const prev = this.undoStack.pop();
    if (!prev) return;
    this.redoStack.push(this.state.def);
    this.coalesceKey = '';
    let sel = this.state.selection;
    if (sel?.kind === 'node') {
      const sid = sel.id;
      if (!prev.nodes.some((n) => n.id === sid)) sel = null;
    }
    this.state = this.derive(prev, sel, this.state.revision + 1);
    this.emit();
  }

  redo() {
    const next = this.redoStack.pop();
    if (!next) return;
    this.undoStack.push(this.state.def);
    this.coalesceKey = '';
    let sel = this.state.selection;
    if (sel?.kind === 'node') {
      const sid = sel.id;
      if (!next.nodes.some((n) => n.id === sid)) sel = null;
    }
    this.state = this.derive(next, sel, this.state.revision + 1);
    this.emit();
  }

  /* ───────────── operations ───────────── */

  newId(base: string): string {
    const slug = base.toLowerCase().replace(/[^a-z0-9]+/g, '_').replace(/^_+|_+$/g, '').slice(0, 24) || 'step';
    const ids = new Set(this.state.def.nodes.map((n) => n.id));
    if (!ids.has(slug)) return slug;
    for (let i = 2; ; i++) if (!ids.has(`${slug}_${i}`)) return `${slug}_${i}`;
  }

  /** Adds a node at target and selects it. Returns the new id. */
  addNode(spec: NewNode, target: InsertTarget): string {
    const action = spec.action ? this.catalog.actions.find((a) => a.kind === spec.action) : undefined;
    const id = this.newId(spec.action ? spec.action.split(/[./]/).pop()! : spec.type === 'wait_for_event' ? 'wait' : spec.type);
    const node: WorkflowNode = { id, type: spec.type, ...clone(DEFAULTS[spec.type] ?? {}) };
    if (spec.action) node.action = spec.action;
    if (spec.name) node.name = spec.name;
    if (spec.type === 'action') node.inputs = { ...defaultInputs(action?.input_schema), ...(spec.inputs ?? {}) };
    this.update(
      (d) => {
        d.nodes.push(node);
        const g = new Graph(d);
        const link = (from: string, to: string, handle?: string) => d.edges.push({ from, to, ...(handle ? { handle } : {}) });
        switch (target.kind) {
          case 'edge': {
            const i = d.edges.findIndex((e) => edgeKey(e) === target.edgeId);
            if (i < 0) break;
            const e = d.edges[i];
            d.edges.splice(i, 1, { from: e.from, to: id, ...(e.handle ? { handle: e.handle } : {}) });
            if (spec.type === 'condition') {
              link(id, e.to, 'true');
              link(id, e.to, 'false');
            } else link(id, e.to);
            break;
          }
          case 'after': {
            // Insert between a node and its single successor, if any.
            const next = target.from === TRIGGER_SOURCE ? g.firstTarget(TRIGGER_SOURCE) : g.nodes.get(target.from)?.type === 'parallel' || g.nodes.get(target.from)?.type === 'condition' ? '' : g.firstTarget(target.from);
            if (next) {
              const i = d.edges.findIndex((e) => e.from === target.from && e.to === next);
              d.edges.splice(i, 1);
            }
            link(target.from, id);
            if (next) {
              if (spec.type === 'condition') {
                link(id, next, 'true');
                link(id, next, 'false');
              } else link(id, next);
            }
            break;
          }
          case 'branch':
            link(target.from, id, target.handle);
            break;
          case 'lane': {
            const join = g.join(target.from);
            link(target.from, id);
            if (join && !join.startsWith('$')) link(id, join);
            break;
          }
          case 'free':
            node.position = target.at;
            d.layout = 'manual';
            break;
        }
      },
      { select: { kind: 'node', id } },
    );
    return id;
  }

  /** Deletes a node; a node with one way in and one way out is bridged so the flow stays connected. */
  deleteNode(id: string) {
    this.update(
      (d) => {
        const ins = d.edges.filter((e) => e.to === id);
        const outs = d.edges.filter((e) => e.from === id);
        const targets = [...new Set(outs.map((e) => e.to))];
        d.nodes = d.nodes.filter((n) => n.id !== id);
        d.edges = d.edges.filter((e) => e.from !== id && e.to !== id);
        if (targets.length === 1) {
          for (const e of ins) {
            const dup = d.edges.some((x) => x.from === e.from && x.to === targets[0] && (x.handle ?? '') === (e.handle ?? ''));
            if (!dup) d.edges.push({ from: e.from, to: targets[0], ...(e.handle ? { handle: e.handle } : {}) });
          }
        }
        // Drop references-free orphans? No: keep other nodes; validation flags them.
      },
      { select: null },
    );
  }

  deleteEdge(edgeId: string) {
    this.update((d) => {
      d.edges = d.edges.filter((e) => edgeKey(e) !== edgeId);
    }, { select: null });
  }

  /** Connects two nodes (drag from a port). Replaces an existing edge on the same port. */
  connect(from: string, to: string, handle?: string) {
    if (from === to) return;
    this.update((d) => {
      const kind = from === TRIGGER_SOURCE ? 'trigger' : d.nodes.find((n) => n.id === from)?.type;
      if (kind !== 'parallel') d.edges = d.edges.filter((e) => !(e.from === from && (e.handle ?? '') === (handle ?? '')));
      if (!d.edges.some((e) => e.from === from && e.to === to && (e.handle ?? '') === (handle ?? ''))) d.edges.push({ from, to, ...(handle ? { handle } : {}) });
    });
  }

  updateNode(id: string, patch: Partial<WorkflowNode> | ((n: WorkflowNode) => void), coalesce?: string) {
    this.update(
      (d) => {
        const n = d.nodes.find((x) => x.id === id);
        if (!n) return;
        if (typeof patch === 'function') patch(n);
        else Object.assign(n, patch);
      },
      { coalesce: coalesce ? `${id}:${coalesce}` : undefined },
    );
  }

  /** Renames a node id, rewriting edges and {{steps.<id>...}} references. */
  renameNode(id: string, next: string) {
    if (!/^[A-Za-z0-9_-]{1,64}$/.test(next) || this.state.def.nodes.some((n) => n.id === next)) return false;
    this.update((d) => {
      for (const n of d.nodes) if (n.id === id) n.id = next;
      for (const e of d.edges) {
        if (e.from === id) e.from = next;
        if (e.to === id) e.to = next;
        delete e.id;
      }
      const re = new RegExp(`(\\{\\{\\s*steps\\.)${id.replace(/[-]/g, '\\-')}(?=[.\\s}\\[])`, 'g');
      const rewrite = (v: unknown): unknown =>
        typeof v === 'string' ? v.replace(re, `$1${next}`) : Array.isArray(v) ? v.map(rewrite) : v && typeof v === 'object' ? Object.fromEntries(Object.entries(v).map(([k, x]) => [k, rewrite(x)])) : v;
      for (const n of d.nodes) {
        if (n.inputs) n.inputs = rewrite(n.inputs) as Record<string, unknown>;
        if (n.condition) n.condition = rewrite(n.condition) as any;
        if (n.match) n.match = rewrite(n.match) as any;
        if (n.until) n.until = rewrite(n.until) as string;
      }
    }, { select: { kind: 'node', id: next } });
    return true;
  }

  moveNode(id: string, at: Position) {
    this.update(
      (d) => {
        const lay = this.state.layout;
        if (d.layout !== 'manual') {
          // Freeze the current auto layout so only this node moves.
          for (const n of d.nodes) {
            const b = lay.boxes[n.id];
            if (b && !n.position) n.position = { x: b.x, y: b.y };
          }
          const tb = lay.boxes[TRIGGER_SOURCE];
          if (tb) d.meta = { ...(d.meta ?? {}), trigger_position: { x: tb.x, y: tb.y } };
          d.layout = 'manual';
        }
        if (id === TRIGGER_SOURCE) d.meta = { ...(d.meta ?? {}), trigger_position: { x: Math.round(at.x), y: Math.round(at.y) } };
        const n = d.nodes.find((x) => x.id === id);
        if (n) n.position = { x: Math.round(at.x), y: Math.round(at.y) };
      },
      { coalesce: `move:${id}` },
    );
  }

  /** Back to automatic layout. */
  autoLayout() {
    this.update((d) => {
      d.layout = 'auto';
      for (const n of d.nodes) delete n.position;
      if (d.meta) delete d.meta.trigger_position;
    });
  }

  setTrigger(patch: Partial<Trigger>, coalesce?: string) {
    this.update((d) => {
      d.trigger = { ...d.trigger, ...patch };
      if (d.trigger.type !== 'event') {
        delete d.trigger.event;
        delete d.trigger.filter;
      }
      if (d.trigger.type !== 'cron') delete d.trigger.cron;
    }, { coalesce: coalesce ? `trigger:${coalesce}` : undefined });
  }

  setName(name: string) {
    this.update((d) => {
      d.name = name;
    }, { coalesce: 'name' });
  }

  duplicateNode(id: string): string | undefined {
    const n = this.state.def.nodes.find((x) => x.id === id);
    if (!n || n.type === 'condition' || n.type === 'parallel') return undefined;
    const copy = clone(n);
    copy.id = this.newId(n.id);
    copy.name = n.name ? `${n.name} (copy)` : undefined;
    this.update((d) => {
      d.nodes.push(copy);
      const outs = d.edges.filter((e) => e.from === id);
      d.edges = d.edges.filter((e) => e.from !== id);
      d.edges.push({ from: id, to: copy.id });
      for (const e of outs) d.edges.push({ ...e, id: undefined, from: copy.id });
    }, { select: { kind: 'node', id: copy.id } });
    return copy.id;
  }
}

function defaultInputs(schema: Record<string, any> | undefined): Record<string, unknown> {
  const out: Record<string, unknown> = {};
  for (const [k, ps] of Object.entries((schema?.properties ?? {}) as Record<string, any>)) {
    if (ps && 'default' in ps) out[k] = ps.default;
    else if (ps?.['x-placeholder'] && typeof ps['x-placeholder'] === 'string' && ps['x-placeholder'].includes('{{')) out[k] = ps['x-placeholder'];
  }
  return out;
}

/** Fills missing arrays and edge ids, drops undefined. */
export function normalize(d: Definition): Definition {
  d.nodes ??= [];
  d.edges ??= [];
  d.trigger ??= { type: 'manual' };
  for (const e of d.edges) {
    if (!e.handle) delete e.handle;
    e.id = edgeKey({ ...e, id: undefined });
  }
  return d;
}

const SERVER_FIELDS = new Set(['version', 'updated_at', 'created_at', 'tenant_id']);

/** Stable JSON for dirty checks (ignores server-managed fields and key order). */
export function canonicalJSON(d: Definition): string {
  const sort = (v: unknown): unknown =>
    Array.isArray(v) ? v.map(sort) : v && typeof v === 'object' ? Object.fromEntries(Object.keys(v).filter((k) => (v as any)[k] !== undefined).sort().map((k) => [k, sort((v as any)[k])])) : v;
  const copy: Record<string, unknown> = {};
  for (const [k, v] of Object.entries(d)) if (!SERVER_FIELDS.has(k)) copy[k] = v;
  if (Array.isArray(copy.edges)) copy.edges = (copy.edges as WorkflowEdge[]).map((e) => ({ from: e.from, to: e.to, handle: e.handle || undefined }));
  return JSON.stringify(sort(copy));
}

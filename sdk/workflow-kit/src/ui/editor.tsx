import { Fragment } from 'preact';
import { useCallback, useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { formatDuration } from '../core/conditions';
import { hasErrors } from '../core/validate';
import { canonicalJSON, EditorStore, emptyDefinition, type EditorState, type InsertTarget, type NewNode } from '../core/store';
import { KitError, TRIGGER_SOURCE, type Catalog, type Definition, type JSONSchema, type KitAdapter, type Run } from '../core/types';
import { Canvas } from './canvas';
import { Dialog, modKey, nodeMeta, Toast, useWidth, type ToastState } from './common';
import { Icon } from './icons';
import { Inspector } from './inspector';
import { Palette } from './palette';

export interface EditorProps {
  adapter: KitAdapter;
  workflowId?: string;
  /** A definition to start from when there is no workflowId. */
  initial?: Definition;
  autosave?: boolean;
  readonly?: boolean;
  /** Sample event data for test runs (defaults to an example built from the event schema). */
  sampleEvent?: Record<string, unknown>;
  emit: (name: string, detail: unknown) => void;
  /** Called with the store once ready (for the element's imperative API). */
  onStore?: (store: EditorStore, api: EditorApi) => void;
}

export interface EditorApi {
  save(): Promise<Definition | undefined>;
  testRun(data?: Record<string, unknown>): Promise<Run | undefined>;
}

type SaveState = 'saved' | 'dirty' | 'saving' | 'error' | 'blocked' | 'new';

export function exampleFromSchema(s: JSONSchema | undefined, key = ''): unknown {
  if (!s) return {};
  if (s.default !== undefined) return s.default;
  if (Array.isArray(s.enum) && s.enum.length) return s.enum[0];
  const t = Array.isArray(s.type) ? s.type[0] : s.type;
  switch (t) {
    case 'string':
      if (s.format === 'email' || /email|customer|contact/i.test(key)) return 'ada@example.com';
      if (s.format === 'date-time') return new Date().toISOString();
      if (/name/i.test(key)) return 'Ada Lovelace';
      if (/id$/i.test(key)) return `${key.replace(/_?id$/i, '') || 'id'}_123`;
      return s.title ? `Example ${String(s.title).toLowerCase()}` : 'example';
    case 'integer':
      return /seat|count|qty/i.test(key) ? 12 : 3;
    case 'number':
      return /amount|price|total/i.test(key) ? 249 : 1.5;
    case 'boolean':
      return true;
    case 'array':
      return [exampleFromSchema(s.items, key)];
    default:
      return Object.fromEntries(Object.entries((s.properties ?? {}) as Record<string, JSONSchema>).map(([k, ps]) => [k, exampleFromSchema(ps, k)]));
  }
}

export function Editor(props: EditorProps) {
  const { adapter } = props;
  const root = useRef<HTMLDivElement>(null);
  const width = useWidth(root);
  const narrow = width < 760;
  const [catalog, setCatalog] = useState<Catalog | null>(null);
  const [store, setStore] = useState<EditorStore | null>(null);
  const [state, setState] = useState<EditorState | null>(null);
  const [loadError, setLoadError] = useState<string>('');
  const [saveState, setSaveState] = useState<SaveState>('saved');
  const [insert, setInsert] = useState<InsertTarget | null>(null);
  const [paletteOpen, setPaletteOpen] = useState(false);
  const [issuesOpen, setIssuesOpen] = useState(false);
  const [testOpen, setTestOpen] = useState(false);
  const [helpOpen, setHelpOpen] = useState(false);
  const [testRun, setTestRun] = useState<Run | null>(null);
  const [toast, setToast] = useState<ToastState | null>(null);
  const [reload, setReload] = useState(0);
  const savingRef = useRef<Promise<Definition | undefined> | null>(null);
  const canvasEl = () => root.current?.querySelector('.canvas') as any;

  /* ───── load catalog + workflow ───── */
  useEffect(() => {
    let alive = true;
    setLoadError('');
    setStore(null);
    (async () => {
      try {
        const cat = await adapter.catalog();
        let def: Definition;
        if (props.workflowId) def = (await adapter.getWorkflow(props.workflowId)).workflow;
        else def = props.initial ? JSON.parse(JSON.stringify(props.initial)) : emptyDefinition();
        if (!alive) return;
        const s = new EditorStore(def, cat);
        setCatalog(cat);
        setStore(s);
        setState(s.get());
        setSaveState(def.id ? 'saved' : 'new');
        props.emit('ready', { workflow: s.get().def });
      } catch (e) {
        if (alive) setLoadError((e as Error).message || 'Could not load the workflow');
      }
    })();
    return () => {
      alive = false;
    };
  }, [adapter, props.workflowId, reload, props.workflowId ? undefined : props.initial]);

  /* ───── save ───── */
  const save = useCallback(
    async (opts: { force?: boolean; quiet?: boolean } = {}): Promise<Definition | undefined> => {
      if (!store || props.readonly) return undefined;
      if (savingRef.current) await savingRef.current.catch(() => undefined);
      const st = store.get();
      if (!st.dirty && st.def.id && !opts.force) return st.def;
      if (st.def.enabled && hasErrors(st.issues)) {
        setSaveState('blocked');
        if (!opts.quiet) setToast({ message: 'This workflow is live: fix its errors to save, or turn it off first.', error: true });
        return undefined;
      }
      setSaveState('saving');
      const run = (async () => {
        try {
          const res = st.def.id ? await adapter.updateWorkflow(st.def) : await adapter.createWorkflow(st.def);
          store.markSaved(res.workflow);
          setSaveState(store.get().dirty ? 'dirty' : 'saved');
          props.emit('save', { workflow: res.workflow, issues: res.issues });
          return res.workflow;
        } catch (e) {
          const err = e as KitError;
          setSaveState('error');
          if (err.status === 409) {
            setToast({
              message: 'Someone else changed this workflow.',
              error: true,
              action: { label: 'Load theirs', run: () => setReload((n) => n + 1) },
            });
          } else if (!opts.quiet || err.status !== 422) {
            setToast({ message: err.message || 'Save failed', error: true, action: { label: 'Retry', run: () => void save({ force: true }) } });
          }
          props.emit('error', { error: err.message, status: err.status, issues: err.issues });
          return undefined;
        } finally {
          savingRef.current = null;
        }
      })();
      savingRef.current = run;
      return run;
    },
    [store, adapter, props.readonly],
  );

  // Subscribe to store changes; autosave after a pause.
  useEffect(() => {
    if (!store) return;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const unsub = store.subscribe((s) => {
      setState(s);
      props.emit('change', { workflow: s.def, dirty: s.dirty, issues: s.issues });
      if (s.dirty) setSaveState((cur) => (cur === 'saving' ? cur : s.def.enabled && hasErrors(s.issues) ? 'blocked' : 'dirty'));
      if (timer) clearTimeout(timer);
      if (props.autosave !== false && s.dirty && !props.readonly) timer = setTimeout(() => void save({ quiet: true }), 1200);
    });
    return () => {
      unsub();
      if (timer) clearTimeout(timer);
    };
  }, [store, save]);

  // Warn before leaving with unsaved changes.
  useEffect(() => {
    const onUnload = (e: BeforeUnloadEvent) => {
      if (store?.get().dirty) e.preventDefault();
    };
    addEventListener('beforeunload', onUnload);
    return () => removeEventListener('beforeunload', onUnload);
  }, [store]);

  /* ───── test runs (live overlay) ───── */
  useEffect(() => {
    if (!testRun || ['completed', 'failed', 'cancelled'].includes(testRun.status)) return;
    const id = testRun.id;
    const unsub = adapter.subscribe({ run_id: id }, (u) => {
      if (u.run_id !== id) return;
      setTestRun((cur) => {
        if (!cur || cur.id !== id) return cur;
        const next = { ...cur, nodes: { ...cur.nodes } };
        if (u.node) next.nodes[u.node.node_id] = u.node;
        if (u.run) {
          next.status = u.run.status;
          next.error = u.run.error;
          next.failed_node = u.run.failed_node;
          next.duration_ms = u.run.duration_ms;
          next.ended_at = u.run.ended_at;
        }
        return next;
      });
      if (u.run && ['completed', 'failed', 'cancelled'].includes(u.run.status)) {
        void adapter.getRun(id).then((r) => setTestRun((cur) => (cur?.id === id ? r : cur))).catch(() => undefined);
      }
    });
    // Catch up in case updates were missed before subscribing.
    void adapter.getRun(id).then((r) => setTestRun((cur) => (cur?.id === id && r.status !== cur.status ? r : cur))).catch(() => undefined);
    return unsub;
  }, [testRun?.id, adapter]);

  // Clear the overlay when the workflow itself changes (not on save).
  const runRev = useRef('');
  useEffect(() => {
    if (testRun && state && canonicalJSON(state.def) !== runRev.current) setTestRun(null);
  }, [state?.revision]);

  const startTest = async (data: Record<string, unknown>, skipDelays: boolean) => {
    if (!store) return undefined;
    setTestOpen(false);
    try {
      const st = store.get();
      const run = await adapter.testRun(st.def, { name: st.def.trigger.event && !st.def.trigger.event.includes('*') ? st.def.trigger.event : undefined, data }, { skip_delays: skipDelays });
      runRev.current = canonicalJSON(st.def);
      setTestRun(run);
      props.emit('test', { run });
      return run;
    } catch (e) {
      const err = e as KitError;
      setToast({ message: err.status === 422 ? 'Fix the errors before testing.' : err.message, error: true });
      if (err.status === 422) setIssuesOpen(true);
      return undefined;
    }
  };

  useEffect(() => {
    if (store) props.onStore?.(store, { save: () => save({ force: true }), testRun: (data) => startTest(data ?? {}, true) });
  }, [store, save]);

  /* ───── insert / pick ───── */
  const defaultTarget = (): InsertTarget => {
    const st = store!.get();
    const sel = st.selection;
    if (sel?.kind === 'trigger') return { kind: 'after', from: TRIGGER_SOURCE };
    if (sel?.kind === 'node') {
      const n = st.def.nodes.find((x) => x.id === sel.id);
      if (n?.type === 'parallel') return { kind: 'lane', from: n.id };
      if (n?.type === 'condition') {
        const out = st.def.edges.filter((e) => e.from === n.id);
        const free = (['true', 'false'] as const).find((h) => !out.some((e) => e.handle === h));
        if (free) return { kind: 'branch', from: n.id, handle: free };
        return { kind: 'edge', edgeId: st.layout.edges.find((e) => e.edge.from === n.id && e.edge.handle === 'true')!.id };
      }
      if (n) return { kind: 'after', from: n.id };
    }
    const slot = st.layout.slots.find((s) => s.kind === 'after');
    if (slot) return { kind: 'after', from: slot.from };
    return { kind: 'free', at: { x: st.layout.bounds.x + st.layout.bounds.w + 60, y: 120 } };
  };

  const pick = (spec: NewNode) => {
    if (!store) return;
    const target = insert ?? defaultTarget();
    const id = store.addNode(spec, target);
    setInsert(null);
    if (narrow) setPaletteOpen(false);
    requestAnimationFrame(() => canvasEl()?.__focus?.(id));
  };

  const insertContext = (t: InsertTarget | null): string | undefined => {
    if (!t || !store) return undefined;
    const st = store.get();
    const name = (id: string) => (id === TRIGGER_SOURCE ? 'the trigger' : nodeMeta(st.def.nodes.find((n) => n.id === id)!, catalog!).title);
    switch (t.kind) {
      case 'edge': {
        const e = st.layout.edges.find((x) => x.id === t.edgeId)?.edge;
        return e ? `Insert between ${name(e.from)} and ${name(e.to)}` : undefined;
      }
      case 'after':
        return `Add after ${name(t.from)}`;
      case 'branch':
        return `Add to the ${t.handle === 'true' ? 'Yes' : 'No'} branch of ${name(t.from)}`;
      case 'lane':
        return `Add a lane to ${name(t.from)}`;
    }
    return undefined;
  };

  /* ───── keyboard shortcuts ───── */
  const onKeyDown = (e: KeyboardEvent) => {
    if (!store) return;
    const path = e.composedPath() as HTMLElement[];
    const typing = path.some((el) => el instanceof HTMLElement && (el.tagName === 'INPUT' || el.tagName === 'TEXTAREA' || el.tagName === 'SELECT' || el.isContentEditable));
    const mod = e.metaKey || e.ctrlKey;
    const key = e.key.toLowerCase();
    if (mod && key === 's') {
      e.preventDefault();
      void save({ force: true });
      return;
    }
    if (mod && key === 'enter') {
      e.preventDefault();
      setTestOpen(true);
      return;
    }
    if (typing) {
      if (e.key === 'Escape') (e.target as HTMLElement).blur?.();
      return;
    }
    if (props.readonly) return;
    if (mod && key === 'z') {
      e.preventDefault();
      if (e.shiftKey) store.redo();
      else store.undo();
    } else if (mod && key === 'y') {
      e.preventDefault();
      store.redo();
    } else if (mod && key === 'd') {
      const sel = store.get().selection;
      if (sel?.kind === 'node') {
        e.preventDefault();
        store.duplicateNode(sel.id);
      }
    } else if (!mod && (e.key === 'Delete' || e.key === 'Backspace')) {
      const sel = store.get().selection;
      if (sel?.kind === 'node') {
        e.preventDefault();
        store.deleteNode(sel.id);
      } else if (sel?.kind === 'edge') {
        e.preventDefault();
        store.deleteEdge(sel.id);
      }
    } else if (!mod && (e.key === '/' || key === 'a')) {
      e.preventDefault();
      setInsert(defaultTarget());
      setPaletteOpen(true);
    } else if (!mod && (e.key === '+' || e.key === '=')) canvasEl()?.__zoom?.(1);
    else if (!mod && e.key === '-') canvasEl()?.__zoom?.(-1);
    else if (!mod && e.key === '0') canvasEl()?.__fit?.();
    else if (e.key === '?') setHelpOpen(true);
    else if (e.key === 'Escape') {
      if (insert) setInsert(null);
      else if (issuesOpen) setIssuesOpen(false);
      else if (paletteOpen && narrow) setPaletteOpen(false);
      else store.select(null);
    }
  };

  /* ───── render ───── */
  if (loadError) {
    return (
      <div class="app" ref={root}>
        <div class="empty-state">
          <div class="empty-card" role="alert">
            <span class="empty-art" style={{ background: 'var(--gf-danger-subtle)', color: 'var(--gf-danger-text)' }}>
              <Icon name="alert-circle" size={22} />
            </span>
            <h2>Couldn't load the workflow</h2>
            <p>{loadError}</p>
            <button class="btn primary" onClick={() => setReload((n) => n + 1)}>
              <Icon name="retry" size={14} /> Try again
            </button>
          </div>
        </div>
      </div>
    );
  }
  if (!store || !state || !catalog) {
    return (
      <div class="app" ref={root} aria-busy="true">
        <div class="empty-state">
          <div class="savestate saving" role="status">
            <span class="dot" /> Loading workflow…
          </div>
        </div>
      </div>
    );
  }

  const def = state.def;
  const errors = state.issues.filter((i) => i.severity === 'error');
  const warnings = state.issues.filter((i) => i.severity === 'warning' && i.code !== 'empty');
  const showPalette = !props.readonly && (!narrow || paletteOpen || !!insert);
  const inspectorOpen = state.selection && state.selection.kind !== 'edge';
  const saveLabel: Record<SaveState, string> = {
    saved: def.version ? `Saved · v${def.version}` : 'Saved',
    dirty: props.autosave === false ? 'Unsaved changes' : 'Saving soon…',
    saving: 'Saving…',
    error: 'Not saved',
    blocked: `Fix ${errors.length} issue${errors.length === 1 ? '' : 's'} to save`,
    new: 'Not saved yet',
  };

  return (
    <div class={`app${narrow ? ' narrow' : ''}`} ref={root} onKeyDown={onKeyDown as any}>
      <header class="toolbar">
        {!props.readonly && (
          <button class="btn icon ghost only-narrow" aria-label="Add a step" aria-expanded={paletteOpen} onClick={() => { setPaletteOpen((o) => !o); setInsert(null); }}>
            <Icon name="plus" size={16} />
          </button>
        )}
        <input class="title-input" aria-label="Workflow name" value={def.name} readOnly={props.readonly} onInput={(e) => store.setName((e.target as HTMLInputElement).value)} />
        <span class={`savestate ${saveState === 'saving' ? 'saving' : saveState === 'error' || saveState === 'blocked' ? 'error' : saveState === 'saved' ? '' : 'dirty'} hide-narrow`} role="status" aria-live="polite">
          <span class="dot" />
          {saveLabel[saveState]}
        </span>
        <span class="grow" />
        {(errors.length > 0 || warnings.length > 0) && (
          <button class={`btn sm ghost issues-btn ${errors.length ? 'err' : 'warn'}`} aria-expanded={issuesOpen} onClick={() => setIssuesOpen((o) => !o)} title="Problems">
            <Icon name={errors.length ? 'alert-circle' : 'alert'} size={14} />
            {errors.length || warnings.length}
            <span class="hide-narrow">{errors.length ? (errors.length === 1 ? ' error' : ' errors') : warnings.length === 1 ? ' warning' : ' warnings'}</span>
          </button>
        )}
        {!props.readonly && (
          <div class="btngroup hide-narrow" role="group" aria-label="History">
            <button class="btn sm icon" aria-label="Undo" title={`Undo (${modKey()}Z)`} disabled={!state.canUndo} onClick={() => store.undo()}>
              <Icon name="undo" size={14} />
            </button>
            <button class="btn sm icon" aria-label="Redo" title={`Redo (${modKey()}⇧Z)`} disabled={!state.canRedo} onClick={() => store.redo()}>
              <Icon name="redo" size={14} />
            </button>
          </div>
        )}
        {!props.readonly && (
          <label class={`switch${def.enabled ? ' on' : ''}`} title={def.enabled ? 'Live: runs on its trigger' : 'Off: only test runs'}>
            <input
              type="checkbox"
              checked={!!def.enabled}
              onChange={async (e) => {
                const on = (e.target as HTMLInputElement).checked;
                if (on && errors.length) {
                  (e.target as HTMLInputElement).checked = false;
                  setIssuesOpen(true);
                  setToast({ message: `Fix ${errors.length} error${errors.length > 1 ? 's' : ''} before turning the workflow on.`, error: true });
                  return;
                }
                store.update((d) => {
                  d.enabled = on;
                });
                const saved = await save({ force: true });
                if (saved) setToast({ message: on ? 'Workflow is live.' : 'Workflow turned off.' });
              }}
            />
            <span class="track" />
            <span class="hide-narrow">{def.enabled ? 'Live' : 'Off'}</span>
          </label>
        )}
        <button class="btn sm" onClick={() => setTestOpen(true)} title={`Test run (${modKey()}↵)`}>
          <Icon name="play" size={13} />
          <span class="hide-narrow">Test</span>
        </button>
        {!props.readonly && props.autosave === false && (
          <button class="btn sm primary" disabled={!state.dirty || saveState === 'saving'} onClick={() => void save({ force: true })}>
            Save
          </button>
        )}
        <button class="btn sm icon ghost hide-narrow" aria-label="Keyboard shortcuts" title="Keyboard shortcuts (?)" onClick={() => setHelpOpen(true)}>
          <Icon name="keyboard" size={15} />
        </button>
      </header>

      <div class="body">
        {showPalette && <Palette catalog={catalog} onPick={pick} context={insertContext(insert)} onClose={insert || narrow ? () => { setInsert(null); setPaletteOpen(false); } : undefined} autoFocus={!!insert || (narrow && paletteOpen)} />}
        <Canvas
          def={def}
          layout={state.layout}
          catalog={catalog}
          issues={testRun ? [] : state.issues}
          selection={state.selection}
          run={testRun}
          readonly={props.readonly}
          touch={narrow}
          fitKey={`${def.id ?? 'new'}:${reload}`}
          activeTarget={insert ? (insert.kind === 'edge' ? `edge:${insert.edgeId}` : `${insert.kind}:${'from' in insert ? insert.from : ''}:${insert.kind === 'branch' ? insert.handle : ''}`) : undefined}
          onSelect={(sel) => {
            store.select(sel);
            props.emit('select', { selection: sel });
          }}
          onOpen={(sel) => store.select(sel)}
          onInsert={(t) => {
            setInsert(t);
            setPaletteOpen(true);
          }}
          onDrop={(spec, t) => {
            const id = store.addNode(spec, t);
            requestAnimationFrame(() => canvasEl()?.__focus?.(id));
          }}
          onConnect={(from, to, handle) => store.connect(from, to, handle)}
          onMove={(id, at) => store.moveNode(id, at)}
          onDelete={(sel) => sel?.kind === 'node' && store.deleteNode(sel.id)}
          onAutoLayout={() => store.autoLayout()}
        >
          {def.nodes.length === 0 && !props.readonly && (
            <div class="empty-state">
              <div class="empty-card" style={{ marginTop: '120px' }}>
                <span class="empty-art">
                  <Icon name="bolt" size={22} />
                </span>
                <h2>Build your first automation</h2>
                <p>Pick what starts it, then add steps. Branches, delays and waits are one click away.</p>
                <div style={{ display: 'flex', gap: '8px', justifyContent: 'center' }}>
                  <button class="btn" onClick={() => store.select({ kind: 'trigger' })}>
                    Choose trigger
                  </button>
                  <button class="btn primary" onClick={() => { setInsert({ kind: 'after', from: TRIGGER_SOURCE }); setPaletteOpen(true); }}>
                    <Icon name="plus" size={14} /> Add a step
                  </button>
                </div>
              </div>
            </div>
          )}
          {testRun && <TestBanner run={testRun} catalog={catalog} def={def} onClear={() => setTestRun(null)} onSelect={(id) => store.select({ kind: 'node', id })} />}
        </Canvas>
        {inspectorOpen && (
          <Inspector
            store={store}
            catalog={catalog}
            adapter={adapter}
            testRun={testRun}
            readonly={props.readonly}
            onClose={() => store.select(null)}
            onInsert={(t) => {
              setInsert(t);
              setPaletteOpen(true);
            }}
            onRunNow={async () => {
              try {
                const r = await adapter.runWorkflow(def.id!, {});
                runRev.current = canonicalJSON(state.def);
                setTestRun(r);
              } catch (e) {
                setToast({ message: (e as Error).message, error: true });
              }
            }}
          />
        )}
      </div>

      {issuesOpen && (
        <div class="menu" role="dialog" aria-label="Problems">
          {[...errors, ...warnings].map((i, n) => {
            const node = i.node_id ? def.nodes.find((x) => x.id === i.node_id) : undefined;
            return (
              <button
                key={n}
                class="issue"
                onClick={() => {
                  setIssuesOpen(false);
                  if (node) {
                    store.select({ kind: 'node', id: node.id });
                    canvasEl()?.__focus?.(node.id);
                  } else if (i.field?.startsWith('trigger')) store.select({ kind: 'trigger' });
                }}
              >
                <Icon name={i.severity === 'error' ? 'alert-circle' : 'alert'} size={15} />
                <span>
                  <span style={{ display: 'block' }}>{i.message}</span>
                  <span class="where">{node ? nodeMeta(node, catalog).title : i.field?.startsWith('trigger') ? 'Trigger' : 'Workflow'}</span>
                </span>
              </button>
            );
          })}
        </div>
      )}

      {testOpen && <TestDialog def={def} catalog={catalog} sample={props.sampleEvent} lastData={testRun?.event?.data} onClose={() => setTestOpen(false)} onRun={startTest} hasErrors={errors.length > 0} />}
      {helpOpen && <Shortcuts onClose={() => setHelpOpen(false)} />}
      <Toast toast={toast} onClose={() => setToast(null)} />
    </div>
  );
}

function TestBanner({ run, catalog, def, onClear, onSelect }: { run: Run; catalog: Catalog; def: Definition; onClear: () => void; onSelect: (id: string) => void }) {
  const done = ['completed', 'failed', 'cancelled'].includes(run.status);
  const failed = run.failed_node ? def.nodes.find((n) => n.id === run.failed_node) : undefined;
  return (
    <div class="hintbar" role="status" aria-live="polite" onPointerDown={(e) => e.stopPropagation()}>
      <span class={`pill ${run.status === 'waiting' ? 'waiting' : run.status}`}>{run.test ? 'Test run' : 'Run'} · {run.status}</span>
      {done && run.duration_ms !== undefined && <span>{formatDuration(run.duration_ms)}</span>}
      {failed && (
        <button class="btn sm ghost" onClick={() => onSelect(failed.id)}>
          Failed at {nodeMeta(failed, catalog).title}
        </button>
      )}
      <button class="btn sm icon ghost" aria-label="Clear test results" onClick={onClear}>
        <Icon name="x" size={13} />
      </button>
    </div>
  );
}

function TestDialog(p: { def: Definition; catalog: Catalog; sample?: Record<string, unknown>; lastData?: Record<string, unknown>; hasErrors: boolean; onClose: () => void; onRun: (data: Record<string, unknown>, skip: boolean) => void }) {
  const ev = p.catalog.events.find((e) => e.name === p.def.trigger.event);
  const initial = useMemo(() => JSON.stringify(p.lastData ?? p.sample ?? (ev?.schema ? exampleFromSchema(ev.schema) : {}), null, 2), []);
  const [text, setText] = useState(initial);
  const [skip, setSkip] = useState(true);
  const [err, setErr] = useState('');
  const go = () => {
    try {
      const data = text.trim() ? JSON.parse(text) : {};
      if (typeof data !== 'object' || Array.isArray(data) || data === null) throw new Error('Event data must be a JSON object');
      p.onRun(data, skip);
    } catch (e) {
      setErr((e as Error).message);
    }
  };
  return (
    <Dialog
      title="Test this workflow"
      description={`Runs the current draft against a sample ${p.def.trigger.type === 'event' && p.def.trigger.event ? `“${p.def.trigger.event}” event` : 'event'}. Results appear on the canvas; actions really run, with run.test set.`}
      onClose={p.onClose}
      footer={
        <>
          <button class="btn" onClick={p.onClose}>
            Cancel
          </button>
          <button class="btn primary" onClick={go} disabled={p.hasErrors}>
            <Icon name="play" size={13} /> Run test
          </button>
        </>
      }
    >
      {p.hasErrors && <div class="callout err">Fix the workflow's errors first.</div>}
      <div class="field">
        <label class="field-label" for="gf-test-data">
          Event data <span class="type">JSON</span>
        </label>
        <textarea id="gf-test-data" class="textarea code" spellcheck={false} value={text} aria-invalid={!!err} onInput={(e) => { setText((e.target as HTMLTextAreaElement).value); setErr(''); }} onKeyDown={(e) => (e.metaKey || e.ctrlKey) && e.key === 'Enter' && go()} />
        {err && <div class="ferr">{err}</div>}
      </div>
      <label class={`switch${skip ? ' on' : ''}`}>
        <input type="checkbox" checked={skip} onChange={(e) => setSkip((e.target as HTMLInputElement).checked)} />
        <span class="track" />
        Skip delays and waits
      </label>
    </Dialog>
  );
}

function Shortcuts({ onClose }: { onClose: () => void }) {
  const m = modKey();
  const rows: [string, string[]][] = [
    ['Add a step after the selection', ['A', '/']],
    ['Move between steps', ['Tab', '↑', '↓', '←', '→']],
    ['Edit the focused step', ['Enter']],
    ['Delete the selection', ['Del']],
    ['Duplicate step', [m, 'D']],
    ['Undo / redo', [m, 'Z', '⇧']],
    ['Save now', [m, 'S']],
    ['Test run', [m, '↵']],
    ['Zoom in / out / fit', ['+', '−', '0']],
    ['Insert a variable in a field', ['{{', 'Ctrl', 'Space']],
    ['Close panel / deselect', ['Esc']],
  ];
  return (
    <Dialog title="Keyboard shortcuts" onClose={onClose} footer={<button class="btn" onClick={onClose}>Close</button>}>
      <div class="shortcuts">
        {rows.map(([label, keys]) => (
          <Fragment key={label}>
            <span>{label}</span>
            <span>
              {keys.map((k) => (
                <span key={k} class="kbd">{k}</span>
              ))}
            </span>
          </Fragment>
        ))}
      </div>
    </Dialog>
  );
}

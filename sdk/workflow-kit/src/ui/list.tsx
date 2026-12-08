import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { emptyDefinition } from '../core/store';
import type { Catalog, Definition, KitAdapter, KitError } from '../core/types';
import { Dialog, nodeMeta, relTime, Toast, triggerMeta, useWidth, type ToastState } from './common';
import { ActionIcon, Icon } from './icons';

export interface ListProps {
  adapter: KitAdapter;
  emit: (name: string, detail: unknown) => boolean;
  /** Link template for workflows, e.g. "/automations/{id}". Without it, "open" events are emitted. */
  href?: string;
  readonly?: boolean;
}

export function WorkflowList(p: ListProps) {
  const root = useRef<HTMLDivElement>(null);
  const narrow = useWidth(root) < 760;
  const [items, setItems] = useState<Definition[] | null>(null);
  const [catalog, setCatalog] = useState<Catalog>({ actions: [], events: [] });
  const [q, setQ] = useState('');
  const [error, setError] = useState('');
  const [confirm, setConfirm] = useState<Definition | null>(null);
  const [toast, setToast] = useState<ToastState | null>(null);
  const [, tick] = useState(0);

  const load = async () => {
    try {
      const [wfs, cat] = await Promise.all([p.adapter.listWorkflows(), p.adapter.catalog()]);
      setItems(wfs);
      setCatalog(cat);
      setError('');
    } catch (e) {
      setError((e as Error).message);
    }
  };
  useEffect(() => void load(), [p.adapter]);
  useEffect(() => {
    const unsub = p.adapter.subscribe({}, (u) => {
      if (u.type === 'workflow.updated' || u.type === 'workflow.deleted') void load();
    });
    const t = setInterval(() => tick((n) => n + 1), 30000);
    return () => {
      unsub();
      clearInterval(t);
    };
  }, [p.adapter]);

  const shown = useMemo(() => {
    const s = q.trim().toLowerCase();
    return (items ?? []).filter((w) => !s || w.name.toLowerCase().includes(s) || (w.description ?? '').toLowerCase().includes(s) || (w.trigger.event ?? '').includes(s));
  }, [items, q]);

  const open = (w: Definition) => {
    const notCancelled = p.emit('open', { id: w.id, workflow: w });
    if (notCancelled && p.href) location.assign(p.href.replace('{id}', encodeURIComponent(w.id!)));
  };

  const create = async () => {
    if (!p.emit('create', {})) return;
    try {
      const res = await p.adapter.createWorkflow(emptyDefinition('Untitled workflow'));
      setItems((cur) => [res.workflow, ...(cur ?? [])]);
      open(res.workflow);
    } catch (e) {
      setToast({ message: (e as Error).message, error: true });
    }
  };

  const toggle = async (w: Definition, on: boolean) => {
    setItems((cur) => cur?.map((x) => (x.id === w.id ? { ...x, enabled: on } : x)) ?? cur);
    try {
      const res = await p.adapter.setEnabled(w.id!, on);
      setItems((cur) => cur?.map((x) => (x.id === w.id ? res.workflow : x)) ?? cur);
    } catch (e) {
      const err = e as KitError;
      setItems((cur) => cur?.map((x) => (x.id === w.id ? { ...x, enabled: !on } : x)) ?? cur);
      setToast({ message: err.status === 422 ? `“${w.name}” has ${err.issues?.filter((i) => i.severity === 'error').length ?? 'some'} errors. Open it to fix them.` : err.message, error: true, action: err.status === 422 ? { label: 'Open', run: () => open(w) } : undefined });
    }
  };

  const duplicate = async (w: Definition) => {
    try {
      const res = await p.adapter.duplicateWorkflow(w.id!);
      setItems((cur) => [res.workflow, ...(cur ?? [])]);
      setToast({ message: `Duplicated as “${res.workflow.name}”.` });
    } catch (e) {
      setToast({ message: (e as Error).message, error: true });
    }
  };

  const remove = async (w: Definition) => {
    setConfirm(null);
    const prev = items;
    setItems((cur) => cur?.filter((x) => x.id !== w.id) ?? cur);
    try {
      await p.adapter.deleteWorkflow(w.id!);
      p.emit('delete', { id: w.id });
      setToast({ message: `Deleted “${w.name}”.` });
    } catch (e) {
      setItems(prev);
      setToast({ message: (e as Error).message, error: true });
    }
  };

  return (
    <div class={`app${narrow ? ' narrow' : ''}`} ref={root}>
      <header class="toolbar">
        <strong style={{ fontSize: '14px' }}>Workflows</strong>
        {items && <span class="pill plain">{items.length}</span>}
        <span class="grow" />
        <div style={{ position: 'relative', width: narrow ? '140px' : '240px' }}>
          <span style={{ position: 'absolute', left: '10px', top: '9px', color: 'var(--gf-subtle)', pointerEvents: 'none' }}>
            <Icon name="search" size={14} />
          </span>
          <input class="input" type="search" style={{ paddingLeft: '30px', height: '32px' }} placeholder="Search" aria-label="Search workflows" value={q} onInput={(e) => setQ((e.target as HTMLInputElement).value)} />
        </div>
        {!p.readonly && (
          <button class="btn primary" onClick={() => void create()}>
            <Icon name="plus" size={14} />
            <span class="hide-narrow">New workflow</span>
          </button>
        )}
      </header>
      <div class="wlist">
        {error && (
          <div class="callout err" role="alert">
            {error}{' '}
            <button class="btn sm" onClick={() => void load()}>
              Retry
            </button>
          </div>
        )}
        {items === null && !error && <div class="hint">Loading workflows…</div>}
        {items?.length === 0 && (
          <div class="empty-state" style={{ position: 'relative', minHeight: '360px' }}>
            <div class="empty-card">
              <span class="empty-art">
                <Icon name="bolt" size={22} />
              </span>
              <h2>Automate your busywork</h2>
              <p>Workflows run on their own when something happens in your account: send emails, update records, wait for replies.</p>
              {!p.readonly && (
                <button class="btn primary" onClick={() => void create()}>
                  <Icon name="plus" size={14} /> Create your first workflow
                </button>
              )}
            </div>
          </div>
        )}
        {items && items.length > 0 && shown.length === 0 && <div class="hint">No workflows match “{q}”.</div>}
        <div class="wgrid" role="list">
          {shown.map((w) => {
            const tm = triggerMeta(w);
            const steps = w.nodes.slice(0, 6).map((n) => nodeMeta(n, catalog));
            return (
              <article key={w.id} class="wcard" role="listitem">
                <div class="top">
                  <ActionIcon icon={tm.icon} color="var(--gf-accent)" />
                  <button class="open" onClick={() => open(w)} aria-label={`Open ${w.name}`}>
                    <h3>{w.name}</h3>
                    <p class="desc">{w.description || `${tm.title} · ${tm.subtitle}`}</p>
                  </button>
                  {!p.readonly && (
                    <label class={`switch act${w.enabled ? ' on' : ''}`} title={w.enabled ? 'Live' : 'Off'}>
                      <input type="checkbox" checked={!!w.enabled} aria-label={`${w.name} is ${w.enabled ? 'live' : 'off'}`} onChange={(e) => void toggle(w, (e.target as HTMLInputElement).checked)} />
                      <span class="track" />
                    </label>
                  )}
                </div>
                <div class="steps-mini" aria-label={`${w.nodes.length} steps`}>
                  {steps.map((m, i) => (
                    <ActionIcon key={i} icon={m.icon} color={m.color} size="sm" />
                  ))}
                  {w.nodes.length > 6 && <span class="hint">+{w.nodes.length - 6}</span>}
                  {!w.nodes.length && <span class="hint">No steps yet</span>}
                </div>
                <div class="foot">
                  <span>{w.enabled ? <span class="pill live">Live</span> : <span class="pill">Off</span>}</span>
                  <span>Edited {relTime(w.updated_at)}</span>
                  <span class="grow" />
                  {!p.readonly && (
                    <>
                      <button class="btn sm icon ghost act" aria-label={`Duplicate ${w.name}`} title="Duplicate" onClick={() => void duplicate(w)}>
                        <Icon name="copy" size={14} />
                      </button>
                      <button class="btn sm icon ghost danger act" aria-label={`Delete ${w.name}`} title="Delete" onClick={() => setConfirm(w)}>
                        <Icon name="trash" size={14} />
                      </button>
                    </>
                  )}
                </div>
              </article>
            );
          })}
        </div>
      </div>
      {confirm && (
        <Dialog
          title={`Delete “${confirm.name}”?`}
          description="The workflow stops running. Its run history is kept."
          onClose={() => setConfirm(null)}
          footer={
            <>
              <button class="btn" onClick={() => setConfirm(null)}>
                Cancel
              </button>
              <button class="btn primary" style={{ background: 'var(--gf-danger)', borderColor: 'var(--gf-danger)' }} onClick={() => void remove(confirm)}>
                Delete
              </button>
            </>
          }
        >
          {null}
        </Dialog>
      )}
      <Toast toast={toast} onClose={() => setToast(null)} />
    </div>
  );
}

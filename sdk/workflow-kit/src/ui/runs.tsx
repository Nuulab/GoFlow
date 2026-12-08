import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { formatDuration } from '../core/conditions';
import { computeLayout } from '../core/layout';
import type { Selection } from '../core/store';
import type { Catalog, KitAdapter, KitError, NodeRun, Run, RunSummary } from '../core/types';
import { Canvas } from './canvas';
import { nodeDuration, nodeMeta, relTime, StatusIcon, Toast, useWidth, type ToastState } from './common';
import { ActionIcon, Icon } from './icons';

export interface RunsProps {
  adapter: KitAdapter;
  workflowId?: string;
  runId?: string;
  /** Link template for traces, e.g. "/console/traces/{trace_id}". */
  traceUrl?: string;
  emit: (name: string, detail: unknown) => void;
}

const FILTERS: [string, string][] = [
  ['', 'All'],
  ['running', 'Running'],
  ['waiting', 'Waiting'],
  ['failed', 'Failed'],
  ['completed', 'Completed'],
];

const TERMINAL = ['completed', 'failed', 'cancelled'];

export function Runs(p: RunsProps) {
  const root = useRef<HTMLDivElement>(null);
  const narrow = useWidth(root) < 760;
  const [catalog, setCatalog] = useState<Catalog>({ actions: [], events: [] });
  const [runs, setRuns] = useState<RunSummary[] | null>(null);
  const [next, setNext] = useState<string | undefined>();
  const [status, setStatus] = useState('');
  const [selected, setSelected] = useState<string | undefined>(p.runId);
  const [run, setRun] = useState<Run | null>(null);
  const [node, setNode] = useState<string | null>(null);
  const [tab, setTab] = useState<'timeline' | 'step' | 'event'>('timeline');
  const [error, setError] = useState('');
  const [toast, setToast] = useState<ToastState | null>(null);
  const [, tick] = useState(0);

  useEffect(() => setSelected(p.runId), [p.runId]);
  useEffect(() => {
    void p.adapter.catalog().then(setCatalog).catch(() => undefined);
  }, [p.adapter]);

  const load = async (more = false) => {
    try {
      const res = await p.adapter.listRuns({ workflow_id: p.workflowId, status: status || undefined, limit: 40, before: more ? next : undefined });
      setRuns((cur) => (more && cur ? [...cur, ...res.runs] : res.runs));
      setNext(res.next_before);
      setError('');
      if (!more && !selected && res.runs[0] && !narrow) setSelected(res.runs[0].id);
    } catch (e) {
      setError((e as Error).message);
    }
  };
  useEffect(() => void load(), [p.adapter, p.workflowId, status]);

  // Live: new runs and status changes.
  useEffect(() => {
    const unsub = p.adapter.subscribe({ workflow_id: p.workflowId }, (u) => {
      if (u.run) {
        setRuns((cur) => {
          if (!cur) return cur;
          const i = cur.findIndex((r) => r.id === u.run!.id);
          if (i >= 0) {
            const copy = cur.slice();
            copy[i] = u.run!;
            return copy;
          }
          return status && u.run!.status !== status ? cur : [u.run!, ...cur];
        });
      }
      if (u.run_id && u.run_id === selectedRef.current) {
        setRun((cur) => {
          if (!cur || cur.id !== u.run_id) return cur;
          const nx = { ...cur, nodes: { ...cur.nodes } };
          if (u.node) nx.nodes[u.node.node_id] = u.node;
          if (u.run) Object.assign(nx, { status: u.run.status, error: u.run.error, failed_node: u.run.failed_node, ended_at: u.run.ended_at, duration_ms: u.run.duration_ms, trace_id: u.run.trace_id ?? cur.trace_id });
          return nx;
        });
        if (u.run && TERMINAL.includes(u.run.status)) void p.adapter.getRun(u.run_id).then((r) => selectedRef.current === r.id && setRun(r)).catch(() => undefined);
      }
    });
    return unsub;
  }, [p.adapter, p.workflowId, status]);

  const selectedRef = useRef(selected);
  selectedRef.current = selected;
  useEffect(() => {
    setNode(null);
    setTab('timeline');
    if (!selected) {
      setRun(null);
      return;
    }
    let alive = true;
    void p.adapter
      .getRun(selected)
      .then((r) => alive && setRun(r))
      .catch((e) => alive && setToast({ message: (e as Error).message, error: true }));
    p.emit('select', { runId: selected });
    return () => {
      alive = false;
    };
  }, [selected, p.adapter]);

  // Refresh relative times and live durations.
  useEffect(() => {
    const t = setInterval(() => tick((n) => n + 1), run && !TERMINAL.includes(run.status) ? 1000 : 30000);
    return () => clearInterval(t);
  }, [run?.status]);

  const def = run?.workflow;
  const layout = useMemo(() => (def ? computeLayout(def) : null), [def]);

  const act = async (what: 'cancel' | 'retry' | 'restart') => {
    if (!run) return;
    try {
      const r = what === 'cancel' ? await p.adapter.cancelRun(run.id) : await p.adapter.retryRun(run.id, { from_start: what === 'restart' });
      if (what === 'cancel') setRun(r);
      else {
        setSelected(r.id);
        setToast({ message: what === 'retry' ? 'Retrying from the failed step.' : 'Re-running from the start.' });
      }
      p.emit(what === 'cancel' ? 'cancel' : 'retry', { run: r });
    } catch (e) {
      setToast({ message: (e as KitError).message, error: true });
    }
  };

  const traceHref = run?.trace_id && p.traceUrl ? p.traceUrl.replace('{trace_id}', encodeURIComponent(run.trace_id)).replace('{run_id}', encodeURIComponent(run.id)) : '';
  const onSelectNode = (sel: Selection) => {
    if (sel?.kind === 'node') {
      setNode(sel.id);
      setTab('step');
    } else if (sel?.kind === 'trigger') setTab('event');
    else setNode(null);
  };

  return (
    <div class={`app${narrow ? ' narrow' : ''}`} ref={root} style={{ gridTemplateRows: '1fr' }}>
      <div class={`runs${selected ? ' has-detail' : ''}`}>
        <section class="runlist" aria-label="Runs">
          <div class="filters" role="group" aria-label="Filter by status">
            {FILTERS.map(([v, label]) => (
              <button key={v} class="chip" style={{ fontFamily: 'var(--gf-font)' }} aria-pressed={status === v} onClick={() => setStatus(v)}>
                {label}
              </button>
            ))}
          </div>
          <div class="items" role="listbox" aria-label="Run history">
            {error && (
              <div class="callout err" style={{ margin: '12px' }}>
                {error}
              </div>
            )}
            {runs === null && !error && <div class="hint" style={{ padding: '16px' }}>Loading runs…</div>}
            {runs?.length === 0 && (
              <div class="empty-card" style={{ margin: '24px 12px', boxShadow: 'none' }}>
                <span class="empty-art">
                  <Icon name="history" size={22} />
                </span>
                <h2>No runs yet</h2>
                <p>Runs appear here the moment the workflow is triggered, and update live.</p>
              </div>
            )}
            {runs?.map((r) => (
              <button key={r.id} class="runitem" role="option" aria-selected={r.id === selected} onClick={() => setSelected(r.id)}>
                <StatusIcon status={r.status} />
                <span class="t">{p.workflowId ? r.event_name || r.trigger : r.workflow_name}</span>
                <span class="d">{r.duration_ms !== undefined && TERMINAL.includes(r.status) ? formatDuration(r.duration_ms) : r.status}</span>
                <span class="s">
                  {relTime(r.started_at)} · {r.trigger}
                  {r.test ? ' · test' : ''}
                  {r.error ? ` · ${r.error}` : ''}
                </span>
              </button>
            ))}
            {next && (
              <div style={{ padding: '12px', textAlign: 'center' }}>
                <button class="btn sm" onClick={() => void load(true)}>
                  Load older runs
                </button>
              </div>
            )}
          </div>
        </section>

        <section class="rundetail" aria-label="Run details">
          {!run && (
            <div class="empty-state">
              <div class="hint">{selected ? 'Loading run…' : 'Select a run to see each step.'}</div>
            </div>
          )}
          {run && def && layout && (
            <>
              <div class="runhead">
                <button class="btn sm icon ghost only-narrow" aria-label="Back to runs" onClick={() => setSelected(undefined)}>
                  <Icon name="chevron-left" size={16} />
                </button>
                <span class={`pill ${run.status}`}>{run.status}</span>
                <h2>{run.workflow_name}</h2>
                <div class="facts">
                  <span>v{run.workflow_version}</span>
                  <span title={run.started_at}>{relTime(run.started_at)}</span>
                  <span>{run.trigger}{run.event?.name && run.trigger !== run.event.name ? ` · ${run.event.name}` : ''}</span>
                  {run.duration_ms !== undefined && TERMINAL.includes(run.status) ? <span>{formatDuration(run.duration_ms)}</span> : <span>{formatDuration(Date.now() - Date.parse(run.started_at))} so far</span>}
                  {run.test && <span class="pill test">test</span>}
                  {run.retry_of && <span>retry of <button class="btn sm ghost mono" style={{ height: '20px', padding: '0 4px' }} onClick={() => setSelected(run.retry_of)}>{run.retry_of.slice(0, 12)}…</button></span>}
                </div>
                <span style={{ flex: 1 }} />
                {!TERMINAL.includes(run.status) && (
                  <button class="btn sm danger" onClick={() => void act('cancel')}>
                    <Icon name="stop" size={12} /> Cancel
                  </button>
                )}
                {run.status === 'failed' && (
                  <button class="btn sm primary" onClick={() => void act('retry')} title="Re-run from the failed step; completed steps are reused">
                    <Icon name="retry" size={13} /> Retry
                  </button>
                )}
                {TERMINAL.includes(run.status) && (
                  <button class="btn sm" onClick={() => void act('restart')} title="Run again from the start with the same event">
                    <Icon name="play" size={12} /> <span class="hide-narrow">Rerun</span>
                  </button>
                )}
                {traceHref && (
                  <a class="btn sm ghost" href={traceHref} target="_top">
                    <Icon name="external" size={13} /> <span class="hide-narrow">Trace</span>
                  </a>
                )}
              </div>
              <div class="runbody">
                <Canvas def={def} layout={layout} catalog={catalog} run={run} readonly fitKey={run.id} touch={narrow} selection={node ? { kind: 'node', id: node } : null} onSelect={onSelectNode} onOpen={onSelectNode} label="Run graph. Tab to move between steps, Enter to see a step's input and output." >
                  {run.error && (
                    <div class="hintbar" role="status" style={{ color: 'var(--gf-danger-text)' }}>
                      <Icon name="alert-circle" size={14} /> {run.error}
                    </div>
                  )}
                </Canvas>
                {(!narrow || node) && (
                  <aside class="inspector" aria-label="Run details" style={narrow ? undefined : { animation: 'none' }}>
                    <span class="grab" aria-hidden="true" />
                    <div class="tabs" role="tablist">
                      <button class="tab" role="tab" aria-selected={tab === 'timeline'} onClick={() => setTab('timeline')}>
                        Timeline
                      </button>
                      <button class="tab" role="tab" aria-selected={tab === 'step'} disabled={!node} onClick={() => setTab('step')}>
                        Step
                      </button>
                      <button class="tab" role="tab" aria-selected={tab === 'event'} onClick={() => setTab('event')}>
                        Event
                      </button>
                      {narrow && (
                        <button class="btn sm icon ghost" style={{ marginLeft: 'auto', alignSelf: 'center' }} aria-label="Close" onClick={() => setNode(null)}>
                          <Icon name="x" size={14} />
                        </button>
                      )}
                    </div>
                    <div class="ibody" role="tabpanel">
                      {tab === 'timeline' && <Timeline run={run} catalog={catalog} onPick={(id) => { setNode(id); setTab('step'); }} />}
                      {tab === 'step' && node && <StepDetail run={run} id={node} catalog={catalog} />}
                      {tab === 'event' && <pre class="json">{JSON.stringify(run.event ?? {}, null, 2)}</pre>}
                    </div>
                  </aside>
                )}
              </div>
            </>
          )}
        </section>
      </div>
      <Toast toast={toast} onClose={() => setToast(null)} />
    </div>
  );
}

function Timeline({ run, catalog, onPick }: { run: Run; catalog: Catalog; onPick: (id: string) => void }) {
  const start = Date.parse(run.started_at);
  const end = run.ended_at ? Date.parse(run.ended_at) : Date.now();
  const total = Math.max(end - start, 1);
  const rows = Object.values(run.nodes)
    .filter((n) => n.started_at)
    .sort((a, b) => Date.parse(a.started_at!) - Date.parse(b.started_at!));
  const def = run.workflow!;
  if (!rows.length) return <div class="hint">No steps have started yet.</div>;
  return (
    <div class="timeline" role="list">
      {rows.map((n) => {
        const s = Date.parse(n.started_at!) - start;
        const e = (n.ended_at ? Date.parse(n.ended_at) : Date.now()) - start;
        const wf = def.nodes.find((x) => x.id === n.node_id);
        const label = wf ? nodeMeta(wf, catalog).title : n.node_id;
        return (
          <button key={n.node_id} role="listitem" class="tl" style={{ width: '100%', border: 0, background: 'transparent', textAlign: 'left', padding: 0 }} onClick={() => onPick(n.node_id)} title={`${label}: ${n.status} ${nodeDuration(n)}`}>
            <span class="lbl">{label}</span>
            <span class="track">
              <span class={`bar ${n.status}`} style={{ left: `${(s / total) * 100}%`, width: `${Math.max(((e - s) / total) * 100, 0.8)}%` }} />
            </span>
          </button>
        );
      })}
      <div class="hint" style={{ display: 'flex', justifyContent: 'space-between', marginTop: '6px' }}>
        <span>0</span>
        <span>{formatDuration(total)}</span>
      </div>
    </div>
  );
}

function StepDetail({ run, id, catalog }: { run: Run; id: string; catalog: Catalog }) {
  const nr: NodeRun | undefined = run.nodes[id];
  const wf = run.workflow?.nodes.find((n) => n.id === id);
  const meta = wf ? nodeMeta(wf, catalog) : undefined;
  if (!nr) return <div class="hint">This step was not part of the run.</div>;
  return (
    <>
      <div style={{ display: 'flex', gap: '10px', alignItems: 'center', marginBottom: '12px' }}>
        {meta && <ActionIcon icon={meta.icon} color={meta.color} />}
        <div style={{ minWidth: 0 }}>
          <div style={{ fontWeight: 600 }}>{meta?.title ?? id}</div>
          <div class="hint mono">{id}</div>
        </div>
      </div>
      <dl class="kv">
        <dt>Status</dt>
        <dd style={{ display: 'flex', gap: '6px', alignItems: 'center' }}>
          <StatusIcon status={nr.status} /> {nr.status}
          {nr.memoized ? ' (reused from an earlier run)' : ''}
        </dd>
        {nodeDuration(nr) && <><dt>Duration</dt><dd>{nodeDuration(nr)}</dd></>}
        {nr.attempts ? <><dt>Attempts</dt><dd>{nr.attempts}</dd></> : null}
        {nr.branch && <><dt>Branch</dt><dd>{nr.branch === 'true' ? 'Yes' : 'No'}</dd></>}
        {nr.wake_at && <><dt>{nr.status === 'waiting' ? 'Gives up' : 'Wakes'}</dt><dd>{new Date(nr.wake_at).toLocaleString()}</dd></>}
      </dl>
      {nr.error && <div class="callout err" style={{ marginTop: '12px' }}><Icon name="alert-circle" size={15} /> <span>{nr.error}</span></div>}
      {nr.input !== undefined && nr.input !== null && (
        <>
          <div class="section-title">Input</div>
          <pre class="json">{JSON.stringify(nr.input, null, 2)}</pre>
        </>
      )}
      {nr.output !== undefined && nr.output !== null && (
        <>
          <div class="section-title">Output</div>
          <pre class="json">{JSON.stringify(nr.output, null, 2)}</pre>
        </>
      )}
    </>
  );
}

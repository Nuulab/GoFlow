import { useEffect, useMemo, useState } from 'preact/hooks';
import { formatDuration } from '../core/conditions';
import type { EditorStore, InsertTarget } from '../core/store';
import { describeCron, incomingVariables } from '../core/validate';
import { TRIGGER_SOURCE, type Catalog, type Issue, type KitAdapter, type Run, type Variable, type WorkflowNode } from '../core/types';
import { nodeDuration, nodeMeta, StatusIcon, triggerMeta } from './common';
import { ConditionEditor, DurationInput, Field, SchemaForm, TemplateInput, useId } from './fields';
import { ActionIcon, Icon } from './icons';

export interface InspectorProps {
  store: EditorStore;
  catalog: Catalog;
  adapter: KitAdapter;
  testRun?: Run | null;
  readonly?: boolean;
  onClose: () => void;
  onInsert: (t: InsertTarget) => void;
  onRunNow?: () => void;
}

const CRON_PRESETS = [
  ['Every 15 min', '*/15 * * * *'],
  ['Hourly', '0 * * * *'],
  ['Daily 9:00', '0 9 * * *'],
  ['Weekdays 9:00', '0 9 * * 1-5'],
  ['Mondays 8:00', '0 8 * * 1'],
];

export function Inspector(p: InspectorProps) {
  const st = p.store.get();
  const sel = st.selection;
  const [tab, setTab] = useState<'config' | 'settings' | 'output'>('config');
  const selKey = sel?.kind === 'node' ? sel.id : sel?.kind ?? '';
  useEffect(() => setTab(p.testRun && sel?.kind === 'node' && p.testRun.nodes[sel.id] && ['completed', 'failed'].includes(p.testRun.nodes[sel.id].status) && tab === 'output' ? 'output' : 'config'), [selKey]);

  const stepLabels = useMemo(() => Object.fromEntries(st.def.nodes.map((n) => [n.id, nodeMeta(n, p.catalog).title])), [st.revision]);

  if (!sel || sel.kind === 'edge') return null;
  if (sel.kind === 'trigger') return <TriggerPanel {...p} stepLabels={stepLabels} />;
  const node = st.def.nodes.find((n) => n.id === sel.id);
  if (!node) return null;
  const meta = nodeMeta(node, p.catalog);
  const issues = st.issues.filter((i) => i.node_id === node.id);
  const vars = st.variables[node.id] ?? [];
  const nr = p.testRun?.nodes[node.id];
  const update = (patch: Partial<WorkflowNode> | ((n: WorkflowNode) => void), key?: string) => p.store.updateNode(node.id, patch, key);
  const hasSettings = node.type === 'action';
  const looseIssues = issues.filter((i) => !i.field || !/^(inputs|condition|match|delay|until|event|timeout|retry|step_timeout|on_error|id)/.test(i.field));
  const settingsErrors = issues.filter((i) => i.severity === 'error' && /^(retry|step_timeout|on_error|id)/.test(i.field ?? '')).length;

  return (
    <aside class="inspector" aria-label={`Edit ${meta.title}`}>
      <span class="grab" aria-hidden="true" />
      <div class="ihead">
        <ActionIcon icon={meta.icon} color={meta.color} />
        <div class="meta">
          <input
            class="name"
            aria-label="Step name"
            value={node.name ?? ''}
            placeholder={meta.kind}
            readOnly={p.readonly}
            onInput={(e) => update({ name: (e.target as HTMLInputElement).value || undefined }, 'name')}
          />
          <div class="kind">
            {meta.kind} · <span class="mono">{node.id}</span>
          </div>
        </div>
        <button class="btn icon ghost" aria-label="Close panel (Esc)" title="Close (Esc)" onClick={p.onClose}>
          <Icon name="x" size={16} />
        </button>
      </div>
      <div class="tabs" role="tablist">
        <button class="tab" role="tab" aria-selected={tab === 'config'} onClick={() => setTab('config')}>
          Configure
          {issues.filter((i) => i.severity === 'error').length - settingsErrors > 0 && <span class="cnt">{issues.filter((i) => i.severity === 'error').length - settingsErrors}</span>}
        </button>
        {hasSettings && (
          <button class="tab" role="tab" aria-selected={tab === 'settings'} onClick={() => setTab('settings')}>
            Settings{settingsErrors > 0 && <span class="cnt">{settingsErrors}</span>}
          </button>
        )}
        {nr && (
          <button class="tab" role="tab" aria-selected={tab === 'output'} onClick={() => setTab('output')}>
            Test result
          </button>
        )}
      </div>
      <div class="ibody" role="tabpanel">
        {tab === 'config' && (
          <fieldset disabled={p.readonly} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
            {looseIssues.map((i, n) => (
              <div key={n} class={`callout ${i.severity === 'error' ? 'err' : 'warn'}`}>
                <Icon name={i.severity === 'error' ? 'alert-circle' : 'alert'} size={15} />
                <span>{i.message}</span>
              </div>
            ))}
            <NodeConfig node={node} {...p} vars={vars} issues={issues} update={update} stepLabels={stepLabels} />
          </fieldset>
        )}
        {tab === 'settings' && <NodeSettings node={node} store={p.store} issues={issues} update={update} readonly={p.readonly} />}
        {tab === 'output' && nr && <NodeOutput nr={nr} />}
      </div>
      {!p.readonly && (
        <div class="ifoot">
          {node.type !== 'condition' && node.type !== 'parallel' && (
            <button class="btn sm" onClick={() => p.store.duplicateNode(node.id)}>
              <Icon name="copy" size={13} /> Duplicate
            </button>
          )}
          <span style={{ flex: 1 }} />
          <button class="btn sm danger" onClick={() => p.store.deleteNode(node.id)} title="Delete step (Del)">
            <Icon name="trash" size={13} /> Delete
          </button>
        </div>
      )}
    </aside>
  );
}

function NodeConfig(p: InspectorProps & { node: WorkflowNode; vars: Variable[]; issues: Issue[]; update: (patch: any, key?: string) => void; stepLabels: Record<string, string> }) {
  const n = p.node;
  const id = useId('n');
  const f = (field: string) => p.issues.filter((i) => i.field === field || i.field?.startsWith(field + '.'));
  switch (n.type) {
    case 'action': {
      const a = p.catalog.actions.find((x) => x.kind === n.action);
      return (
        <>
          {a?.description && <p class="hint" style={{ marginTop: 0, marginBottom: '14px' }}>{a.description}</p>}
          {!a && <div class="callout err">The action “{n.action}” is no longer available. Delete this step or ask your admin.</div>}
          {a && (
            <SchemaForm
              schema={a.input_schema}
              value={n.inputs ?? {}}
              variables={p.vars}
              issues={p.issues}
              stepLabels={p.stepLabels}
              onChange={(k, v) =>
                p.update((node: WorkflowNode) => {
                  node.inputs = { ...(node.inputs ?? {}) };
                  if (v === undefined) delete node.inputs[k];
                  else node.inputs[k] = v;
                }, `inputs.${k}`)
              }
            />
          )}
        </>
      );
    }
    case 'condition':
      return (
        <>
          <p class="hint" style={{ marginTop: 0, marginBottom: '14px' }}>
            Runs the <b style={{ color: 'var(--gf-success-text)' }}>Yes</b> branch when the rules match, otherwise the <b style={{ color: 'var(--gf-danger-text)' }}>No</b> branch. Branches meet again where their paths join.
          </p>
          <ConditionEditor value={n.condition} variables={p.vars} issues={p.issues} field="condition" stepLabels={p.stepLabels} onChange={(c) => p.update({ condition: c }, 'condition')} />
        </>
      );
    case 'parallel': {
      const lanes = p.store.get().def.edges.filter((e) => e.from === n.id).length;
      return (
        <>
          <p class="hint" style={{ marginTop: 0 }}>Every lane starts at the same time. The workflow continues once all lanes finish; if one fails, the others are stopped.</p>
          <div class="callout info">
            <Icon name="parallel" size={15} />
            <span>
              {lanes} lane{lanes === 1 ? '' : 's'}
            </span>
          </div>
          {!p.readonly && (
            <button class="btn" onClick={() => p.onInsert({ kind: 'lane', from: n.id })}>
              <Icon name="plus" size={14} /> Add lane
            </button>
          )}
        </>
      );
    }
    case 'delay': {
      const mode = n.until !== undefined && !n.delay ? 'until' : 'for';
      return (
        <>
          <div class="seg" role="group" aria-label="Delay mode" style={{ marginBottom: '14px' }}>
            <button type="button" aria-pressed={mode === 'for'} onClick={() => p.update((x: WorkflowNode) => { x.delay = x.delay || '1h'; delete x.until; })}>
              Wait for
            </button>
            <button type="button" aria-pressed={mode === 'until'} onClick={() => p.update((x: WorkflowNode) => { delete x.delay; x.until = x.until ?? ''; })}>
              Wait until
            </button>
          </div>
          {mode === 'for' ? (
            <Field label="Duration" id={id} required issues={f('delay')} hint="Delays survive restarts: the run resumes on time even if the server was redeployed.">
              <DurationInput id={id} value={n.delay ?? ''} invalid={f('delay').some((i) => i.severity === 'error')} onChange={(v) => p.update({ delay: v }, 'delay')} />
            </Field>
          ) : (
            <Field label="Until" id={id} required issues={f('until')} hint="An RFC 3339 time such as 2026-01-31T09:00:00Z, or a reference like {{event.data.trial_ends_at}}.">
              <TemplateInput id={id} value={n.until ?? ''} variables={p.vars} stepLabels={p.stepLabels} onChange={(v) => p.update({ until: v }, 'until')} />
            </Field>
          )}
        </>
      );
    }
    case 'wait_for_event': {
      const vars = [...incomingVariables(n.event, p.catalog), ...p.vars];
      return (
        <>
          <Field label="Event" id={id} required issues={f('event')} hint="The run pauses until this event arrives for the same account.">
            <EventInput id={id} value={n.event ?? ''} catalog={p.catalog} onChange={(v) => p.update({ event: v }, 'event')} />
          </Field>
          <Field label="Give up after" id={`${id}t`} required issues={f('timeout')} hint="When the time is up the run continues with received = false.">
            <DurationInput id={`${id}t`} value={n.timeout ?? ''} presets={['1h', '1d', '3d', '7d', '30d']} onChange={(v) => p.update({ timeout: v }, 'timeout')} />
          </Field>
          <div class="section-title">Only match events where</div>
          <ConditionEditor value={n.match} variables={vars} issues={p.issues} field="match" stepLabels={p.stepLabels} emptyLabel="Any event with this name resumes the run. Add a rule such as {{incoming.data.order_id}} equals {{event.data.order_id}}." onChange={(c) => p.update({ match: c.rules.length ? c : undefined }, 'match')} />
        </>
      );
    }
  }
  return <div class="callout err">Unknown step type “{n.type}”.</div>;
}

function EventInput(p: { id?: string; value: string; catalog: Catalog; onChange: (v: string) => void }) {
  const listId = useId('ev');
  const known = p.catalog.events.find((e) => e.name === p.value);
  return (
    <>
      <input id={p.id} class="input mono" list={listId} value={p.value} placeholder="e.g. invoice.paid" onInput={(e) => p.onChange((e.target as HTMLInputElement).value.trim())} />
      <datalist id={listId}>
        {p.catalog.events.map((e) => (
          <option key={e.name} value={e.name}>
            {e.description}
          </option>
        ))}
      </datalist>
      {known?.description && <div class="hint">{known.description}</div>}
      {p.catalog.events.length > 0 && !known && (
        <div class="chips">
          {p.catalog.events.slice(0, 6).map((e) => (
            <button key={e.name} type="button" class="chip" onClick={() => p.onChange(e.name)}>
              {e.name}
            </button>
          ))}
        </div>
      )}
    </>
  );
}

function NodeSettings(p: { node: WorkflowNode; store: EditorStore; issues: Issue[]; update: (patch: any, key?: string) => void; readonly?: boolean }) {
  const n = p.node;
  const [idDraft, setIdDraft] = useState(n.id);
  const [idErr, setIdErr] = useState('');
  useEffect(() => setIdDraft(n.id), [n.id]);
  const f = (field: string) => p.issues.filter((i) => i.field === field || i.field?.startsWith(field + '.'));
  const ids = useId('s');
  return (
    <fieldset disabled={p.readonly} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
      <div class="section-title">Reliability</div>
      <Field label="Attempts" id={`${ids}a`} issues={f('retry.attempts')} hint="Total tries before the step fails (retries back off exponentially).">
        <input id={`${ids}a`} class="input" type="number" min={1} max={20} value={n.retry?.attempts ?? ''} placeholder="3 (default)" onInput={(e) => {
          const v = (e.target as HTMLInputElement).value;
          p.update((x: WorkflowNode) => {
            if (!v) delete x.retry;
            else x.retry = { ...(x.retry ?? {}), attempts: Number(v) };
          }, 'retry');
        }} />
      </Field>
      {n.retry && (
        <Field label="First retry after" id={`${ids}b`} issues={f('retry.backoff')}>
          <DurationInput id={`${ids}b`} value={n.retry.backoff ?? ''} presets={['1s', '10s', '1m', '5m']} onChange={(v) => p.update((x: WorkflowNode) => { x.retry = { ...x.retry!, backoff: v || undefined }; }, 'retry')} />
        </Field>
      )}
      <Field label="Timeout per attempt" id={`${ids}c`} issues={f('step_timeout')} hint="Default 5 minutes.">
        <input id={`${ids}c`} class="input mono" value={n.step_timeout ?? ''} placeholder="5m" onInput={(e) => p.update({ step_timeout: (e.target as HTMLInputElement).value.trim() || undefined }, 'timeout')} />
      </Field>
      <Field label="If it still fails" id={`${ids}d`}>
        <div class="seg" role="group" aria-label="On error">
          <button type="button" aria-pressed={(n.on_error ?? 'fail') === 'fail'} onClick={() => p.update({ on_error: undefined })}>
            Stop the run
          </button>
          <button type="button" aria-pressed={n.on_error === 'continue'} onClick={() => p.update({ on_error: 'continue' })}>
            Continue
          </button>
        </div>
      </Field>
      <div class="section-title">Step</div>
      <Field label="Enabled" id={`${ids}e`} hint="Disabled steps are skipped when the workflow runs.">
        <label class={`switch${!n.disabled ? ' on' : ''}`}>
          <input id={`${ids}e`} type="checkbox" checked={!n.disabled} onChange={(e) => p.update({ disabled: !(e.target as HTMLInputElement).checked || undefined })} />
          <span class="track" />
          {n.disabled ? 'Skipped' : 'Runs'}
        </label>
      </Field>
      <Field label="Step id" id={`${ids}f`} hint="Used in references such as {{steps.<id>.output}}; renaming updates them." issues={idErr ? [{ severity: 'error', code: 'id', message: idErr }] : f('id')}>
        <div class="copyrow">
          <input id={`${ids}f`} class="input mono" value={idDraft} onInput={(e) => setIdDraft((e.target as HTMLInputElement).value)} />
          <button class="btn" disabled={idDraft === n.id} onClick={() => setIdErr(p.store.renameNode(n.id, idDraft) ? '' : 'Use letters, digits, _ or - and a unique id')}>
            Rename
          </button>
        </div>
      </Field>
    </fieldset>
  );
}

function NodeOutput({ nr }: { nr: NonNullable<Run['nodes'][string]> }) {
  return (
    <>
      <dl class="kv" style={{ marginTop: 0 }}>
        <dt>Status</dt>
        <dd style={{ display: 'flex', alignItems: 'center', gap: '6px' }}>
          <StatusIcon status={nr.status} /> {nr.status}
          {nr.memoized ? ' (reused)' : ''}
        </dd>
        {nodeDuration(nr) && (
          <>
            <dt>Duration</dt>
            <dd>{nodeDuration(nr)}</dd>
          </>
        )}
        {nr.attempts ? (
          <>
            <dt>Attempts</dt>
            <dd>{nr.attempts}</dd>
          </>
        ) : null}
        {nr.branch && (
          <>
            <dt>Branch</dt>
            <dd>{nr.branch === 'true' ? 'Yes' : 'No'}</dd>
          </>
        )}
      </dl>
      {nr.error && <div class="callout err" style={{ marginTop: '12px' }}><Icon name="alert-circle" size={15} /> <span>{nr.error}</span></div>}
      {nr.input !== undefined && (
        <>
          <div class="section-title">Input</div>
          <pre class="json">{JSON.stringify(nr.input, null, 2)}</pre>
        </>
      )}
      {nr.output !== undefined && (
        <>
          <div class="section-title">Output</div>
          <pre class="json">{JSON.stringify(nr.output, null, 2)}</pre>
        </>
      )}
    </>
  );
}

function TriggerPanel(p: InspectorProps & { stepLabels: Record<string, string> }) {
  const st = p.store.get();
  const t = st.def.trigger;
  const meta = triggerMeta(st.def);
  const issues = st.issues.filter((i) => i.field?.startsWith('trigger') && !i.node_id);
  const f = (field: string) => issues.filter((i) => i.field === field || i.field?.startsWith(field + '.'));
  const id = useId('t');
  const eventVars = (st.variables[st.def.nodes[0]?.id] ?? []).filter((v) => v.source === 'event');
  const [copied, setCopied] = useState(false);
  const types: [string, string, string][] = [
    ['event', 'Event', 'bolt'],
    ['cron', 'Schedule', 'calendar'],
    ['webhook', 'Webhook', 'webhook'],
    ['manual', 'Manual', 'pointer'],
  ];
  const url = t.webhook_token && p.adapter.webhookUrl ? p.adapter.webhookUrl(t.webhook_token) : '';
  return (
    <aside class="inspector" aria-label="Edit trigger">
      <span class="grab" aria-hidden="true" />
      <div class="ihead">
        <ActionIcon icon={meta.icon} color={meta.color} />
        <div class="meta">
          <div style={{ fontWeight: 600, fontSize: '14px' }}>Trigger</div>
          <div class="kind">What starts this workflow</div>
        </div>
        <button class="btn icon ghost" aria-label="Close panel (Esc)" onClick={p.onClose}>
          <Icon name="x" size={16} />
        </button>
      </div>
      <div class="ibody">
        <fieldset disabled={p.readonly} style={{ border: 0, padding: 0, margin: 0, minWidth: 0 }}>
          <div class="seg" role="group" aria-label="Trigger type" style={{ marginBottom: '16px' }}>
            {types.map(([v, label, icon]) => (
              <button key={v} type="button" aria-pressed={t.type === v} onClick={() => p.store.setTrigger({ type: v })}>
                <Icon name={icon} size={13} /> {label}
              </button>
            ))}
          </div>
          {t.type === 'event' && (
            <>
              <Field label="Event" id={id} required issues={f('trigger.event')} hint="Use a prefix such as billing.* to match several events.">
                <EventInput id={id} value={t.event ?? ''} catalog={p.catalog} onChange={(v) => p.store.setTrigger({ event: v }, 'event')} />
              </Field>
              <div class="section-title">Only when</div>
              <ConditionEditor
                value={t.filter}
                variables={eventVars}
                issues={issues}
                field="trigger.filter"
                emptyLabel="Every matching event starts a run. Add a rule to filter, e.g. {{event.data.plan}} equals pro."
                onChange={(c) => p.store.setTrigger({ filter: c.rules.length ? c : undefined }, 'filter')}
              />
            </>
          )}
          {t.type === 'cron' && (
            <Field label="Schedule" id={id} required issues={f('trigger.cron')} hint={describeCron(t.cron) || 'Cron syntax (minute hour day month weekday) or @every 15m. Times are UTC.'}>
              <input id={id} class="input mono" value={t.cron ?? ''} placeholder="0 9 * * 1-5" onInput={(e) => p.store.setTrigger({ cron: (e.target as HTMLInputElement).value }, 'cron')} />
              <div class="chips">
                {CRON_PRESETS.map(([label, expr]) => (
                  <button key={expr} type="button" class="chip" aria-pressed={t.cron === expr} onClick={() => p.store.setTrigger({ cron: expr })}>
                    {label}
                  </button>
                ))}
              </div>
            </Field>
          )}
          {t.type === 'webhook' && (
            <Field label="Webhook URL" id={id} hint="POST JSON to this URL to start a run; the body becomes {{event.data}}. Keep it secret: anyone with the URL can start the workflow.">
              {url ? (
                <div class="copyrow">
                  <input id={id} class="input" readOnly value={url} onFocus={(e) => (e.target as HTMLInputElement).select()} />
                  <button class="btn" onClick={() => { void navigator.clipboard?.writeText(url); setCopied(true); setTimeout(() => setCopied(false), 1500); }}>
                    <Icon name={copied ? 'check' : 'copy'} size={14} /> {copied ? 'Copied' : 'Copy'}
                  </button>
                </div>
              ) : (
                <div class="callout info">Save the workflow to get its URL.</div>
              )}
            </Field>
          )}
          {t.type === 'manual' && (
            <>
              <div class="callout">This workflow runs when someone starts it from your app or the API, and from the test button.</div>
              {p.onRunNow && st.def.id && (
                <button class="btn" onClick={p.onRunNow}>
                  <Icon name="play" size={13} /> Run now
                </button>
              )}
            </>
          )}
        </fieldset>
      </div>
    </aside>
  );
}

export { formatDuration, TRIGGER_SOURCE };

import { Fragment } from 'preact';
import { useEffect, useMemo, useRef, useState } from 'preact/hooks';
import { isUnary, OPS } from '../core/conditions';
import { parseRefs, refAtCaret } from '../core/templates';
import type { Condition, Issue, JSONSchema, Rule, Variable } from '../core/types';
import { Icon } from './icons';

let uid = 0;
export const useId = (prefix = 'f') => useMemo(() => `gf-${prefix}-${++uid}`, []);

/* ───────────────────── template input with autocomplete ───────────────────── */

export interface TemplateInputProps {
  value: string;
  onChange: (v: string) => void;
  variables: Variable[];
  multiline?: boolean;
  placeholder?: string;
  invalid?: boolean;
  id?: string;
  label?: string;
  describedBy?: string;
  /** Show the chips summarizing references below the input (default true). */
  chips?: boolean;
}

function groupOf(v: Variable, labels: Record<string, string>): string {
  if (v.source === 'event') return 'Event';
  if (v.source === 'incoming') return 'Awaited event';
  if (v.source === 'step') return `Step · ${labels[v.node_id ?? ''] ?? v.node_id}`;
  return 'Run';
}

export function TemplateInput(p: TemplateInputProps & { stepLabels?: Record<string, string> }) {
  const ref = useRef<HTMLTextAreaElement & HTMLInputElement>(null);
  const [open, setOpen] = useState(false);
  const [filter, setFilter] = useState('');
  const [start, setStart] = useState(-1); // index of "{{" being completed, -1 = insert at caret
  const [active, setActive] = useState(0);
  const listId = useId('ac');
  const labels = p.stepLabels ?? {};

  const matches = useMemo(() => {
    const f = filter.trim().toLowerCase();
    const list = p.variables.filter((v) => !f || v.path.toLowerCase().includes(f));
    list.sort((a, b) => Number(b.path.toLowerCase().startsWith(f)) - Number(a.path.toLowerCase().startsWith(f)));
    return list.slice(0, 60);
  }, [p.variables, filter]);

  useEffect(() => setActive(0), [filter, open]);

  const sync = () => {
    const el = ref.current;
    if (!el) return;
    const caret = el.selectionStart ?? el.value.length;
    const r = refAtCaret(el.value, caret);
    if (r) {
      setStart(r.start);
      setFilter(r.partial);
      setOpen(true);
    } else if (start >= 0) {
      setOpen(false);
      setStart(-1);
    }
  };

  const insert = (v: Variable) => {
    const el = ref.current!;
    const caret = el.selectionStart ?? el.value.length;
    const token = `{{${v.path}}}`;
    let next: string;
    let pos: number;
    if (start >= 0) {
      const after = el.value.slice(caret);
      const tail = after.startsWith('}}') ? after.slice(2) : after;
      next = el.value.slice(0, start) + token + tail;
      pos = start + token.length;
    } else {
      next = el.value.slice(0, caret) + token + el.value.slice(el.selectionEnd ?? caret);
      pos = caret + token.length;
    }
    p.onChange(next);
    setOpen(false);
    setStart(-1);
    requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(pos, pos);
    });
  };

  const onKey = (e: KeyboardEvent) => {
    if (!open) {
      if ((e.key === ' ' && e.ctrlKey) || (e.key === '{' && e.altKey)) {
        e.preventDefault();
        setStart(-1);
        setFilter('');
        setOpen(true);
      }
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      setActive((a) => Math.min(matches.length - 1, a + 1));
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      setActive((a) => Math.max(0, a - 1));
    } else if ((e.key === 'Enter' || e.key === 'Tab') && matches[active]) {
      e.preventDefault();
      insert(matches[active]);
    } else if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      setOpen(false);
    }
  };

  const known = useMemo(() => new Map(p.variables.map((v) => [v.path, v])), [p.variables]);
  const refs = parseRefs(p.value);
  let prevGroup = '';
  const Tag = (p.multiline ? 'textarea' : 'input') as any;
  return (
    <div>
      <div class="tpl" data-invalid={p.invalid ? '' : undefined} onFocusOut={(e) => !(e.currentTarget as HTMLElement).contains(e.relatedTarget as Node) && setOpen(false)}>
        <Tag
          ref={ref}
          id={p.id}
          rows={p.multiline ? 3 : undefined}
          value={p.value}
          placeholder={p.placeholder}
          aria-label={p.label}
          aria-invalid={p.invalid}
          aria-describedby={p.describedBy}
          aria-autocomplete="list"
          aria-expanded={open}
          aria-controls={open ? listId : undefined}
          aria-activedescendant={open && matches[active] ? `${listId}-${active}` : undefined}
          role="combobox"
          spellcheck={false}
          onInput={(e: any) => {
            p.onChange(e.target.value);
            queueMicrotask(sync);
          }}
          onKeyDown={onKey}
          onKeyUp={(e: KeyboardEvent) => (e.key === 'ArrowLeft' || e.key === 'ArrowRight') && sync()}
          onClick={sync}
        />
        <button
          type="button"
          class="varbtn"
          tabIndex={-1}
          title="Insert a variable (Ctrl+Space)"
          aria-label="Insert a variable"
          onMouseDown={(e) => e.preventDefault()}
          onClick={() => {
            setStart(-1);
            setFilter('');
            setOpen((o) => !o);
            ref.current?.focus();
          }}
        >
          {'{ }'}
        </button>
        {open && (
          <div class="pop" role="listbox" id={listId} aria-label="Variables" onMouseDown={(e) => e.preventDefault()}>
            {matches.map((v, i) => {
              const g = groupOf(v, labels);
              const head = g !== prevGroup ? <div class="grp">{g}</div> : null;
              prevGroup = g;
              const f = filter.trim();
              const at = f ? v.path.toLowerCase().indexOf(f.toLowerCase()) : -1;
              return (
                <Fragment key={v.path}>
                  {head}
                  <button id={`${listId}-${i}`} class="opt" role="option" aria-selected={i === active} onMouseEnter={() => setActive(i)} onClick={() => insert(v)} title={v.description}>
                    <span class="path">
                      {at >= 0 ? (
                        <>
                          {v.path.slice(0, at)}
                          <b>{v.path.slice(at, at + f.length)}</b>
                          {v.path.slice(at + f.length)}
                        </>
                      ) : (
                        v.path
                      )}
                    </span>
                    {v.conditional && <span class="maybe">may be empty</span>}
                    <span class="ty">{v.type}</span>
                  </button>
                </Fragment>
              );
            })}
            {!matches.length && <div class="empty">No variables match “{filter}”. Earlier steps' outputs appear here.</div>}
          </div>
        )}
      </div>
      {p.chips !== false && refs.length > 0 && (
        <div class="tokens" aria-hidden="true">
          {refs.map((r, i) => {
            const v = known.get(r.raw.trim());
            const prefixKnown = !v && p.variables.some((x) => x.path.startsWith(r.raw.trim() + '.') || r.raw.trim().startsWith(x.path + '.') || r.raw.trim().startsWith(x.path + '['));
            const cls = v ? (v.conditional ? 'cond' : '') : prefixKnown ? '' : 'bad';
            return (
              <span key={i} class={`token ${cls}`} title={v?.description ?? (cls === 'bad' ? 'Unknown reference' : '')}>
                {r.raw}
                {v?.type ? <span style={{ opacity: 0.7 }}>· {v.type}</span> : null}
              </span>
            );
          })}
        </div>
      )}
    </div>
  );
}

/* ───────────────────── field wrapper with inline issues ───────────────────── */

export function Field(props: { label: string; id?: string; required?: boolean; type?: string; hint?: string; issues?: Issue[]; children: any }) {
  const hintId = useId('h');
  return (
    <div class="field">
      <label for={props.id} class="field-label">
        {props.label}
        {props.required && <span class="req" aria-label="required">*</span>}
        {props.type && <span class="type">{props.type}</span>}
      </label>
      {props.children}
      {props.hint && (
        <div class="hint" id={hintId}>
          {props.hint}
        </div>
      )}
      {props.issues?.map((i, n) => (
        <div key={n} class={i.severity === 'error' ? 'ferr' : 'fwarn'} role={i.severity === 'error' ? 'alert' : undefined}>
          <Icon name={i.severity === 'error' ? 'alert-circle' : 'alert'} size={14} />
          <span>{i.message}</span>
        </div>
      ))}
    </div>
  );
}

/* ───────────────────── JSON-Schema form ───────────────────── */

export interface SchemaFormProps {
  schema: JSONSchema | undefined;
  value: Record<string, unknown>;
  onChange: (key: string, v: unknown) => void;
  variables: Variable[];
  issues: Issue[];
  stepLabels?: Record<string, string>;
  prefix?: string;
}

const isNumberText = (s: string) => /^-?\d+(\.\d+)?$/.test(s.trim());

export function SchemaForm(p: SchemaFormProps) {
  const props = (p.schema?.properties ?? {}) as Record<string, JSONSchema>;
  const required = new Set<string>(Array.isArray(p.schema?.required) ? p.schema!.required : []);
  const keys = Object.keys(props);
  if (!keys.length) return <div class="callout">This action has no inputs.</div>;
  const prefix = p.prefix ?? 'inputs';
  return (
    <>
      {keys.map((k) => (
        <SchemaField key={k} name={k} schema={props[k]} required={required.has(k)} value={p.value[k]} onChange={(v) => p.onChange(k, v)} variables={p.variables} issues={p.issues.filter((i) => i.field === `${prefix}.${k}` || i.field?.startsWith(`${prefix}.${k}.`) || i.field?.startsWith(`${prefix}.${k}[`))} stepLabels={p.stepLabels} />
      ))}
    </>
  );
}

function SchemaField(p: { name: string; schema: JSONSchema; required: boolean; value: unknown; onChange: (v: unknown) => void; variables: Variable[]; issues: Issue[]; stepLabels?: Record<string, string> }) {
  const id = useId('in');
  const s = p.schema;
  const type = Array.isArray(s.type) ? s.type[0] : s.type;
  const label = s.title || p.name;
  const invalid = p.issues.some((i) => i.severity === 'error');
  const typeLabel = type === 'array' && s.items?.type ? `${s.items.type}[]` : type;
  const str = (v: unknown) => (v === undefined || v === null ? '' : typeof v === 'string' ? v : JSON.stringify(v));
  const [variableMode, setVariableMode] = useState(typeof p.value === 'string' && p.value.includes('{{'));
  const [jsonText, setJsonText] = useState(str(p.value));
  const [jsonErr, setJsonErr] = useState('');

  let control;
  if (Array.isArray(s.enum) && !variableMode) {
    control = (
      <select
        id={id}
        class="select"
        aria-invalid={invalid}
        value={str(p.value)}
        onChange={(e) => {
          const v = (e.target as HTMLSelectElement).value;
          if (v === '__var') {
            setVariableMode(true);
            return;
          }
          const opt = s.enum.find((x: unknown) => str(x) === v);
          p.onChange(v === '' ? undefined : opt);
        }}
      >
        <option value="">{p.required ? 'Choose…' : '—'}</option>
        {s.enum.map((o: unknown) => (
          <option key={str(o)} value={str(o)}>
            {str(o)}
          </option>
        ))}
        <option value="__var">Use a variable…</option>
      </select>
    );
  } else if (type === 'boolean') {
    control = (
      <label class={`switch${p.value === true ? ' on' : ''}`}>
        <input id={id} type="checkbox" checked={p.value === true} onChange={(e) => p.onChange((e.target as HTMLInputElement).checked)} />
        <span class="track" />
        {p.value === true ? 'Yes' : 'No'}
      </label>
    );
  } else if (type === 'object' || type === 'array') {
    control = (
      <textarea
        id={id}
        class="textarea mono"
        rows={4}
        aria-invalid={invalid || !!jsonErr}
        value={jsonText}
        spellcheck={false}
        placeholder={type === 'array' ? '["a", "b"]' : '{ "key": "value" }'}
        onInput={(e) => setJsonText((e.target as HTMLTextAreaElement).value)}
        onBlur={() => {
          if (!jsonText.trim()) {
            setJsonErr('');
            return p.onChange(undefined);
          }
          try {
            p.onChange(JSON.parse(jsonText));
            setJsonErr('');
          } catch {
            if (jsonText.includes('{{')) {
              p.onChange(jsonText);
              setJsonErr('');
            } else setJsonErr('Not valid JSON');
          }
        }}
      />
    );
  } else if (s['x-widget'] === 'secret' || s.format === 'password') {
    control = <input id={id} class="input" type="password" autocomplete="off" aria-invalid={invalid} value={str(p.value)} onInput={(e) => p.onChange((e.target as HTMLInputElement).value)} />;
  } else {
    const numeric = type === 'number' || type === 'integer';
    control = (
      <TemplateInput
        id={id}
        value={str(p.value)}
        invalid={invalid}
        multiline={s['x-widget'] === 'textarea' || s['x-widget'] === 'code'}
        placeholder={s['x-placeholder'] ?? (numeric ? '0 or {{…}}' : s.format === 'email' ? 'name@example.com or {{…}}' : '')}
        variables={p.variables}
        stepLabels={p.stepLabels}
        onChange={(v) => {
          if (numeric && isNumberText(v)) p.onChange(Number(v));
          else p.onChange(v === '' ? undefined : v);
        }}
      />
    );
  }
  return (
    <Field label={label} id={id} required={p.required} type={typeLabel} hint={s.description} issues={jsonErr ? [...p.issues, { severity: 'error', code: 'json', message: jsonErr }] : p.issues}>
      {control}
      {Array.isArray(s.enum) && variableMode && (
        <button class="btn sm ghost" style={{ justifySelf: 'start' }} onClick={() => { setVariableMode(false); p.onChange(undefined); }}>
          Choose from the list instead
        </button>
      )}
    </Field>
  );
}

/* ───────────────────── duration ───────────────────── */

export function DurationInput(p: { value: string; onChange: (v: string) => void; presets?: string[]; id?: string; invalid?: boolean }) {
  const presets = p.presets ?? ['5m', '1h', '1d', '3d', '1w'];
  return (
    <div style={{ display: 'grid', gap: '8px' }}>
      <input id={p.id} class="input mono" value={p.value} aria-invalid={p.invalid} placeholder="e.g. 30m, 2h, 3d" onInput={(e) => p.onChange((e.target as HTMLInputElement).value.trim())} />
      <div class="chips" role="group" aria-label="Quick durations">
        {presets.map((d) => (
          <button key={d} type="button" class="chip" aria-pressed={p.value === d} onClick={() => p.onChange(d)}>
            {d}
          </button>
        ))}
      </div>
    </div>
  );
}

/* ───────────────────── condition builder ───────────────────── */

export function ConditionEditor(p: { value: Condition | undefined; onChange: (c: Condition) => void; variables: Variable[]; issues: Issue[]; field: string; stepLabels?: Record<string, string>; emptyLabel?: string }) {
  const c: Condition = p.value ?? { match: 'all', rules: [] };
  const set = (rules: Rule[], match = c.match ?? 'all') => p.onChange({ match, rules });
  const update = (i: number, patch: Partial<Rule>) => set(c.rules.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const fieldIssues = (i: number, part: string) => p.issues.filter((x) => x.field === `${p.field}.rules[${i}].${part}`);
  return (
    <div class="rules">
      {c.rules.length > 1 && (
        <div class="seg" role="group" aria-label="Combine rules">
          <button type="button" aria-pressed={(c.match ?? 'all') === 'all'} onClick={() => set(c.rules, 'all')}>
            All rules match
          </button>
          <button type="button" aria-pressed={c.match === 'any'} onClick={() => set(c.rules, 'any')}>
            Any rule matches
          </button>
        </div>
      )}
      {c.rules.map((r, i) => (
        <Fragment key={i}>
          {i > 0 && <span class="rule-join">{c.match === 'any' ? 'or' : 'and'}</span>}
          <div class="rule">
            <button class="btn sm icon ghost rm" aria-label={`Remove rule ${i + 1}`} onClick={() => set(c.rules.filter((_, j) => j !== i))}>
              <Icon name="x" size={13} />
            </button>
            <TemplateInput label={`Rule ${i + 1} value`} value={r.left} placeholder="{{event.data.plan}}" variables={p.variables} stepLabels={p.stepLabels} invalid={fieldIssues(i, 'left').some((x) => x.severity === 'error')} onChange={(v) => update(i, { left: v })} chips={false} />
            <select class="select" aria-label={`Rule ${i + 1} operator`} value={r.op} onChange={(e) => update(i, { op: (e.target as HTMLSelectElement).value })}>
              {OPS.map((o) => (
                <option key={o.op} value={o.op}>
                  {o.label}
                </option>
              ))}
            </select>
            {!isUnary(r.op) && (
              <TemplateInput
                label={`Rule ${i + 1} comparison`}
                value={r.right === undefined || r.right === null ? '' : typeof r.right === 'string' ? r.right : JSON.stringify(r.right)}
                placeholder={r.op === 'in' || r.op === 'not_in' ? '["pro", "team"]' : 'value or {{…}}'}
                variables={p.variables}
                stepLabels={p.stepLabels}
                invalid={fieldIssues(i, 'right').some((x) => x.severity === 'error')}
                chips={false}
                onChange={(v) => {
                  let right: unknown = v;
                  if (/^-?\d+(\.\d+)?$/.test(v.trim())) right = Number(v);
                  else if (v === 'true' || v === 'false') right = v === 'true';
                  else if (/^\s*\[.*\]\s*$/.test(v)) {
                    try {
                      right = JSON.parse(v);
                    } catch {
                      /* keep text */
                    }
                  }
                  update(i, { right });
                }}
              />
            )}
            {[...fieldIssues(i, 'left'), ...fieldIssues(i, 'op'), ...fieldIssues(i, 'right')].map((x, n) => (
              <div key={n} class={x.severity === 'error' ? 'ferr' : 'fwarn'}>
                <Icon name={x.severity === 'error' ? 'alert-circle' : 'alert'} size={14} />
                <span>{x.message}</span>
              </div>
            ))}
          </div>
        </Fragment>
      ))}
      {!c.rules.length && p.emptyLabel && <div class="hint">{p.emptyLabel}</div>}
      <button class="btn sm" style={{ justifySelf: 'start' }} onClick={() => set([...c.rules, { left: '', op: 'eq', right: '' }])}>
        <Icon name="plus" size={13} /> Add rule
      </button>
    </div>
  );
}

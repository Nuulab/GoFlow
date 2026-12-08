import { isUnary, OPS, parseDuration } from './conditions';
import { Graph, guaranteed, PlanError } from './graph';
import { requiredKeys, schemaAt, schemaTypeName, schemaTypes, typeAllowed, validateValue } from './schema';
import { containsRef, parseRefs, REF_ROOTS, singleRef, splitPath, type Ref } from './templates';
import { TRIGGER_SOURCE, type Action, type Catalog, type Condition, type Definition, type Issue, type JSONSchema, type Variable, type WorkflowNode } from './types';

/**
 * Client-side mirror of pkg/workflowkit Validate: same codes, messages and
 * locations, so the editor shows issues instantly while typing. The server
 * remains the authority.
 */

const MAX_NODES = 200;
const MAX_DELAY = 366 * 86400000;
const NODE_ID = /^[A-Za-z0-9_-]{1,64}$/;

const cap = (s: string) => (s ? s[0].toUpperCase() + s.slice(1) : s);
const label = (n: WorkflowNode) => n.name || n.id;

export function hasErrors(issues: Issue[]): boolean {
  return issues.some((i) => i.severity === 'error');
}

export function nodeOutputSchema(n: WorkflowNode, catalog: Catalog): JSONSchema | undefined {
  switch (n.type) {
    case 'action':
      return catalog.actions.find((a) => a.kind === n.action)?.output_schema;
    case 'condition':
      return { type: 'object', properties: { result: { type: 'boolean', description: 'Which branch ran' } } };
    case 'delay':
      return { type: 'object', properties: { slept_until: { type: 'string', format: 'date-time' } } };
    case 'wait_for_event': {
      const data = catalog.events.find((e) => e.name === n.event)?.schema ?? { type: 'object' };
      return {
        type: 'object',
        properties: {
          received: { type: 'boolean', description: 'False when the wait timed out' },
          event: { type: 'object', properties: { id: { type: 'string' }, name: { type: 'string' }, data, ts: { type: 'string' } } },
        },
      };
    }
  }
  return undefined;
}

export function validate(def: Definition, catalog: Catalog): Issue[] {
  const issues: Issue[] = [];
  const err = (code: string, node_id: string | undefined, field: string | undefined, message: string) =>
    issues.push({ severity: 'error', code, node_id: node_id || undefined, field: field || undefined, message });
  const warn = (code: string, node_id: string | undefined, field: string | undefined, message: string) =>
    issues.push({ severity: 'warning', code, node_id: node_id || undefined, field: field || undefined, message });

  if (!def.name?.trim()) err('name_required', '', 'name', 'Give the workflow a name');
  if (def.nodes.length > MAX_NODES) err('too_many_nodes', '', 'nodes', `A workflow can have at most ${MAX_NODES} steps`);

  const eventType = def.trigger.type === 'event' ? catalog.events.find((e) => e.name === def.trigger.event) : undefined;
  const t = def.trigger;
  switch (t.type) {
    case 'event':
      if (!t.event?.trim()) err('trigger_event_required', '', 'trigger.event', 'Choose the event that starts this workflow');
      break;
    case 'cron':
      if (!t.cron?.trim()) err('trigger_cron_required', '', 'trigger.cron', 'Enter a schedule');
      else if (!validCron(t.cron)) err('trigger_cron_invalid', '', 'trigger.cron', 'Invalid schedule');
      break;
    case 'webhook':
    case 'manual':
      break;
    case '':
    case undefined:
      err('trigger_required', '', 'trigger.type', 'Choose a trigger');
      break;
    default:
      err('trigger_unknown', '', 'trigger.type', `Unknown trigger type "${t.type}"`);
  }

  const seen = new Set<string>();
  def.nodes.forEach((n, i) => {
    if (!n.id) return err('node_id_required', '', `nodes[${i}].id`, `Step ${i + 1} has no id`);
    if (!NODE_ID.test(n.id)) err('node_id_invalid', n.id, 'id', `Step id "${n.id}" may only contain letters, digits, '_' and '-'`);
    else if (seen.has(n.id)) return err('node_id_duplicate', n.id, 'id', `Two steps share the id "${n.id}"`);
    seen.add(n.id);
  });

  const g = new Graph(def);
  let structural = false;
  const counts = new Map<string, number>();
  def.edges.forEach((e, i) => {
    const field = `edges[${i}]`;
    const push = (code: string, message: string, node_id?: string) => {
      issues.push({ severity: 'error', code, edge_id: e.id, node_id, field, message });
      structural = true;
    };
    if (e.from !== TRIGGER_SOURCE && !g.nodes.has(e.from)) return push('edge_unknown_node', `Connection starts at unknown step "${e.from}"`);
    if (!g.nodes.has(e.to)) return push('edge_unknown_node', `Connection ends at unknown step "${e.to}"`);
    if (e.from === e.to) return push('cycle', "A step can't connect to itself", e.from);
    const kind = g.nodes.get(e.from)?.type ?? '';
    if (kind === 'condition') {
      if (e.handle !== 'true' && e.handle !== 'false') push('edge_handle_invalid', 'Connections from a condition must be its "true" or "false" branch', e.from);
    } else if (kind !== 'parallel' && e.handle) {
      push('edge_handle_invalid', `Unexpected branch "${e.handle}" on this connection`, e.from);
    }
    if (kind !== 'parallel') {
      const key = `${e.from}\u0000${e.handle ?? ''}`;
      counts.set(key, (counts.get(key) ?? 0) + 1);
      if (counts.get(key) === 2) {
        const what = e.from === TRIGGER_SOURCE ? 'trigger' : 'step';
        push(
          'multiple_next',
          kind === 'condition'
            ? `The "${e.handle}" branch has more than one next step; add a parallel step to run steps side by side`
            : `This ${what} has more than one next step; use a parallel step to run steps side by side`,
          e.from === TRIGGER_SOURCE ? undefined : e.from,
        );
      }
    }
  });

  const cyc = g.cycle();
  if (cyc) {
    structural = true;
    const ids = cyc.map((e) => e.from);
    for (const e of cyc) {
      issues.push({ severity: 'error', code: 'cycle', node_id: e.from, edge_id: e.id, message: `Steps form a loop (${ids.join(' → ')} → ${ids[0]}); workflows must flow in one direction` });
    }
  }
  const reach = g.reachable();
  if (def.nodes.length > 0 && !g.firstTarget(TRIGGER_SOURCE)) err('no_start', '', 'trigger', 'Connect the trigger to the first step');
  for (const id of g.sortedIds()) if (!reach.has(id)) warn('unreachable', id, '', 'This step is not connected to the trigger and will never run');
  if (def.nodes.length === 0) warn('empty', '', 'nodes', 'Add a step to the workflow');

  let guarantee: Map<string, Set<string>> | undefined;
  if (!structural) {
    try {
      guarantee = guaranteed(g.plan());
    } catch (e) {
      if (e instanceof PlanError) err(e.code, e.nodeId, '', e.message);
      else throw e;
    }
  }

  const ancestorsCache = new Map<string, Set<string>>();
  const ancestors = (id: string) => {
    if (!ancestorsCache.has(id)) ancestorsCache.set(id, g.ancestors(id));
    return ancestorsCache.get(id)!;
  };

  const checkRef = (ref: Ref, n: WorkflowNode | undefined, field: string, allowIncoming: boolean) => {
    const nodeId = n?.id;
    if (!ref.path.length) return err('ref_invalid', nodeId, field, 'Empty reference {{}}');
    const root = ref.path[0];
    switch (root) {
      case 'event':
        if (ref.path.length > 2 && ref.path[1] === 'data') {
          if (eventType?.schema && !schemaAt(eventType.schema, ref.path.slice(2))) warn('ref_unknown_field', nodeId, field, `${eventType.name} doesn't describe {{${ref.raw}}}`);
        } else if (ref.path.length === 2 && !['id', 'name', 'data', 'ts'].includes(ref.path[1])) {
          err('ref_invalid', nodeId, field, `{{${ref.raw}}}: events have id, name, data and ts`);
        }
        return;
      case 'steps': {
        if (ref.path.length < 2) return err('ref_invalid', nodeId, field, `{{${ref.raw}}}: name a step, e.g. {{steps.<id>.output}}`);
        const target = ref.path[1];
        const src = g.nodes.get(target);
        if (!src) return err('ref_unknown_step', nodeId, field, `{{${ref.raw}}} refers to a step that doesn't exist`);
        if (ref.path.length >= 3 && ref.path[2] !== 'output') return err('ref_invalid', nodeId, field, `{{${ref.raw}}}: use steps.${target}.output`);
        if (n) {
          if (target === n.id) return err('ref_self', nodeId, field, `{{${ref.raw}}}: a step can't use its own output`);
          if (!ancestors(n.id).has(target)) return err('ref_not_before', nodeId, field, `{{${ref.raw}}}: "${label(src)}" doesn't run before this step`);
          const gs = guarantee?.get(n.id);
          if (gs && !gs.has(target)) warn('ref_conditional', nodeId, field, `{{${ref.raw}}}: "${label(src)}" only runs on some paths; the value may be empty`);
        }
        if (ref.path.length > 3) {
          const out = nodeOutputSchema(src, catalog);
          if (out && !schemaAt(out, ref.path.slice(3))) warn('ref_unknown_field', nodeId, field, `{{${ref.raw}}}: "${label(src)}" has no output field "${ref.path.slice(3).join('.')}"`);
        }
        return;
      }
      case 'run':
      case 'workflow':
      case 'tenant':
        return;
      case 'incoming':
        if (!allowIncoming) err('ref_invalid', nodeId, field, `{{${ref.raw}}}: incoming is only available when matching an awaited event`);
        return;
      default:
        err('ref_invalid', nodeId, field, `{{${ref.raw}}}: unknown reference; start with event, steps, run, workflow or tenant`);
    }
  };

  const checkRefsIn = (v: unknown, n: WorkflowNode | undefined, field: string, allowIncoming = false) => {
    if (typeof v === 'string') for (const r of parseRefs(v)) checkRef(r, n, field, allowIncoming);
    else if (Array.isArray(v)) v.forEach((x, i) => checkRefsIn(x, n, `${field}[${i}]`, allowIncoming));
    else if (v && typeof v === 'object') for (const [k, x] of Object.entries(v)) checkRefsIn(x, n, `${field}.${k}`, allowIncoming);
  };

  const refType = (ref: Ref): string | undefined => {
    if (ref.path[0] === 'event') {
      if (ref.path.length >= 3 && ref.path[1] === 'data' && eventType?.schema) {
        const s = schemaAt(eventType.schema, ref.path.slice(2));
        if (s) return schemaTypeName(s);
      }
      if (ref.path.length === 2 && ref.path[1] !== 'data') return 'string';
    }
    if (ref.path[0] === 'steps' && ref.path.length >= 4) {
      const src = g.nodes.get(ref.path[1]);
      const out = src && nodeOutputSchema(src, catalog);
      const s = out && schemaAt(out, ref.path.slice(3));
      if (s) return schemaTypeName(s);
    }
    return undefined;
  };

  const checkCondition = (c: Condition | undefined, n: WorkflowNode | undefined, field: string, allowIncoming: boolean) => {
    if (!c) return;
    const nodeId = n?.id;
    if (c.match && c.match !== 'all' && c.match !== 'any') err('condition_invalid', nodeId, `${field}.match`, 'Match must be "all" or "any"');
    (c.rules ?? []).forEach((r, i) => {
      const f = `${field}.rules[${i}]`;
      if (!OPS.some((o) => o.op === r.op)) err('condition_invalid', nodeId, `${f}.op`, `Unknown operator "${r.op}"`);
      if (!r.left?.trim()) err('condition_invalid', nodeId, `${f}.left`, 'Choose a value to compare');
      if (!isUnary(r.op) && (r.right === undefined || r.right === null)) err('condition_invalid', nodeId, `${f}.right`, 'Enter a value to compare with');
      if (r.op === 'matches' && typeof r.right === 'string' && !containsRef(r.right)) {
        try {
          new RegExp(r.right);
        } catch (e) {
          err('condition_invalid', nodeId, `${f}.right`, `Bad regular expression`);
        }
      }
      let left = r.left ?? '';
      if (!left.includes('{{')) {
        const p = splitPath(left);
        if (p.length && (REF_ROOTS as readonly string[]).includes(p[0])) left = `{{${left}}}`;
      }
      checkRefsIn(left, n, `${f}.left`, allowIncoming);
      checkRefsIn(r.right, n, `${f}.right`, allowIncoming);
    });
  };

  if (t.type === 'event') checkCondition(t.filter, undefined, 'trigger.filter', false);

  const checkInputs = (n: WorkflowNode, a: Action) => {
    const schema = a.input_schema ?? { type: 'object', properties: {} };
    const props = (schema.properties ?? {}) as Record<string, JSONSchema>;
    const required = new Set(requiredKeys(schema));
    const inputs = n.inputs ?? {};
    for (const k of Object.keys(props).sort()) {
      const ps = props[k];
      const field = `inputs.${k}`;
      const val = inputs[k];
      if (val === undefined || val === null || val === '') {
        if (required.has(k)) err('input_required', n.id, field, `${ps.title || k} is required`);
        continue;
      }
      if (!containsRef(val)) {
        for (const e of validateValue(ps, val)) err('input_invalid', n.id, e.path ? `${field}.${e.path}` : field, cap(e.message));
        continue;
      }
      checkRefsIn(val, n, field);
      if (typeof val === 'string') {
        const want = schemaTypes(ps);
        const single = singleRef(val);
        if (single) {
          const got = refType(single);
          const base = got?.endsWith('[]') ? 'array' : got;
          if (got && got !== 'any' && want.length && !typeAllowed(want, base!)) warn('input_type_mismatch', n.id, field, `Expects ${want.join(' or ')} but {{${single.raw}}} is ${got}`);
        } else if (want.length && !typeAllowed(want, 'string')) {
          err('input_invalid', n.id, field, `Expects ${want.join(' or ')}; text mixed with references is always text`);
        }
      }
    }
    if (schema.additionalProperties === false) {
      for (const k of Object.keys(inputs)) if (!props[k]) err('input_unknown', n.id, `inputs.${k}`, `"${k}" is not an input of ${a.name}`);
    }
  };

  for (const n of def.nodes) {
    if (!n.id) continue;
    switch (n.type) {
      case 'action': {
        if (!n.action) {
          err('action_required', n.id, 'action', 'Choose an action');
          break;
        }
        const a = catalog.actions.find((x) => x.kind === n.action);
        if (!a) {
          err('action_unknown', n.id, 'action', `Action "${n.action}" is not available`);
          break;
        }
        if (n.retry) {
          if (!(n.retry.attempts >= 1 && n.retry.attempts <= 20)) err('retry_invalid', n.id, 'retry.attempts', 'Attempts must be between 1 and 20');
          if (n.retry.backoff && parseDuration(n.retry.backoff) === undefined) err('retry_invalid', n.id, 'retry.backoff', `invalid duration "${n.retry.backoff}" (use e.g. 30s, 15m, 2h, 3d)`);
        }
        if (n.step_timeout && parseDuration(n.step_timeout) === undefined) err('timeout_invalid', n.id, 'step_timeout', `invalid duration "${n.step_timeout}" (use e.g. 30s, 15m, 2h, 3d)`);
        checkInputs(n, a);
        break;
      }
      case 'condition':
        if (!n.condition?.rules?.length) err('condition_required', n.id, 'condition', 'Add at least one rule');
        checkCondition(n.condition, n, 'condition', false);
        if (reach.has(n.id) && !g.target(n.id, 'true') && !g.target(n.id, 'false')) warn('condition_no_branches', n.id, '', 'Neither branch has a next step');
        break;
      case 'parallel':
        if (g.outEdges(n.id).length < 2) warn('parallel_lanes', n.id, '', 'A parallel step needs at least two lanes to be useful');
        break;
      case 'delay':
        if (!n.delay && !n.until) err('delay_required', n.id, 'delay', 'Enter how long to wait');
        else if (n.delay) {
          const d = parseDuration(n.delay);
          if (d === undefined) err('delay_invalid', n.id, 'delay', `invalid duration "${n.delay}" (use e.g. 30s, 15m, 2h, 3d)`);
          else if (d > MAX_DELAY) err('delay_too_long', n.id, 'delay', 'Delays can be at most 366 days');
        } else if (n.until) {
          if (!parseRefs(n.until).length && Number.isNaN(Date.parse(n.until))) err('until_invalid', n.id, 'until', 'Enter an RFC 3339 time (2026-01-02T15:04:05Z) or a reference');
          checkRefsIn(n.until, n, 'until');
        }
        break;
      case 'wait_for_event': {
        if (!n.event?.trim()) err('wait_event_required', n.id, 'event', 'Choose the event to wait for');
        if (!n.timeout) err('wait_timeout_required', n.id, 'timeout', 'Enter how long to wait at most');
        else {
          const d = parseDuration(n.timeout);
          if (d === undefined) err('wait_timeout_invalid', n.id, 'timeout', `invalid duration "${n.timeout}" (use e.g. 30s, 15m, 2h, 3d)`);
          else if (d > MAX_DELAY) err('wait_timeout_invalid', n.id, 'timeout', 'Waits can last at most 366 days');
        }
        checkCondition(n.match, n, 'match', true);
        break;
      }
      case '':
      case undefined:
        err('node_type_required', n.id, 'type', 'Step has no type');
        break;
      default:
        err('node_type_unknown', n.id, 'type', `Unknown step type "${n.type}"`);
    }
    if (n.on_error && n.on_error !== 'fail' && n.on_error !== 'continue') err('on_error_invalid', n.id, 'on_error', 'on_error must be "fail" or "continue"');
  }
  return issues.sort((a, b) => (a.severity === b.severity ? 0 : a.severity === 'error' ? -1 : 1));
}

/** Template variables available at each node (mirror of workflowkit.Variables). */
export function variables(def: Definition, catalog: Catalog): Record<string, Variable[]> {
  const g = new Graph(def);
  let guarantee: Map<string, Set<string>> | undefined;
  if (!g.cycle()) {
    try {
      guarantee = guaranteed(g.plan());
    } catch {
      /* tangled: treat every step as conditional */
    }
  }
  const base: Variable[] = [
    { path: 'event.name', type: 'string', source: 'event', description: 'Event name' },
    { path: 'event.id', type: 'string', source: 'event' },
    { path: 'event.ts', type: 'string', source: 'event', description: 'When the event happened' },
  ];
  const et = def.trigger.type === 'event' ? catalog.events.find((e) => e.name === def.trigger.event) : undefined;
  if (et?.schema) {
    const flat = flattenSchema('event.data', et.schema, 'event');
    flat[0].description = 'Event payload';
    base.push(...flat);
  } else {
    base.push({ path: 'event.data', type: 'object', source: 'event', description: 'Event payload' });
  }
  base.push(
    { path: 'run.id', type: 'string', source: 'run' },
    { path: 'run.started_at', type: 'string', source: 'run' },
    { path: 'workflow.id', type: 'string', source: 'run' },
    { path: 'workflow.name', type: 'string', source: 'run' },
    { path: 'tenant.id', type: 'string', source: 'run' },
  );
  const out: Record<string, Variable[]> = {};
  for (const id of g.sortedIds()) {
    const vars = [...base];
    const anc = g.ancestors(id);
    for (const aid of g.sortedIds()) {
      if (!anc.has(aid)) continue;
      const src = g.nodes.get(aid)!;
      const gs = guarantee?.get(id);
      const conditional = gs ? !gs.has(aid) : true;
      const prefix = `steps.${aid}.output`;
      const s = nodeOutputSchema(src, catalog);
      if (s) {
        const flat = flattenSchema(prefix, s, 'step', aid, conditional);
        flat[0].description = `Output of ${label(src)}`;
        vars.push(...flat);
      } else if (src.type !== 'parallel') {
        vars.push({ path: prefix, type: 'any', source: 'step', node_id: aid, conditional, description: `Output of ${label(src)}` });
      }
    }
    out[id] = vars;
  }
  return out;
}

export function flattenSchema(path: string, s: JSONSchema, source: string, nodeId?: string, conditional = false, depth = 0): Variable[] {
  const vars: Variable[] = [{ path, type: schemaTypeName(s), description: s.description ?? s.title, source, node_id: nodeId, conditional }];
  if (depth >= 4 || !s.properties) return vars;
  for (const k of Object.keys(s.properties).sort()) vars.push(...flattenSchema(`${path}.${k}`, s.properties[k], source, nodeId, conditional, depth + 1));
  return vars;
}

/** Variables for the awaited event inside a wait node's match ({{incoming...}}). */
export function incomingVariables(eventName: string | undefined, catalog: Catalog): Variable[] {
  const et = catalog.events.find((e) => e.name === eventName);
  const vars: Variable[] = [{ path: 'incoming.name', type: 'string', source: 'incoming' }];
  if (et?.schema) vars.push(...flattenSchema('incoming.data', et.schema, 'incoming'));
  else vars.push({ path: 'incoming.data', type: 'object', source: 'incoming' });
  return vars;
}

/** Light cron check: 5 fields or @every/@hourly/... (the server has the full parser). */
export function validCron(expr: string): boolean {
  const e = expr.trim();
  if (/^@(hourly|daily|weekly|monthly|yearly|annually|midnight)$/.test(e)) return true;
  if (e.startsWith('@every ')) return parseDuration(e.slice(7)) !== undefined;
  const parts = e.split(/\s+/);
  if (parts.length !== 5) return false;
  const ranges = [[0, 59], [0, 23], [1, 31], [1, 12], [0, 7]];
  return parts.every((p, i) =>
    p.split(',').every((seg) => {
      const m = /^(\*|(\d+)(?:-(\d+))?|[a-z]{3}(?:-[a-z]{3})?)(?:\/(\d+))?$/i.exec(seg);
      if (!m) return false;
      const [lo, hi] = ranges[i];
      const nums = [m[2], m[3]].filter(Boolean).map(Number);
      return nums.every((n) => n >= lo && n <= hi);
    }),
  );
}

/** A human description of common cron expressions. */
export function describeCron(expr: string | undefined): string {
  if (!expr) return '';
  const e = expr.trim();
  const named: Record<string, string> = { '@hourly': 'Every hour', '@daily': 'Every day at midnight', '@midnight': 'Every day at midnight', '@weekly': 'Every Sunday at midnight', '@monthly': 'On the 1st of every month', '@yearly': 'Every January 1st', '@annually': 'Every January 1st' };
  if (named[e]) return named[e];
  if (e.startsWith('@every ')) return `Every ${e.slice(7)}`;
  const p = e.split(/\s+/);
  if (p.length !== 5) return '';
  const [min, hour, dom, mon, dow] = p;
  const time = /^\d+$/.test(min) && /^\d+$/.test(hour) ? `at ${hour.padStart(2, '0')}:${min.padStart(2, '0')}` : '';
  if (min.startsWith('*/') && hour === '*' && dom === '*' && mon === '*' && dow === '*') return `Every ${min.slice(2)} minutes`;
  if (/^\d+$/.test(min) && hour === '*' && dom === '*' && mon === '*' && dow === '*') return `Every hour at :${min.padStart(2, '0')}`;
  if (time && dom === '*' && mon === '*') {
    if (dow === '*') return `Every day ${time}`;
    if (dow === '1-5') return `Weekdays ${time}`;
    if (dow === '0,6' || dow === '6,0') return `Weekends ${time}`;
    const days = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday', 'Sunday'];
    if (/^\d$/.test(dow)) return `Every ${days[Number(dow)]} ${time}`;
  }
  if (time && /^\d+$/.test(dom) && mon === '*' && dow === '*') return `Monthly on day ${dom} ${time}`;
  return '';
}

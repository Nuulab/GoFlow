import { describe, expect, it } from 'vitest';
import {
  computeLayout,
  DEMO_CATALOG,
  EditorStore,
  emptyDefinition,
  evaluateCondition,
  parseDuration,
  resolve,
  SAMPLE_WORKFLOW,
  validate,
  validateValue,
  variables,
  type Catalog,
  type Definition,
} from '../index';

const catalog: Catalog = {
  actions: [
    {
      kind: 'send_email', name: 'Send email', category: 'Messaging',
      input_schema: { type: 'object', required: ['to', 'subject'], properties: { to: { type: 'string', format: 'email', title: 'To' }, subject: { type: 'string', minLength: 1 }, body: { type: 'string' } } },
      output_schema: { type: 'object', properties: { message_id: { type: 'string' } } },
    },
    {
      kind: 'add_tag', name: 'Add tag',
      input_schema: { type: 'object', required: ['tag'], properties: { tag: { type: 'string' }, score: { type: 'number', minimum: 0 } } },
      output_schema: { type: 'object', properties: { tags: { type: 'array', items: { type: 'string' } } } },
    },
  ],
  events: [{ name: 'user.signup', schema: { type: 'object', properties: { email: { type: 'string' }, plan: { type: 'string', enum: ['free', 'pro'] }, seats: { type: 'integer' } } } }],
};

/** The same definition as branchDef() in pkg/workflowkit/helpers_test.go. */
const branchDef = (): Definition => ({
  name: 'Onboarding',
  trigger: { type: 'event', event: 'user.signup' },
  nodes: [
    { id: 'welcome', type: 'action', action: 'send_email', inputs: { to: '{{event.data.email}}', subject: 'Welcome {{event.data.email}}' } },
    { id: 'is_pro', type: 'condition', condition: { rules: [{ left: '{{event.data.plan}}', op: 'eq', right: 'pro' }] } },
    { id: 'tag', type: 'action', action: 'add_tag', inputs: { tag: 'pro' } },
    { id: 'wait', type: 'delay', delay: '50ms' },
    { id: 'final', type: 'action', action: 'send_email', inputs: { to: '{{event.data.email}}', subject: 'msg {{steps.welcome.output.message_id}}' } },
  ],
  edges: [
    { from: '$trigger', to: 'welcome' },
    { from: 'welcome', to: 'is_pro' },
    { from: 'is_pro', to: 'tag', handle: 'true' },
    { from: 'is_pro', to: 'final', handle: 'false' },
    { from: 'tag', to: 'wait' },
    { from: 'wait', to: 'final' },
  ],
});

const byCode = (issues: ReturnType<typeof validate>) => Object.fromEntries([...issues].reverse().map((i) => [i.code, i]));

describe('validation mirror (parity with Go)', () => {
  it('accepts a valid branching workflow', () => {
    expect(validate(branchDef(), catalog).filter((i) => i.severity === 'error')).toEqual([]);
  });

  it('reports the same codes, nodes and fields as the server', () => {
    const d: Definition = {
      name: 'Bad',
      trigger: { type: 'event', event: 'user.signup' },
      nodes: [
        { id: 'a', type: 'action', action: 'send_email', inputs: { to: 'not-an-email' } },
        { id: 'b', type: 'action', action: 'nope' },
        { id: 'c', type: 'action', action: 'add_tag', inputs: { tag: 'x', score: '{{steps.a.output.message_id}}' } },
        { id: 'd', type: 'action', action: 'add_tag', inputs: { tag: '{{steps.zzz.output}} {{steps.e.output}} {{bogus.x}}' } },
        { id: 'e', type: 'action', action: 'add_tag', inputs: { tag: 'orphan' } },
        { id: 'f', type: 'teleport' },
      ],
      edges: [{ from: '$trigger', to: 'a' }, { from: 'a', to: 'b' }, { from: 'b', to: 'c' }, { from: 'c', to: 'd' }],
    };
    const c = byCode(validate(d, catalog));
    const expected: Record<string, string> = {
      input_required: 'a', input_invalid: 'a', action_unknown: 'b', input_type_mismatch: 'c',
      ref_unknown_step: 'd', ref_not_before: 'd', ref_invalid: 'd', unreachable: 'e', node_type_unknown: 'f',
    };
    for (const [code, node] of Object.entries(expected)) expect(c[code]?.node_id, code).toBe(node);
    expect(c.input_required.field).toBe('inputs.subject');
    expect(c.unreachable.severity).toBe('warning');
  });

  it('flags cycles, forks, tangled lanes and conditional references', () => {
    const act = (id: string) => ({ id, type: 'action', action: 'add_tag', inputs: { tag: id } });
    expect(byCode(validate({ name: 'L', trigger: { type: 'manual' }, nodes: [act('a'), act('b')], edges: [{ from: '$trigger', to: 'a' }, { from: 'a', to: 'b' }, { from: 'b', to: 'a' }] }, catalog)).cycle).toBeTruthy();
    expect(byCode(validate({ name: 'F', trigger: { type: 'manual' }, nodes: [act('a'), act('b'), act('c')], edges: [{ from: '$trigger', to: 'a' }, { from: 'a', to: 'b' }, { from: 'a', to: 'c' }] }, catalog)).multiple_next.node_id).toBe('a');
    const tangled: Definition = {
      name: 'T', trigger: { type: 'manual' },
      nodes: [{ id: 'p', type: 'parallel' }, act('a'), act('b'), { id: 'c', type: 'condition', condition: { rules: [{ left: '{{event.data.x}}', op: 'exists' }] } }, act('x'), act('y')],
      edges: [{ from: '$trigger', to: 'p' }, { from: 'p', to: 'a' }, { from: 'p', to: 'b' }, { from: 'a', to: 'x' }, { from: 'b', to: 'c' }, { from: 'c', to: 'x', handle: 'true' }, { from: 'c', to: 'y', handle: 'false' }],
    };
    expect(byCode(validate(tangled, catalog)).lanes_overlap).toBeTruthy();
    const d = branchDef();
    d.nodes[4].inputs!.subject = '{{steps.tag.output.tags}}';
    const cond = byCode(validate(d, catalog)).ref_conditional;
    expect(cond.severity).toBe('warning');
    expect(cond.node_id).toBe('final');
  });

  it('computes variables with types and conditional flags', () => {
    const vars = Object.fromEntries(variables(branchDef(), catalog).final.map((v) => [v.path, v]));
    expect(vars['event.data.plan'].type).toBe('string');
    expect(vars['steps.tag.output.tags'].type).toBe('string[]');
    expect(vars['steps.tag.output.tags'].conditional).toBe(true);
    expect(vars['steps.welcome.output.message_id'].conditional).toBe(false);
    expect(variables(branchDef(), catalog).welcome.some((v) => v.path.startsWith('steps.'))).toBe(false);
  });

  it('validates the JSON Schema subset', () => {
    const s = { type: 'object', required: ['to'], additionalProperties: false, properties: { to: { type: 'string', format: 'email' }, n: { type: 'integer', minimum: 1, maximum: 5 }, tags: { type: 'array', items: { type: 'string', minLength: 2 } } } };
    expect(validateValue(s, { to: 'a@b.co', n: 3, tags: ['xx'] })).toEqual([]);
    expect(validateValue(s, { n: 9.5, tags: ['x'], extra: 1 }).map((e) => e.path).sort()).toEqual(['extra', 'n', 'tags[0]', 'to']);
  });
});

describe('templates and conditions', () => {
  const scope = { event: { data: { n: 42, user: { name: 'Ada' }, items: ['x', 'y'], plan: 'pro', amount: 120 } }, steps: { s1: { output: { id: 'abc' } } } };
  it('resolves single references with their type and interpolates text', () => {
    expect(resolve('{{ event.data.n }}', scope)).toBe(42);
    expect(resolve('Hi {{event.data.user.name}} #{{event.data.n}} {{steps.s1.output.id}} {{event.data.items[1]}}', scope)).toBe('Hi Ada #42 abc y');
  });
  it('evaluates rules like the server', () => {
    expect(evaluateCondition({ rules: [{ left: '{{event.data.plan}}', op: 'eq', right: 'pro' }, { left: 'event.data.amount', op: 'gt', right: '100' }] }, scope)).toBe(true);
    expect(evaluateCondition({ match: 'any', rules: [{ left: '{{event.data.plan}}', op: 'in', right: ['team'] }, { left: '{{event.data.items}}', op: 'contains', right: 'y' }] }, scope)).toBe(true);
    expect(evaluateCondition({ rules: [{ left: '{{event.data.missing}}', op: 'exists' }] }, scope)).toBe(false);
  });
  it('parses durations', () => {
    expect(parseDuration('1d12h')).toBe(36 * 3600000);
    expect(parseDuration('15m')).toBe(900000);
    expect(parseDuration('soon')).toBeUndefined();
  });
});

describe('layout', () => {
  it('places branches side by side and the join below them', () => {
    const { boxes, edges, slots } = computeLayout(branchDef());
    expect(boxes.$trigger.y).toBeLessThan(boxes.welcome.y);
    expect(boxes.tag.x).toBeLessThan(boxes.is_pro.x + boxes.is_pro.w / 2);
    expect(boxes.final.y).toBeGreaterThan(boxes.wait.y);
    expect(Math.abs(boxes.final.x - boxes.welcome.x)).toBeLessThan(1);
    expect(edges.find((e) => e.edge.handle === 'false')?.label).toBe('No');
    expect(slots.some((s) => s.from === 'final' && s.kind === 'after')).toBe(true);
  });
  it('keeps manual positions', () => {
    const d = branchDef();
    d.layout = 'manual';
    d.nodes[0].position = { x: 999, y: 7 };
    expect(computeLayout(d).boxes.welcome).toMatchObject({ x: 999, y: 7 });
  });
});

describe('EditorStore', () => {
  it('inserts on edges, adds condition branches, bridges deletes and undoes', () => {
    const s = new EditorStore(emptyDefinition('T'), catalog);
    const a = s.addNode({ type: 'action', action: 'send_email' }, { kind: 'after', from: '$trigger' });
    const b = s.addNode({ type: 'action', action: 'add_tag' }, { kind: 'after', from: a });
    const edge = s.get().layout.edges.find((e) => e.edge.from === a && e.edge.to === b)!;
    const c = s.addNode({ type: 'condition' }, { kind: 'edge', edgeId: edge.id });
    const out = s.get().def.edges.filter((e) => e.from === c);
    expect(out.map((e) => `${e.handle}->${e.to}`).sort()).toEqual([`false->${b}`, `true->${b}`]);
    expect(s.get().selection).toEqual({ kind: 'node', id: c });
    s.deleteNode(c);
    expect(s.get().def.edges.some((e) => e.from === a && e.to === b)).toBe(true);
    s.undo();
    expect(s.get().def.nodes.some((n) => n.id === c)).toBe(true);
    s.redo();
    expect(s.get().def.nodes.some((n) => n.id === c)).toBe(false);
  });

  it('coalesces typing into one undo step and tracks dirty state', () => {
    const s = new EditorStore(SAMPLE_WORKFLOW, DEMO_CATALOG);
    expect(s.get().dirty).toBe(false);
    s.setName('A');
    s.setName('AB');
    s.setName('ABC');
    expect(s.get().dirty).toBe(true);
    s.undo();
    expect(s.get().def.name).toBe(SAMPLE_WORKFLOW.name);
    expect(s.get().dirty).toBe(false);
  });

  it('renames a node and rewrites references', () => {
    const s = new EditorStore(branchDef(), catalog);
    expect(s.renameNode('welcome', 'hello')).toBe(true);
    const d = s.get().def;
    expect(d.edges.some((e) => e.from === 'hello')).toBe(true);
    expect(d.nodes.find((n) => n.id === 'final')!.inputs!.subject).toBe('msg {{steps.hello.output.message_id}}');
    expect(s.renameNode('hello', 'final')).toBe(false);
  });

  it('adds parallel lanes that join where the parallel step joins', () => {
    const s = new EditorStore({ ...emptyDefinition('P'), trigger: { type: 'manual' } }, catalog);
    const p = s.addNode({ type: 'parallel' }, { kind: 'after', from: '$trigger' });
    const end = s.addNode({ type: 'action', action: 'add_tag', inputs: { tag: 'end' } }, { kind: 'after', from: p });
    const lane = s.addNode({ type: 'action', action: 'add_tag', inputs: { tag: 'lane' } }, { kind: 'lane', from: p });
    expect(s.get().def.edges.some((e) => e.from === lane && e.to === end)).toBe(true);
    expect(s.get().issues.filter((i) => i.severity === 'error')).toEqual([]);
  });
});

import { evaluateCondition, parseDuration } from './conditions';
import { collectIds, Graph, type PlanItem } from './graph';
import { resolve } from './templates';
import { hasErrors, validate, variables } from './validate';
import { normalize } from './store';
import {
  KitError,
  type Action,
  type Catalog,
  type Definition,
  type EventResult,
  type KitAdapter,
  type KitEvent,
  type NodeRun,
  type Run,
  type RunFilter,
  type RunSummary,
  type SaveResult,
  type TestRunOptions,
  type Update,
  type ValidateResult,
} from './types';

/**
 * An in-memory adapter: the demo catalog (same as the server's
 * RegisterDemoActions), workflows and a simulated runner with live updates.
 * Use it for docs, playgrounds, storybooks and tests: `<goflow-workflow-editor mock>`.
 */

const s = (title: string, extra: Record<string, unknown> = {}) => ({ type: 'string', title, ...extra });

export const DEMO_CATALOG: Catalog = {
  actions: [
    {
      kind: 'email.send', name: 'Send email', category: 'Messaging', icon: 'mail', description: 'Send a transactional email to a contact.',
      input_schema: { type: 'object', required: ['to', 'subject'], properties: { to: s('To', { format: 'email', 'x-placeholder': '{{event.data.email}}' }), subject: s('Subject', { minLength: 1 }), body: s('Body', { 'x-widget': 'textarea' }) } },
      output_schema: { type: 'object', properties: { message_id: s('Message id'), accepted: { type: 'boolean' } } },
    },
    {
      kind: 'slack.post', name: 'Post to Slack', category: 'Messaging', icon: 'slack', description: 'Post a message to a Slack channel.',
      input_schema: { type: 'object', required: ['channel', 'text'], properties: { channel: s('Channel', { pattern: '^#[a-z0-9_-]+$', 'x-placeholder': '#sales' }), text: s('Message', { 'x-widget': 'textarea' }) } },
      output_schema: { type: 'object', properties: { ts: s('Message timestamp') } },
    },
    {
      kind: 'crm.tag', name: 'Tag contact', category: 'CRM', icon: 'tag', description: 'Add a tag to a contact in the CRM.',
      input_schema: { type: 'object', required: ['contact', 'tag'], properties: { contact: s('Contact email', { 'x-placeholder': '{{event.data.email}}' }), tag: s('Tag', { enum: ['lead', 'customer', 'vip', 'churn-risk'] }) } },
      output_schema: { type: 'object', properties: { tags: { type: 'array', items: { type: 'string' } } } },
    },
    {
      kind: 'crm.score', name: 'Score lead', category: 'CRM', icon: 'chart', description: 'Compute a lead score from company size.',
      input_schema: { type: 'object', required: ['seats'], properties: { seats: { type: 'integer', title: 'Seats', minimum: 0 } } },
      output_schema: { type: 'object', properties: { score: { type: 'number' }, tier: s('Tier') } },
    },
    {
      kind: 'ai.summarize', name: 'Summarize text', category: 'AI', icon: 'sparkles', description: 'Summarize text into one sentence (simulated).',
      input_schema: { type: 'object', required: ['text'], properties: { text: s('Text', { 'x-widget': 'textarea' }) } },
      output_schema: { type: 'object', properties: { summary: s('Summary') } },
    },
    {
      kind: 'invoice.create', name: 'Create invoice', category: 'Billing', icon: 'credit-card', description: 'Create a draft invoice for a customer.',
      input_schema: { type: 'object', required: ['customer', 'amount'], properties: { customer: s('Customer email'), amount: { type: 'number', title: 'Amount', minimum: 0 }, currency: s('Currency', { enum: ['usd', 'eur', 'gbp'], default: 'usd' }) } },
      output_schema: { type: 'object', properties: { invoice_id: s('Invoice id'), total: { type: 'number' } } },
    },
  ],
  events: [
    { name: 'user.signup', description: 'A user created an account', schema: { type: 'object', properties: { email: s('Email'), name: s('Name'), plan: s('Plan', { enum: ['free', 'pro', 'enterprise'] }), seats: { type: 'integer', title: 'Seats' } } } },
    { name: 'invoice.paid', description: 'An invoice was paid', schema: { type: 'object', properties: { invoice_id: s('Invoice id'), customer: s('Customer email'), amount: { type: 'number' } } } },
    { name: 'ticket.created', description: 'A support ticket was opened', schema: { type: 'object', properties: { subject: s('Subject'), body: s('Body'), priority: s('Priority', { enum: ['low', 'normal', 'urgent'] }), customer: { type: 'object', properties: { email: s('Email'), name: s('Name') } } } } },
  ],
};

export const SAMPLE_WORKFLOW: Definition = {
  name: 'Welcome new users',
  description: 'Greets every signup, alerts sales about paid plans, and checks in after three days.',
  trigger: { type: 'event', event: 'user.signup' },
  nodes: [
    { id: 'welcome', type: 'action', action: 'email.send', name: 'Send welcome email', inputs: { to: '{{event.data.email}}', subject: 'Welcome aboard, {{event.data.name}}!', body: 'Thanks for signing up for the {{event.data.plan}} plan.' } },
    { id: 'is_paid', type: 'condition', name: 'Paid plan?', condition: { match: 'any', rules: [{ left: '{{event.data.plan}}', op: 'eq', right: 'pro' }, { left: '{{event.data.plan}}', op: 'eq', right: 'enterprise' }] } },
    { id: 'alert_sales', type: 'action', action: 'slack.post', name: 'Alert sales', inputs: { channel: '#sales', text: 'New {{event.data.plan}} signup: {{event.data.name}} ({{event.data.seats}} seats)' } },
    { id: 'score', type: 'action', action: 'crm.score', name: 'Score lead', inputs: { seats: '{{event.data.seats}}' } },
    { id: 'tag_lead', type: 'action', action: 'crm.tag', name: 'Tag as lead', inputs: { contact: '{{event.data.email}}', tag: 'lead' } },
    { id: 'wait', type: 'delay', name: 'Wait 3 days', delay: '3d' },
    { id: 'checkin', type: 'action', action: 'email.send', name: 'Check in', inputs: { to: '{{event.data.email}}', subject: 'How is it going, {{event.data.name}}?' } },
  ],
  edges: [
    { from: '$trigger', to: 'welcome' },
    { from: 'welcome', to: 'is_paid' },
    { from: 'is_paid', to: 'alert_sales', handle: 'true' },
    { from: 'alert_sales', to: 'score' },
    { from: 'score', to: 'wait' },
    { from: 'is_paid', to: 'tag_lead', handle: 'false' },
    { from: 'tag_lead', to: 'wait' },
    { from: 'wait', to: 'checkin' },
  ],
  enabled: true,
};

const SECOND_WORKFLOW: Definition = {
  name: 'Thank customers for payments',
  trigger: { type: 'event', event: 'invoice.paid', filter: { rules: [{ left: '{{event.data.amount}}', op: 'gte', right: 100 }] } },
  nodes: [
    { id: 'fanout', type: 'parallel', name: 'At the same time' },
    { id: 'thanks', type: 'action', action: 'email.send', name: 'Thank you email', inputs: { to: '{{event.data.customer}}', subject: 'Thanks for your payment' } },
    { id: 'tag', type: 'action', action: 'crm.tag', name: 'Tag customer', inputs: { contact: '{{event.data.customer}}', tag: 'customer' } },
    { id: 'notify', type: 'action', action: 'slack.post', name: 'Notify finance', inputs: { channel: '#finance', text: 'Paid: {{event.data.invoice_id}} ({{event.data.amount}})' } },
  ],
  edges: [
    { from: '$trigger', to: 'fanout' },
    { from: 'fanout', to: 'thanks' },
    { from: 'fanout', to: 'tag' },
    { from: 'thanks', to: 'notify' },
    { from: 'tag', to: 'notify' },
  ],
  enabled: false,
};

const clone = <T>(v: T): T => JSON.parse(JSON.stringify(v));
const rid = (p: string) => `${p}${Math.random().toString(16).slice(2, 12)}`;
const sleep = (ms: number, signal?: AbortSignal) =>
  new Promise<void>((res, rej) => {
    if (ms <= 0) return res();
    const t = setTimeout(res, ms);
    signal?.addEventListener('abort', () => {
      clearTimeout(t);
      rej(new Error('cancelled'));
    });
  });

export interface MockOptions {
  /** Start with sample workflows and run history (default true). */
  seed?: boolean;
  /** Simulated latency per action in ms (default 450). */
  latency?: number;
  /** Real milliseconds per simulated delay (default: delays take ~1.5s). */
  delayMs?: number;
  tenantId?: string;
  catalog?: Catalog;
}

type Waiter = { event: string; run: Run; match: Definition['nodes'][number]['match']; scope: Record<string, unknown>; resolve: (e: KitEvent | null) => void };

export class MockAdapter implements KitAdapter {
  private workflows = new Map<string, Definition>();
  private runs = new Map<string, Run>();
  private listeners = new Set<{ filter: { workflow_id?: string; run_id?: string }; fn: (u: Update) => void }>();
  private controllers = new Map<string, AbortController>();
  private waiters: Waiter[] = [];
  private ready: Promise<void>;
  readonly catalogData: Catalog;
  private tenant: string;

  constructor(private readonly opts: MockOptions = {}) {
    this.catalogData = opts.catalog ?? DEMO_CATALOG;
    this.tenant = opts.tenantId ?? 'demo';
    this.ready = opts.seed === false ? Promise.resolve() : this.seed();
  }

  private async seed() {
    const now = Date.now();
    const a = this.store({ ...clone(SAMPLE_WORKFLOW) }, now - 86400000 * 2);
    this.store({ ...clone(SECOND_WORKFLOW) }, now - 86400000 * 5);
    const events = [
      { name: 'user.signup', data: { email: 'ada@lovelace.dev', name: 'Ada', plan: 'enterprise', seats: 40 } },
      { name: 'user.signup', data: { email: 'grace@hopper.io', name: 'Grace', plan: 'free', seats: 1 } },
      { name: 'user.signup', data: { email: 'linus@kernel.org', name: 'Linus', plan: 'pro', seats: 2400 } },
    ];
    let t = now - 3600000 * 6;
    for (const ev of events) {
      const run = this.newRun(a, 'event', { id: rid('evt_'), ...ev, ts: new Date(t).toISOString() }, false);
      run.started_at = new Date(t).toISOString();
      await this.execute(run, a, { instant: true });
      t += 3600000 * 2;
    }
  }

  private store(def: Definition, at = Date.now()): Definition {
    const d = normalize(clone(def));
    d.id ??= rid('wf_');
    d.tenant_id = this.tenant;
    d.version = (d.version ?? 0) + 1;
    d.created_at ??= new Date(at).toISOString();
    d.updated_at = new Date(at).toISOString();
    if (d.trigger.type === 'webhook') d.trigger.webhook_token ??= rid('') + rid('');
    this.workflows.set(d.id, d);
    return d;
  }

  private emit(u: Update) {
    for (const l of this.listeners) {
      if (l.filter.workflow_id && l.filter.workflow_id !== u.workflow_id) continue;
      if (l.filter.run_id && l.filter.run_id !== u.run_id) continue;
      l.fn(u);
    }
  }

  async catalog(): Promise<Catalog> {
    return clone(this.catalogData);
  }

  async listWorkflows(): Promise<Definition[]> {
    await this.ready;
    return [...this.workflows.values()].sort((a, b) => (b.updated_at ?? '').localeCompare(a.updated_at ?? '')).map(clone);
  }

  async getWorkflow(id: string): Promise<SaveResult> {
    await this.ready;
    const d = this.workflows.get(id);
    if (!d) throw new KitError(`workflow ${id} not found`, 404, 'not_found');
    return { workflow: clone(d), issues: validate(d, this.catalogData) };
  }

  async createWorkflow(def: Definition): Promise<SaveResult> {
    await this.ready;
    const d = clone(def);
    delete d.id;
    d.version = 0;
    d.name ||= 'Untitled workflow';
    const issues = validate(d, this.catalogData);
    if (d.enabled && hasErrors(issues)) throw new KitError("fix the workflow's errors before enabling it", 422, 'invalid_workflow', issues);
    const saved = this.store(d);
    this.emit({ type: 'workflow.updated', workflow_id: saved.id });
    return { workflow: clone(saved), issues };
  }

  async updateWorkflow(def: Definition): Promise<SaveResult> {
    await this.ready;
    const cur = this.workflows.get(def.id!);
    if (!cur) throw new KitError('not found', 404, 'not_found');
    if (def.version && def.version !== cur.version) throw new KitError(`workflow was changed elsewhere (version ${cur.version}, you have ${def.version})`, 409, 'conflict');
    const d = clone(def);
    d.version = cur.version;
    d.created_at = cur.created_at;
    d.trigger = { ...d.trigger, webhook_token: cur.trigger.webhook_token };
    const issues = validate(d, this.catalogData);
    if (d.enabled && hasErrors(issues)) {
      throw new KitError(cur.enabled ? 'this workflow is live; fix its errors to save, or disable it first' : "fix the workflow's errors before enabling it", 422, 'invalid_workflow', issues);
    }
    const saved = this.store(d);
    this.emit({ type: 'workflow.updated', workflow_id: saved.id });
    return { workflow: clone(saved), issues };
  }

  async deleteWorkflow(id: string): Promise<void> {
    await this.ready;
    this.workflows.delete(id);
    this.emit({ type: 'workflow.deleted', workflow_id: id });
  }

  async setEnabled(id: string, enabled: boolean): Promise<SaveResult> {
    const { workflow } = await this.getWorkflow(id);
    return this.updateWorkflow({ ...workflow, enabled });
  }

  async duplicateWorkflow(id: string): Promise<SaveResult> {
    const { workflow } = await this.getWorkflow(id);
    return this.createWorkflow({ ...workflow, name: `${workflow.name} (copy)`, enabled: false });
  }

  async validate(def: Definition): Promise<ValidateResult> {
    const issues = validate(def, this.catalogData);
    return { valid: !hasErrors(issues), issues, variables: variables(def, this.catalogData) };
  }

  async testRun(def: Definition, event?: Partial<KitEvent>, options: TestRunOptions = {}): Promise<Run> {
    await this.ready;
    const issues = validate(def, this.catalogData);
    if (hasErrors(issues)) throw new KitError('the workflow has errors and can\'t run', 422, 'invalid_workflow', issues);
    const d = normalize(clone(def));
    d.id ||= 'draft';
    const run = this.newRun(d, 'test', { id: rid('evt_'), name: event?.name || d.trigger.event || 'test', data: event?.data ?? {}, ts: new Date().toISOString() }, true);
    void this.execute(run, d, { skipDelays: options.skip_delays ?? true });
    return clone(run);
  }

  async runWorkflow(id: string, data: Record<string, unknown> = {}): Promise<Run> {
    const { workflow } = await this.getWorkflow(id);
    const run = this.newRun(workflow, 'manual', { id: rid('evt_'), name: workflow.trigger.event || 'manual', data, ts: new Date().toISOString() }, false);
    void this.execute(run, workflow, {});
    return clone(run);
  }

  async listRuns(filter: RunFilter = {}): Promise<{ runs: RunSummary[]; next_before?: string }> {
    await this.ready;
    let runs = [...this.runs.values()].sort((a, b) => b.started_at.localeCompare(a.started_at));
    if (filter.workflow_id) runs = runs.filter((r) => r.workflow_id === filter.workflow_id);
    if (filter.status) runs = runs.filter((r) => r.status === filter.status);
    if (filter.before) runs = runs.filter((r) => r.started_at < filter.before!);
    const limit = filter.limit ?? 50;
    const page = runs.slice(0, limit);
    return { runs: page.map(summary), next_before: runs.length > limit ? page[page.length - 1].started_at : undefined };
  }

  async getRun(id: string): Promise<Run> {
    await this.ready;
    const r = this.runs.get(id);
    if (!r) throw new KitError(`run ${id} not found`, 404, 'not_found');
    return clone(r);
  }

  async cancelRun(id: string): Promise<Run> {
    const r = this.runs.get(id);
    if (!r || ['completed', 'failed', 'cancelled'].includes(r.status)) throw new KitError('run is not active', 409, 'conflict');
    this.controllers.get(id)?.abort();
    await sleep(20);
    return clone(this.runs.get(id)!);
  }

  async retryRun(id: string, options: { from_start?: boolean } = {}): Promise<Run> {
    const old = await this.getRun(id);
    const def = old.workflow!;
    const run = this.newRun(def, 'retry', old.event!, !!old.test);
    run.retry_of = old.id;
    const seed: Record<string, unknown> = {};
    if (!options.from_start) {
      for (const [nid, nr] of Object.entries(old.nodes)) {
        if (nr.status === 'completed') {
          seed[nid] = nr.output;
          run.nodes[nid] = { ...nr, memoized: true };
        }
      }
    }
    void this.execute(run, def, { seed });
    return clone(run);
  }

  async sendEvent(event: KitEvent): Promise<EventResult> {
    await this.ready;
    const ev: KitEvent = { id: event.id ?? rid('evt_'), name: event.name, data: event.data ?? {}, ts: new Date().toISOString(), tenant_id: this.tenant };
    const res: EventResult = { event_id: ev.id!, runs: [], resumed: 0 };
    for (const d of this.workflows.values()) {
      if (!d.enabled || d.trigger.type !== 'event' || !matchesEvent(d.trigger.event ?? '', ev.name)) continue;
      if (!evaluateCondition(d.trigger.filter, { event: ev })) continue;
      const run = this.newRun(d, 'event', ev, false);
      void this.execute(run, d, {});
      res.runs.push(run.id);
    }
    for (const w of [...this.waiters]) {
      if (!matchesEvent(w.event, ev.name)) continue;
      if (!evaluateCondition(w.match, { ...w.scope, incoming: ev })) continue;
      this.waiters = this.waiters.filter((x) => x !== w);
      w.resolve(ev);
      res.resumed++;
    }
    this.emit({ type: 'event.received', event: ev });
    return res;
  }

  subscribe(filter: { workflow_id?: string; run_id?: string }, onUpdate: (u: Update) => void): () => void {
    const l = { filter, fn: onUpdate };
    this.listeners.add(l);
    queueMicrotask(() => onUpdate({ type: 'ready' }));
    return () => this.listeners.delete(l);
  }

  webhookUrl(token: string): string {
    return `https://flows.example.com/api/workflow-kit/hooks/${token}`;
  }

  /* ───────────── simulated runner ───────────── */

  private newRun(def: Definition, trigger: string, event: KitEvent, test: boolean): Run {
    const g = new Graph(def);
    const ids = collectIds(g.plan());
    const run: Run = {
      id: rid('run_'), tenant_id: this.tenant, workflow_id: def.id ?? 'draft', workflow_name: def.name, workflow_version: def.version ?? 0,
      status: 'running', trigger, event, nodes: {}, test, started_at: new Date().toISOString(), workflow: clone(def), trace_id: rid('') + rid(''),
    };
    for (const id of ids) run.nodes[id] = { node_id: id, status: 'pending' };
    this.runs.set(run.id, run);
    this.emitRun(run);
    return run;
  }

  private emitRun(run: Run, node?: NodeRun) {
    const sum = summary(run);
    this.emit({ type: node ? 'node.updated' : 'run.updated', workflow_id: run.workflow_id, run_id: run.id, run: sum, node: node ? clone(node) : undefined });
  }

  private async execute(run: Run, def: Definition, o: { instant?: boolean; skipDelays?: boolean; seed?: Record<string, unknown> }) {
    const ctrl = new AbortController();
    this.controllers.set(run.id, ctrl);
    const outputs: Record<string, unknown> = { ...(o.seed ?? {}) };
    const lat = o.instant ? 0 : (this.opts.latency ?? 450);
    const scope = () => ({
      event: run.event,
      steps: Object.fromEntries(Object.entries(outputs).map(([k, v]) => [k, { output: v }])),
      run: { id: run.id, started_at: run.started_at },
      workflow: { id: def.id, name: def.name, version: def.version },
      tenant: { id: this.tenant },
    });
    const set = (id: string, patch: Partial<NodeRun>) => {
      run.nodes[id] = { ...(run.nodes[id] ?? { node_id: id, status: 'pending' }), ...patch };
      const states = Object.values(run.nodes).map((n) => n.status);
      if (!['completed', 'failed', 'cancelled'].includes(run.status)) {
        run.status = states.includes('running') ? 'running' : states.some((x) => x === 'sleeping' || x === 'waiting') ? 'waiting' : 'running';
      }
      this.emitRun(run, run.nodes[id]);
    };
    const now = () => new Date(o.instant ? Date.parse(run.started_at) + 1000 : Date.now()).toISOString();

    const runItems = async (items: PlanItem[]): Promise<void> => {
      for (const it of items) await runItem(it);
    };
    const runItem = async (it: PlanItem): Promise<void> => {
      const n = it.node;
      if (ctrl.signal.aborted) throw new Error('cancelled');
      if (n.id in outputs && n.type !== 'condition' && n.type !== 'parallel') return;
      const started = now();
      if (n.disabled && n.type !== 'condition' && n.type !== 'parallel') return set(n.id, { status: 'skipped' });
      switch (n.type) {
        case 'action': {
          const action = this.catalogData.actions.find((a) => a.kind === n.action);
          const input = resolve(n.inputs ?? {}, scope()) as Record<string, unknown>;
          set(n.id, { status: 'running', started_at: started, input, attempts: 1 });
          await sleep(lat * (0.6 + Math.random() * 0.8), ctrl.signal);
          try {
            const out = simulate(action, input, run);
            outputs[n.id] = out;
            set(n.id, { status: 'completed', output: out, ended_at: now() });
          } catch (e) {
            const msg = (e as Error).message;
            if (n.on_error === 'continue') {
              outputs[n.id] = { error: msg };
              set(n.id, { status: 'failed', error: msg, output: { error: msg }, ended_at: now() });
              return;
            }
            set(n.id, { status: 'failed', error: msg, ended_at: now() });
            run.failed_node = n.id;
            run.error = `${n.name || n.action}: ${msg}`;
            throw e;
          }
          return;
        }
        case 'condition': {
          let result: boolean;
          if (n.id in outputs) result = (outputs[n.id] as any)?.result === true;
          else {
            set(n.id, { status: 'running', started_at: started });
            await sleep(lat / 4, ctrl.signal);
            result = evaluateCondition(n.condition, scope());
            outputs[n.id] = { result };
          }
          set(n.id, { status: 'completed', branch: result ? 'true' : 'false', output: { result }, ended_at: now(), started_at: run.nodes[n.id]?.started_at ?? started });
          const taken = it.branches[result ? 0 : 1] ?? [];
          const other = collectIds(it.branches[result ? 1 : 0] ?? []);
          const takenIds = collectIds(taken);
          for (const id of other) if (!takenIds.has(id) && run.nodes[id]?.status === 'pending') set(id, { status: 'skipped' });
          return runItems(taken);
        }
        case 'parallel': {
          set(n.id, { status: 'running', started_at: started });
          await Promise.all(it.branches.map((lane) => runItems(lane)));
          set(n.id, { status: 'completed', ended_at: now() });
          return;
        }
        case 'delay': {
          const ms = parseDuration(n.delay) ?? 0;
          const wake = new Date(Date.parse(started) + ms).toISOString();
          set(n.id, { status: 'sleeping', started_at: started, wake_at: wake });
          if (!o.instant && !o.skipDelays) await sleep(this.opts.delayMs ?? 1500, ctrl.signal);
          outputs[n.id] = { slept_until: wake };
          set(n.id, { status: 'completed', output: outputs[n.id], ended_at: now() });
          return;
        }
        case 'wait_for_event': {
          const ms = parseDuration(n.timeout) ?? 0;
          set(n.id, { status: 'waiting', started_at: started, wake_at: new Date(Date.parse(started) + ms).toISOString() });
          let ev: KitEvent | null = null;
          if (!o.instant && !o.skipDelays) {
            ev = await new Promise<KitEvent | null>((res) => {
              const w: Waiter = { event: n.event ?? '', run, match: n.match, scope: scope(), resolve: res };
              this.waiters.push(w);
              const t = setTimeout(() => {
                this.waiters = this.waiters.filter((x) => x !== w);
                res(null);
              }, Math.min(ms, 8000));
              ctrl.signal.addEventListener('abort', () => {
                clearTimeout(t);
                this.waiters = this.waiters.filter((x) => x !== w);
                res(null);
              });
            });
          }
          if (ctrl.signal.aborted) throw new Error('cancelled');
          outputs[n.id] = { received: !!ev, event: ev };
          set(n.id, { status: 'completed', output: outputs[n.id], ended_at: now() });
          return;
        }
      }
    };

    try {
      await runItems(new Graph(def).plan());
      run.status = 'completed';
    } catch (e) {
      run.status = ctrl.signal.aborted ? 'cancelled' : 'failed';
      if (run.status === 'cancelled') run.error = 'cancelled';
      else run.error ||= (e as Error).message;
    }
    for (const nr of Object.values(run.nodes)) {
      if (nr.status === 'pending') nr.status = 'skipped';
      if (nr.status === 'running' || nr.status === 'sleeping' || nr.status === 'waiting') nr.status = run.status === 'cancelled' ? 'cancelled' : 'failed';
    }
    run.ended_at = now();
    run.duration_ms = Date.parse(run.ended_at) - Date.parse(run.started_at);
    if (o.instant) run.duration_ms = 1000 + Object.keys(run.nodes).length * 420;
    this.controllers.delete(run.id);
    this.emitRun(run);
  }
}

function matchesEvent(pattern: string, name: string) {
  return pattern === name || pattern === '*' || (pattern.endsWith('*') && name.startsWith(pattern.slice(0, -1)));
}

function simulate(action: Action | undefined, input: Record<string, unknown>, run: Run): unknown {
  switch (action?.kind) {
    case 'email.send':
      return { message_id: `msg_${run.id.slice(4, 10)}`, accepted: true };
    case 'slack.post':
      return { ts: `${Math.floor(Date.now() / 1000)}.000100` };
    case 'crm.tag':
      return { tags: [input.tag] };
    case 'crm.score': {
      const seats = Number(input.seats ?? 0);
      if (seats > 1000) throw new Error('CRM rate limit exceeded (429)');
      return { score: seats * 1.5, tier: seats >= 50 ? 'enterprise' : 'smb' };
    }
    case 'ai.summarize':
      return { summary: String(input.text ?? '').slice(0, 80) };
    case 'invoice.create':
      return { invoice_id: `in_${run.id.slice(4, 9)}`, total: input.amount };
  }
  return { ok: true };
}

export function summary(r: Run): RunSummary {
  const counts: Record<string, number> = {};
  for (const n of Object.values(r.nodes)) counts[n.status] = (counts[n.status] ?? 0) + 1;
  return {
    id: r.id, tenant_id: r.tenant_id, workflow_id: r.workflow_id, workflow_name: r.workflow_name, workflow_version: r.workflow_version,
    status: r.status, trigger: r.trigger, event_name: r.event?.name, error: r.error, failed_node: r.failed_node, test: r.test,
    trace_id: r.trace_id, started_at: r.started_at, ended_at: r.ended_at, duration_ms: r.duration_ms, node_counts: counts,
  };
}

let shared: MockAdapter | undefined;
/** One mock shared by every component on the page, so list, editor and runs see the same data. */
export function sharedMock(): MockAdapter {
  return (shared ??= new MockAdapter());
}

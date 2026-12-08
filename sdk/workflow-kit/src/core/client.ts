import {
  KitError,
  type Catalog,
  type Definition,
  type EventResult,
  type KitAdapter,
  type KitEvent,
  type Run,
  type RunFilter,
  type RunSummary,
  type SaveResult,
  type TestRunOptions,
  type Update,
  type ValidateResult,
} from './types';

export interface KitClientOptions {
  /** GoFlow server origin, e.g. "https://flows.example.com". Default: same origin. */
  baseUrl?: string;
  /** A tenant token minted by your backend (POST /api/workflow-kit/tokens). */
  token?: string;
  /** Called for a fresh tenant token before the current one expires (and after a 401). */
  getToken?: () => string | Promise<string>;
  /** Server-side use only: the GoFlow API key. Never ship it to browsers. */
  apiKey?: string;
  /** With an API key: the tenant to act on. */
  tenantId?: string;
  headers?: Record<string, string>;
  fetch?: typeof fetch;
}

const PREFIX = '/api/workflow-kit';

/** Seconds-since-epoch expiry of a tenant token, or undefined. */
export function tokenExpiry(token: string | undefined): number | undefined {
  if (!token?.startsWith('gfwk_')) return undefined;
  try {
    const body = token.slice(5).split('.')[0].replace(/-/g, '+').replace(/_/g, '/');
    const json = JSON.parse(atob(body + '==='.slice((body.length + 3) % 4)));
    return typeof json.exp === 'number' ? json.exp : undefined;
  } catch {
    return undefined;
  }
}

/** HTTP adapter for the kit API. Works in browsers, Node 18+, Bun, Deno and Workers. */
export class KitClient implements KitAdapter {
  private token?: string;
  private refreshing?: Promise<string>;

  constructor(private readonly opts: KitClientOptions = {}) {
    this.token = opts.token;
  }

  setToken(token: string) {
    this.token = token;
  }

  private get base() {
    return (this.opts.baseUrl ?? '').replace(/\/$/, '') + PREFIX;
  }

  private async credential(force = false): Promise<string | undefined> {
    if (this.opts.apiKey) return this.opts.apiKey;
    const exp = tokenExpiry(this.token);
    const stale = !this.token || (exp !== undefined && exp * 1000 - Date.now() < 60_000);
    if (this.opts.getToken && (force || stale)) {
      this.refreshing ??= Promise.resolve(this.opts.getToken()).finally(() => (this.refreshing = undefined));
      this.token = await this.refreshing;
    }
    return this.token;
  }

  private async headers(extra: Record<string, string> = {}, force = false): Promise<Record<string, string>> {
    const h: Record<string, string> = { 'Content-Type': 'application/json', ...(this.opts.headers ?? {}), ...extra };
    const cred = await this.credential(force);
    if (cred) h.Authorization = `Bearer ${cred}`;
    if (this.opts.tenantId) h['X-GoFlow-Tenant'] = this.opts.tenantId;
    return h;
  }

  private fetchImpl(): typeof fetch {
    const f = this.opts.fetch ?? globalThis.fetch;
    if (!f) throw new KitError('fetch is not available; pass options.fetch');
    return f.bind(globalThis);
  }

  async request<T>(method: string, path: string, body?: unknown): Promise<T> {
    const send = async (force: boolean) =>
      this.fetchImpl()(`${this.base}${path}`, {
        method,
        headers: await this.headers({}, force),
        body: body === undefined ? undefined : JSON.stringify(body),
      });
    let res = await send(false);
    if (res.status === 401 && this.opts.getToken) res = await send(true);
    if (!res.ok) {
      let data: any = {};
      try {
        data = await res.json();
      } catch {
        /* not JSON */
      }
      throw new KitError(data.error || `${res.status} ${res.statusText}`, res.status, data.code, data.issues);
    }
    if (res.status === 204) return undefined as T;
    return res.json() as Promise<T>;
  }

  catalog(): Promise<Catalog> {
    return this.request('GET', '/actions');
  }
  async listWorkflows(): Promise<Definition[]> {
    return (await this.request<{ workflows: Definition[] }>('GET', '/workflows')).workflows;
  }
  getWorkflow(id: string): Promise<SaveResult> {
    return this.request('GET', `/workflows/${encodeURIComponent(id)}`);
  }
  createWorkflow(def: Definition): Promise<SaveResult> {
    return this.request('POST', '/workflows', def);
  }
  updateWorkflow(def: Definition): Promise<SaveResult> {
    return this.request('PUT', `/workflows/${encodeURIComponent(def.id!)}`, def);
  }
  deleteWorkflow(id: string): Promise<void> {
    return this.request('DELETE', `/workflows/${encodeURIComponent(id)}`);
  }
  setEnabled(id: string, enabled: boolean): Promise<SaveResult> {
    return this.request('POST', `/workflows/${encodeURIComponent(id)}/${enabled ? 'enable' : 'disable'}`);
  }
  duplicateWorkflow(id: string): Promise<SaveResult> {
    return this.request('POST', `/workflows/${encodeURIComponent(id)}/duplicate`);
  }
  validate(def: Definition): Promise<ValidateResult> {
    return this.request('POST', '/workflows/validate', def);
  }
  async testRun(def: Definition, event?: Partial<KitEvent>, options: TestRunOptions = {}): Promise<Run> {
    return (await this.request<{ run: Run }>('POST', '/workflows/test', { workflow: def, event, skip_delays: options.skip_delays ?? true })).run;
  }
  async runWorkflow(id: string, data?: Record<string, unknown>): Promise<Run> {
    return (await this.request<{ run: Run }>('POST', `/workflows/${encodeURIComponent(id)}/run`, { data })).run;
  }
  listRuns(filter: RunFilter = {}): Promise<{ runs: RunSummary[]; next_before?: string }> {
    const qs = new URLSearchParams();
    for (const [k, v] of Object.entries(filter)) if (v !== undefined && v !== '') qs.set(k, String(v));
    const s = qs.toString();
    return this.request('GET', `/runs${s ? `?${s}` : ''}`);
  }
  async getRun(id: string): Promise<Run> {
    return (await this.request<{ run: Run }>('GET', `/runs/${encodeURIComponent(id)}`)).run;
  }
  async cancelRun(id: string): Promise<Run> {
    return (await this.request<{ run: Run }>('POST', `/runs/${encodeURIComponent(id)}/cancel`)).run;
  }
  async retryRun(id: string, options: { from_start?: boolean } = {}): Promise<Run> {
    return (await this.request<{ run: Run }>('POST', `/runs/${encodeURIComponent(id)}/retry`, options)).run;
  }
  sendEvent(event: KitEvent): Promise<EventResult> {
    return this.request('POST', '/events', event);
  }
  webhookUrl(token: string): string {
    const origin = this.opts.baseUrl || (typeof location !== 'undefined' ? location.origin : '');
    return `${origin.replace(/\/$/, '')}${PREFIX}/hooks/${token}`;
  }

  /** Server-sent events over fetch (so the token travels in a header, never the URL). Reconnects with backoff. */
  subscribe(filter: { workflow_id?: string; run_id?: string }, onUpdate: (u: Update) => void): () => void {
    let stopped = false;
    let ctrl: AbortController | undefined;
    let delay = 500;
    const qs = new URLSearchParams();
    if (filter.workflow_id) qs.set('workflow_id', filter.workflow_id);
    if (filter.run_id) qs.set('run_id', filter.run_id);
    const loop = async () => {
      while (!stopped) {
        ctrl = new AbortController();
        try {
          const res = await this.fetchImpl()(`${this.base}/stream?${qs}`, { headers: await this.headers({ Accept: 'text/event-stream' }, false), signal: ctrl.signal });
          if (res.status === 401 && this.opts.getToken) await this.credential(true);
          if (!res.ok || !res.body) throw new Error(`stream: ${res.status}`);
          delay = 500;
          const reader = res.body.getReader();
          const dec = new TextDecoder();
          let buf = '';
          for (;;) {
            const { done, value } = await reader.read();
            if (done) break;
            buf += dec.decode(value, { stream: true });
            let i: number;
            while ((i = buf.indexOf('\n\n')) >= 0) {
              const frame = buf.slice(0, i);
              buf = buf.slice(i + 2);
              for (const line of frame.split('\n')) {
                if (line.startsWith('data: ')) {
                  try {
                    onUpdate(JSON.parse(line.slice(6)));
                  } catch {
                    /* ignore bad frame */
                  }
                }
              }
            }
          }
        } catch {
          if (stopped) return;
        }
        if (stopped) return;
        await new Promise((r) => setTimeout(r, delay));
        delay = Math.min(delay * 2, 15_000);
      }
    };
    void loop();
    return () => {
      stopped = true;
      ctrl?.abort();
    };
  }
}

/**
 * @nuulab/workflow-kit/server — serve remote actions from any JavaScript
 * runtime. createActionHandler() returns a standard `(Request) => Response`
 * function, so it runs as-is in Next.js route handlers, Hono, Bun, Deno and
 * Cloudflare Workers; toNodeHandler() adapts it to Express / node:http.
 *
 * GoFlow calls the endpoint with signed POSTs (see pkg/workflowkit/remote.go):
 *   X-GoFlow-Timestamp, X-GoFlow-Delivery, X-GoFlow-Signature: v1=<hex HMAC-SHA256(secret, `${ts}.${delivery}.${body}`)>
 * Requests outside the replay window, with a bad signature or a repeated
 * delivery id are rejected with 401.
 */
import { validateValue } from './core/schema';
import type { JSONSchema, KitEvent, RetryConfig } from './core/types';

export interface ActionContext<I = Record<string, any>> {
  kind: string;
  /** Inputs with {{templates}} already resolved by GoFlow. */
  input: I;
  event?: KitEvent;
  /** Outputs of earlier steps by node id. */
  steps: Record<string, unknown>;
  run: { id: string; workflow_id: string; tenant_id: string; node_id: string; attempt: number; test?: boolean };
}

export interface ServerAction<I = Record<string, any>, O = unknown> {
  kind: string;
  name: string;
  description?: string;
  category?: string;
  icon?: string;
  input_schema?: JSONSchema;
  output_schema?: JSONSchema;
  retry?: RetryConfig;
  timeout?: string;
  handler: (ctx: ActionContext<I>) => O | Promise<O>;
}

/** Throw to fail a step without retrying it. */
export class NonRetriableError extends Error {
  constructor(message: string) {
    super(message);
    this.name = 'NonRetriableError';
  }
}

export interface ActionHandlerOptions {
  /** Shared secret (≥16 chars), the same one registered with GoFlow. */
  secret: string;
  actions: ServerAction<any, any>[];
  /** Allowed clock skew / replay window in seconds (default 300). */
  replayWindowSeconds?: number;
  /** Clock override (ms), for tests. */
  now?: () => number;
}

const enc = new TextEncoder();

async function subtle(): Promise<SubtleCrypto> {
  if (globalThis.crypto?.subtle) return globalThis.crypto.subtle;
  const mod: any = await import('node:crypto');
  return mod.webcrypto.subtle;
}

const keyCache = new Map<string, Promise<CryptoKey>>();
function hmacKey(secret: string): Promise<CryptoKey> {
  if (!keyCache.has(secret)) {
    keyCache.set(secret, subtle().then((s) => s.importKey('raw', enc.encode(secret), { name: 'HMAC', hash: 'SHA-256' }, false, ['sign'])));
  }
  return keyCache.get(secret)!;
}

/** Computes the X-GoFlow-Signature header value. */
export async function signRequest(secret: string, timestamp: number, delivery: string, body: string): Promise<string> {
  const sig = await (await subtle()).sign('HMAC', await hmacKey(secret), enc.encode(`${timestamp}.${delivery}.${body}`));
  return `v1=${[...new Uint8Array(sig)].map((b) => b.toString(16).padStart(2, '0')).join('')}`;
}

function constantTimeEqual(a: string, b: string): boolean {
  if (a.length !== b.length) return false;
  let v = 0;
  for (let i = 0; i < a.length; i++) v |= a.charCodeAt(i) ^ b.charCodeAt(i);
  return v === 0;
}

/** Checks the signature headers of a request body. Throws on failure. */
export async function verifyRequest(secret: string, headers: Headers, body: string, opts: { windowSeconds?: number; now?: number; seen?: Map<string, number> } = {}): Promise<void> {
  const window = opts.windowSeconds ?? 300;
  const now = opts.now ?? Date.now();
  const ts = Number(headers.get('x-goflow-timestamp'));
  if (!Number.isFinite(ts) || ts <= 0) throw new Error('missing timestamp');
  if (Math.abs(now / 1000 - ts) > window) throw new Error('timestamp outside the replay window');
  const delivery = headers.get('x-goflow-delivery') ?? '';
  if (!delivery || delivery.length > 128) throw new Error('missing delivery id');
  const want = await signRequest(secret, ts, delivery, body);
  if (!constantTimeEqual(headers.get('x-goflow-signature') ?? '', want)) throw new Error('signature mismatch');
  if (opts.seen) {
    if (opts.seen.has(delivery)) throw new Error('replayed delivery');
    opts.seen.set(delivery, now);
    if (opts.seen.size > 4096) for (const [k, t] of opts.seen) if (now - t > 2 * window * 1000) opts.seen.delete(k);
  }
}

const json = (body: unknown, status = 200) => new Response(JSON.stringify(body), { status, headers: { 'content-type': 'application/json' } });

/** Returns a Fetch handler serving the catalog and invoking actions. */
export function createActionHandler(options: ActionHandlerOptions): (req: Request) => Promise<Response> {
  if (!options.secret || options.secret.length < 16) throw new Error('createActionHandler: secret must be at least 16 characters');
  const byKind = new Map(options.actions.map((a) => [a.kind, a]));
  const seen = new Map<string, number>();
  const catalog = options.actions.map(({ handler: _h, ...rest }) => rest);
  return async (req: Request) => {
    if (req.method !== 'POST') return json({ error: 'method not allowed' }, 405);
    const body = await req.text();
    if (body.length > 8 << 20) return json({ error: 'body too large' }, 413);
    try {
      await verifyRequest(options.secret, req.headers, body, { windowSeconds: options.replayWindowSeconds, now: options.now?.(), seen });
    } catch (e) {
      return json({ error: `invalid signature: ${(e as Error).message}` }, 401);
    }
    let msg: any;
    try {
      msg = JSON.parse(body);
    } catch {
      return json({ error: 'invalid JSON' }, 400);
    }
    if (msg.type === 'catalog') return json({ actions: catalog });
    if (msg.type !== 'invoke') return json({ error: `unknown request type ${msg.type}` }, 400);
    const action = byKind.get(msg.kind);
    if (!action) return json({ error: `unknown action ${msg.kind}`, retryable: false }, 404);
    if (action.input_schema) {
      const errs = validateValue(action.input_schema, msg.input ?? {});
      if (errs.length) return json({ error: `invalid input: ${errs.map((e) => (e.path ? `${e.path} ${e.message}` : e.message)).join('; ')}`, retryable: false }, 400);
    }
    try {
      const output = await action.handler({ kind: msg.kind, input: msg.input ?? {}, event: msg.event, steps: msg.steps ?? {}, run: msg.run });
      return json({ output: output ?? null });
    } catch (e) {
      const err = e as Error;
      return json({ error: err?.message ?? String(e), retryable: !(err instanceof NonRetriableError) }, 500);
    }
  };
}

/** Minimal shapes of node:http request/response (Express-compatible). */
interface NodeReq {
  method?: string;
  url?: string;
  headers: Record<string, string | string[] | undefined>;
  body?: unknown;
  rawBody?: unknown;
  on(event: 'data' | 'end' | 'error', cb: (chunk?: any) => void): unknown;
}
interface NodeRes {
  statusCode: number;
  setHeader(name: string, value: string): unknown;
  end(body?: string): unknown;
}

/**
 * Adapts a Fetch handler to Express / node:http. Mount it before any JSON
 * body parser (or keep the raw body as `req.rawBody`): the signature covers
 * the exact bytes.
 */
export function toNodeHandler(handler: (req: Request) => Promise<Response>) {
  return async (req: NodeReq, res: NodeRes) => {
    let body: string;
    const pre = req.rawBody ?? req.body;
    if (typeof pre === 'string') body = pre;
    else if (pre instanceof Uint8Array) body = new TextDecoder().decode(pre);
    else {
      body = await new Promise<string>((resolve, reject) => {
        const chunks: Uint8Array[] = [];
        req.on('data', (c) => chunks.push(typeof c === 'string' ? enc.encode(c) : c));
        req.on('end', () => resolve(new TextDecoder().decode(concat(chunks))));
        req.on('error', reject);
      });
    }
    const headers = new Headers();
    for (const [k, v] of Object.entries(req.headers)) if (v !== undefined) headers.set(k, Array.isArray(v) ? v.join(', ') : v);
    const r = await handler(new Request(`http://localhost${req.url ?? '/'}`, { method: req.method, headers, body: req.method === 'GET' ? undefined : body }));
    res.statusCode = r.status;
    r.headers.forEach((v, k) => res.setHeader(k, v));
    res.end(await r.text());
  };
}

function concat(chunks: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(chunks.reduce((n, c) => n + c.length, 0));
  let o = 0;
  for (const c of chunks) {
    out.set(c, o);
    o += c.length;
  }
  return out;
}

/** Helper for typed action definitions. */
export function defineAction<I = Record<string, any>, O = unknown>(a: ServerAction<I, O>): ServerAction<I, O> {
  return a;
}

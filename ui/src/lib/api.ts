// HTTP access for the console. Reads go through `request`, which turns every
// failure into an ApiError that says whether the endpoint is missing from
// this server (so screens can explain what to enable) or failed.
import { GoFlowClient } from '@nuulab/goflow';
import { connection } from './connection';

/** The GoFlow JS SDK, same origin. The console session cookie authenticates it. */
export const sdk = new GoFlowClient({ baseUrl: '', autoConnect: false });

export class ApiError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly path: string;
  /** The route is not mounted on this server (404 without a JSON body, or 501). */
  readonly notMounted: boolean;
  /** The resource does not exist (a JSON 404 from a mounted route). */
  readonly notFound: boolean;
  /** The network failed: the server is unreachable. */
  readonly network: boolean;

  constructor(
    message: string,
    opts: { status: number; path: string; code?: string; notMounted?: boolean; network?: boolean },
  ) {
    super(message);
    this.name = 'ApiError';
    this.status = opts.status;
    this.path = opts.path;
    if (opts.code !== undefined) this.code = opts.code;
    this.network = opts.network ?? false;
    this.notMounted = opts.notMounted ?? false;
    this.notFound = opts.status === 404 && !this.notMounted;
  }
}

export function isApiError(err: unknown): err is ApiError {
  return err instanceof ApiError;
}

/** True when an endpoint is absent or switched off, so a screen shows "enable X" instead of an error. */
export function isUnavailable(err: unknown): boolean {
  if (!isApiError(err)) return false;
  return err.notMounted || err.status === 501 || err.status === 503;
}

type Query = Record<string, string | number | boolean | undefined | null | string[]>;

export function withQuery(path: string, query?: Query): string {
  if (!query) return path;
  const params = new URLSearchParams();
  for (const [k, v] of Object.entries(query)) {
    if (v === undefined || v === null || v === '') continue;
    if (Array.isArray(v)) v.forEach((x) => params.append(k, x));
    else params.set(k, String(v));
  }
  const qs = params.toString();
  return qs ? `${path}${path.includes('?') ? '&' : '?'}${qs}` : path;
}

export interface RequestOptions {
  method?: string;
  body?: unknown;
  query?: Query;
  signal?: AbortSignal;
}

export async function request<T>(path: string, opts: RequestOptions = {}): Promise<T> {
  const url = withQuery(path, opts.query);
  let res: Response;
  try {
    res = await fetch(url, {
      method: opts.method ?? 'GET',
      // Marks console traffic: the server does not trace the console's reads
      // (its polling would bury real runs in the trace list); writes are traced.
      headers: { 'X-GoFlow-Client': 'console', ...(opts.body !== undefined ? { 'Content-Type': 'application/json' } : {}) },
      body: opts.body !== undefined ? JSON.stringify(opts.body) : undefined,
      credentials: 'same-origin',
      signal: opts.signal,
    });
  } catch (err) {
    if ((err as Error)?.name === 'AbortError') throw err;
    connection.reportFailure();
    throw new ApiError("The GoFlow server didn't answer", { status: 0, path, network: true });
  }
  connection.reportSuccess();
  const type = res.headers.get('content-type') ?? '';
  const isJson = type.includes('application/json');
  if (!res.ok) {
    let message = '';
    let code: string | undefined;
    const text = await res.text().catch(() => '');
    if (isJson && text) {
      try {
        const body = JSON.parse(text) as { error?: string; message?: string; code?: string };
        message = body.error ?? body.message ?? '';
        code = body.code;
      } catch {
        /* fall through */
      }
    }
    if (!message) message = text.trim().split('\n')[0] || `HTTP ${res.status}`;
    const notMounted = res.status === 501 || (res.status === 404 && !isJson);
    // Only the API refusing a signed-in session matters; a wrong password at sign-in is not that.
    if (res.status === 401 && path.startsWith('/api/')) connection.reportUnauthorized();
    throw new ApiError(message, { status: res.status, path, code, notMounted });
  }
  if (res.status === 204) return undefined as T;
  const text = await res.text();
  if (!text) return undefined as T;
  try {
    return JSON.parse(text) as T;
  } catch {
    return text as unknown as T;
  }
}

export const api = {
  get: <T>(path: string, query?: Query, signal?: AbortSignal) => request<T>(path, { query, signal }),
  post: <T>(path: string, body?: unknown) => request<T>(path, { method: 'POST', body: body ?? {} }),
  put: <T>(path: string, body?: unknown) => request<T>(path, { method: 'PUT', body }),
  patch: <T>(path: string, body?: unknown) => request<T>(path, { method: 'PATCH', body }),
  del: <T>(path: string) => request<T>(path, { method: 'DELETE' }),
};

/** Reads `{ key: T[] }` or a bare `T[]`, and `null` as empty. Some endpoints return each form. */
export function listOf<T>(value: unknown, key: string): T[] {
  if (Array.isArray(value)) return value as T[];
  if (value && typeof value === 'object') {
    const inner = (value as Record<string, unknown>)[key];
    if (Array.isArray(inner)) return inner as T[];
  }
  return [];
}

/** Human message for a failed request, for toasts and alerts. */
export function errorMessage(err: unknown): string {
  if (isApiError(err)) {
    if (err.network) return "The GoFlow server didn't answer.";
    if (err.status === 401) return 'The server refused this console session. Sign in again.';
    return err.message.endsWith('.') ? err.message : `${err.message}.`;
  }
  if (err instanceof Error) return err.message;
  return 'Something went wrong.';
}

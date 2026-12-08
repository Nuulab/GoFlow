'use client';

import { useEffect, useMemo, useRef, useState } from 'react';
import { Loader2, Play, RotateCcw, Search, Square } from 'lucide-react';
import { apiEndpoints, apiGroups } from '@/lib/api-catalog';
import type { ApiEndpoint } from '@/lib/api-types';
import { cn } from '@/lib/cn';
import { ConnectionBar, buildHeaders, joinUrl, useConnection, type Connection } from './connection';
import {
  Button,
  CodePanel,
  CopyButton,
  Field,
  MethodBadge,
  Pill,
  PlaygroundFrame,
  TextArea,
  TextInput,
  toJSON,
  type CodeTab,
} from './primitives';
import { readSSE, replay, sleep } from './sse';

const byId = new Map(apiEndpoints.map((e) => [e.id, e]));

/* ───────────────────────── Request model ───────────────────────── */

interface Draft {
  params: Record<string, string>;
  body: string;
}

function initialDraft(endpoint: ApiEndpoint): Draft {
  return {
    params: Object.fromEntries((endpoint.params ?? []).map((p) => [p.name, p.example ?? ''])),
    body: endpoint.body === undefined ? '' : toJSON(endpoint.body),
  };
}

function resolvePath(endpoint: ApiEndpoint, params: Record<string, string>) {
  let path = endpoint.path;
  const query = new URLSearchParams();
  for (const p of endpoint.params ?? []) {
    const value = params[p.name] ?? '';
    if (p.in === 'path') path = path.replace(`:${p.name}`, encodeURIComponent(value || `:${p.name}`));
    else if (value) query.set(p.name, value);
  }
  const qs = query.toString();
  return qs ? `${path}?${qs}` : path;
}

function parseBody(raw: string): { ok: true; value: unknown } | { ok: false; error: string } {
  if (!raw.trim()) return { ok: true, value: undefined };
  try {
    return { ok: true, value: JSON.parse(raw) };
  } catch (e) {
    return { ok: false, error: e instanceof Error ? e.message : 'Invalid JSON' };
  }
}

function snippets(endpoint: ApiEndpoint, conn: Connection, path: string, body: string): CodeTab[] {
  const base = conn.mode === 'live' ? conn.baseUrl.replace(/\/+$/, '') : 'http://localhost:8080';
  const lines = [`curl${endpoint.stream ? ' -N' : ''} -X ${endpoint.method} '${base}${path}'`];
  if (body.trim()) lines.push(`  -H 'Content-Type: application/json'`);
  lines.push(`  -H "Authorization: Bearer $GOFLOW_API_KEY"`);
  if (body.trim()) {
    const compact = (() => {
      try {
        return JSON.stringify(JSON.parse(body));
      } catch {
        return body;
      }
    })();
    lines.push(`  -d '${compact.replace(/'/g, `'\\''`)}'`);
  }
  const tabs: CodeTab[] = [{ label: 'cURL', lang: 'bash', code: lines.join(' \\\n') }];
  if (endpoint.sdk) {
    tabs.push({
      label: 'TypeScript',
      lang: 'ts',
      code: `import { GoFlowClient } from '@nuulab/goflow';\n\nconst client = new GoFlowClient({ baseUrl: '${base}', apiKey: process.env.GOFLOW_API_KEY });\n\n${endpoint.sdk}`,
    });
  }
  if (endpoint.cli) tabs.push({ label: 'CLI', lang: 'bash', code: endpoint.cli });
  return tabs;
}

/* ───────────────────────── Execution ───────────────────────── */

interface Result {
  status: number;
  statusText: string;
  ms: number;
  body?: unknown;
  events?: unknown[];
  error?: string;
  mocked: boolean;
}

async function execute(
  endpoint: ApiEndpoint,
  conn: Connection,
  path: string,
  body: unknown,
  signal: AbortSignal,
  onEvent: (events: unknown[]) => void,
): Promise<Result> {
  const started = performance.now();
  const elapsed = () => Math.round(performance.now() - started);

  if (conn.mode === 'mock') {
    if (endpoint.stream === 'sse') {
      const events: unknown[] = [];
      for await (const ev of replay(endpoint.streamEvents ?? [], signal)) {
        events.push(ev);
        onEvent([...events]);
      }
      return { status: 200, statusText: 'OK (text/event-stream)', ms: elapsed(), events, mocked: true };
    }
    await sleep(180 + Math.random() * 260);
    return { status: 200, statusText: 'OK', ms: elapsed(), body: endpoint.response, mocked: true };
  }

  const res = await fetch(joinUrl(conn.baseUrl, path), {
    method: endpoint.method,
    headers: buildHeaders(conn, body !== undefined),
    body: body === undefined ? undefined : JSON.stringify(body),
    signal,
  });

  const contentType = res.headers.get('content-type') ?? '';
  if (contentType.includes('text/event-stream')) {
    const events: unknown[] = [];
    for await (const ev of readSSE(res, signal)) {
      events.push(ev);
      onEvent([...events]);
    }
    return { status: res.status, statusText: res.statusText, ms: elapsed(), events, mocked: false };
  }

  const text = await res.text();
  let parsed: unknown = text;
  try {
    parsed = text ? JSON.parse(text) : null;
  } catch {
    // non-JSON body: show raw text
  }
  return { status: res.status, statusText: res.statusText, ms: elapsed(), body: parsed, mocked: false };
}

/* ───────────────────────── Console ───────────────────────── */

function EndpointConsole({ endpoint }: { endpoint: ApiEndpoint }) {
  const conn = useConnection();
  const [draft, setDraft] = useState(() => initialDraft(endpoint));
  const [result, setResult] = useState<Result | null>(null);
  const [liveEvents, setLiveEvents] = useState<unknown[]>([]);
  const [running, setRunning] = useState(false);
  const abortRef = useRef<AbortController | null>(null);

  useEffect(() => {
    setDraft(initialDraft(endpoint));
    setResult(null);
    setLiveEvents([]);
    return () => abortRef.current?.abort();
  }, [endpoint]);

  const path = resolvePath(endpoint, draft.params);
  const parsed = parseBody(draft.body);
  const tabs = useMemo(() => snippets(endpoint, conn, path, draft.body), [endpoint, conn, path, draft.body]);

  async function send() {
    if (!parsed.ok) return;
    abortRef.current?.abort();
    const controller = new AbortController();
    abortRef.current = controller;
    setRunning(true);
    setResult(null);
    setLiveEvents([]);
    try {
      setResult(await execute(endpoint, conn, path, parsed.value, controller.signal, setLiveEvents));
    } catch (e) {
      if (controller.signal.aborted) {
        setResult((r) => r ?? { status: 0, statusText: 'Cancelled', ms: 0, error: 'Request cancelled', mocked: conn.mode === 'mock' });
      } else {
        const message = e instanceof Error ? e.message : String(e);
        setResult({
          status: 0,
          statusText: 'Network error',
          ms: 0,
          mocked: false,
          error: `${message}. Is the server running at ${conn.baseUrl} and does settings.allowed_origins include this site? (default: "*")`,
        });
      }
    } finally {
      setRunning(false);
    }
  }

  const events = result?.events ?? liveEvents;
  const pathParams = endpoint.params?.filter((p) => p.in === 'path') ?? [];
  const queryParams = endpoint.params?.filter((p) => p.in === 'query') ?? [];

  return (
    <div className="grid min-w-0 @4xl:grid-cols-2">
      {/* Request */}
      <div className="flex min-w-0 flex-col gap-4 border-b p-4 @4xl:border-r @4xl:border-b-0">
        <div className="flex min-w-0 items-center gap-2">
          <MethodBadge method={endpoint.method} />
          <code className="min-w-0 truncate font-mono text-[13px]">{path}</code>
        </div>
        {endpoint.description && <p className="text-xs leading-relaxed text-fd-muted-foreground">{endpoint.description}</p>}

        {(pathParams.length > 0 || queryParams.length > 0) && (
          <div className="grid gap-3 @xl:grid-cols-2">
            {[...pathParams, ...queryParams].map((p) => (
              <Field
                key={p.name}
                label={
                  <span className="font-mono">
                    {p.name}
                    {p.required && <span className="text-fd-error">*</span>}{' '}
                    <span className="font-sans font-normal opacity-70">({p.in})</span>
                  </span>
                }
                hint={p.description}
              >
                <TextInput
                  value={draft.params[p.name] ?? ''}
                  onChange={(e) => setDraft((d) => ({ ...d, params: { ...d.params, [p.name]: e.target.value } }))}
                  spellCheck={false}
                />
              </Field>
            ))}
          </div>
        )}

        {endpoint.body !== undefined && (
          <Field
            label="JSON body"
            hint={!parsed.ok ? <span className="text-fd-error">{parsed.error}</span> : undefined}
          >
            <TextArea
              rows={Math.min(14, Math.max(4, draft.body.split('\n').length))}
              value={draft.body}
              onChange={(e) => setDraft((d) => ({ ...d, body: e.target.value }))}
              spellCheck={false}
              aria-invalid={!parsed.ok}
            />
          </Field>
        )}

        <div className="flex items-center gap-2">
          {running ? (
            <Button variant="outline" onClick={() => abortRef.current?.abort()}>
              <Square className="size-3.5" /> Stop
            </Button>
          ) : (
            <Button onClick={send} disabled={!parsed.ok}>
              <Play className="size-3.5" /> Send request
            </Button>
          )}
          <Button variant="ghost" onClick={() => setDraft(initialDraft(endpoint))} aria-label="Reset request">
            <RotateCcw className="size-3.5" /> Reset
          </Button>
          <span className="ml-auto text-[11px] text-fd-muted-foreground">
            {conn.mode === 'mock' ? 'mock response' : 'live request'}
          </span>
        </div>

        <div className="overflow-hidden rounded-xl border">
          <CodePanel tabs={tabs} />
        </div>
      </div>

      {/* Response */}
      <div className="flex min-w-0 flex-col bg-fd-background/40">
        <div className="flex items-center gap-2 border-b px-4 py-2.5">
          <span className="text-xs font-medium text-fd-muted-foreground">Response</span>
          {running && <Loader2 className="size-3.5 animate-spin text-fd-muted-foreground" />}
          {result && (
            <>
              <Pill tone={result.error ? 'error' : result.status < 300 ? 'success' : result.status < 500 ? 'warning' : 'error'}>
                {result.status || 'ERR'} {result.statusText}
              </Pill>
              {result.ms > 0 && <Pill>{result.ms} ms</Pill>}
              {result.mocked && <Pill tone="info">mock</Pill>}
            </>
          )}
          <span className="ml-auto">
            {result?.body !== undefined && <CopyButton text={toJSON(result.body)} />}
          </span>
        </div>
        <div className="max-h-[28rem] min-h-48 flex-1 overflow-auto p-4 font-mono text-[12.5px] leading-relaxed">
          {result?.error ? (
            <p className="whitespace-pre-wrap text-fd-error">{result.error}</p>
          ) : endpoint.stream === 'sse' && (running || result) ? (
            <ol className="flex flex-col gap-1.5">
              {events.map((ev, i) => (
                <li key={i} className="animate-fade-up flex gap-2">
                  <span className="select-none text-fd-muted-foreground/60">data:</span>
                  <span className="min-w-0 break-all">{typeof ev === 'string' ? ev : JSON.stringify(ev)}</span>
                </li>
              ))}
            </ol>
          ) : result?.body !== undefined ? (
            <pre className="whitespace-pre-wrap break-words">{toJSON(result.body)}</pre>
          ) : (
            <div className="flex h-full flex-col gap-3">
              <p className="font-sans text-xs text-fd-muted-foreground">
                Press <b>Send request</b> to run it. Example response:
              </p>
              <pre className="whitespace-pre-wrap break-words opacity-70">
                {endpoint.stream === 'sse'
                  ? (endpoint.streamEvents ?? []).map((e) => `data: ${JSON.stringify(e)}`).join('\n\n')
                  : toJSON(endpoint.response)}
              </pre>
            </div>
          )}
        </div>
      </div>
    </div>
  );
}

/* ───────────────────────── Public components ───────────────────────── */

/** Interactive console for one REST endpoint: `<ApiPlayground endpoint="ai.generate" />`. */
export function ApiPlayground({ endpoint: id }: { endpoint: string }) {
  const endpoint = byId.get(id);
  if (!endpoint) {
    return (
      <div className="not-prose my-6 rounded-xl border border-fd-error/40 bg-fd-error/5 p-4 text-sm text-fd-error">
        Unknown endpoint <code>{id}</code>.
      </div>
    );
  }
  return (
    <PlaygroundFrame title={endpoint.summary} actions={<CopyButton text={`${endpoint.method} ${endpoint.path}`} />}>
      <ConnectionBar />
      <EndpointConsole endpoint={endpoint} />
    </PlaygroundFrame>
  );
}

/** Full, searchable catalog of every endpoint with a live console. */
export function ApiExplorer() {
  const [selected, setSelected] = useState(apiEndpoints[0]?.id ?? '');
  const [query, setQuery] = useState('');
  const endpoint = byId.get(selected) ?? apiEndpoints[0];

  const groups = useMemo(() => {
    const q = query.trim().toLowerCase();
    return apiGroups
      .map((g) => ({
        ...g,
        endpoints: apiEndpoints.filter(
          (e) =>
            e.group === g.id &&
            (!q || `${e.method} ${e.path} ${e.summary} ${e.id}`.toLowerCase().includes(q)),
        ),
      }))
      .filter((g) => g.endpoints.length > 0);
  }, [query]);

  return (
    <PlaygroundFrame
      title="API Explorer"
      description={`${apiEndpoints.length} endpoints across ${apiGroups.length} groups. Pick one, edit the request, send it.`}
    >
      <ConnectionBar />
      <div className="grid min-h-[36rem] @3xl:grid-cols-[15rem_1fr]">
        <nav aria-label="Endpoints" className="flex max-h-[44rem] flex-col border-b @3xl:border-r @3xl:border-b-0">
          <div className="relative border-b p-2">
            <Search className="pointer-events-none absolute top-1/2 left-4 size-3.5 -translate-y-1/2 text-fd-muted-foreground" />
            <TextInput
              value={query}
              onChange={(e) => setQuery(e.target.value)}
              placeholder="Filter endpoints"
              className="pl-7"
              aria-label="Filter endpoints"
            />
          </div>
          <div className="flex-1 overflow-y-auto p-2">
            {groups.map((g) => (
              <div key={g.id} className="mb-3">
                <p className="px-2 pb-1 text-[11px] font-semibold uppercase tracking-wider text-fd-muted-foreground">
                  {g.title}
                </p>
                {g.endpoints.map((e) => (
                  <button
                    key={e.id}
                    type="button"
                    onClick={() => setSelected(e.id)}
                    aria-current={e.id === endpoint?.id}
                    className={cn(
                      'flex w-full min-w-0 items-center gap-2 rounded-md px-2 py-1 text-left transition-colors',
                      e.id === endpoint?.id ? 'bg-fd-accent text-fd-accent-foreground' : 'hover:bg-fd-accent/50',
                    )}
                  >
                    <span className="w-11 shrink-0 font-mono text-[10px] font-semibold opacity-80">{e.method}</span>
                    <span className="min-w-0 truncate text-xs">{e.summary}</span>
                  </button>
                ))}
              </div>
            ))}
            {groups.length === 0 && <p className="p-2 text-xs text-fd-muted-foreground">No endpoints match.</p>}
          </div>
        </nav>
        <div className="min-w-0">{endpoint && <EndpointConsole key={endpoint.id} endpoint={endpoint} />}</div>
      </div>
    </PlaygroundFrame>
  );
}

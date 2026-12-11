/**
 * Framework-agnostic types and JSON-RPC 2.0 client for GoFlow Harness (`pkg/harness` / `goflow code --rpc`).
 *
 * Zero Node-only imports: works in browsers, React, Vue, Svelte, Solid, Electron,
 * Tauri, Workers, Node, Bun, and Deno. For spawning a local `goflow code --rpc`
 * child process in Node/Bun/Deno, import `spawnHarnessRPC` from `@nuulab/goflow/harness-rpc`.
 */

export type HarnessProfile = 'yolo' | 'safe';

export type HarnessEventKind =
  | 'turn_start'
  | 'text_delta'
  | 'tool_start'
  | 'tool_end'
  | 'turn_end'
  | 'steer'
  | 'model_change'
  | 'branch'
  | 'compact'
  | 'reload'
  | 'error';

export interface HarnessUsage {
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
}

export interface HarnessEvent {
  kind: HarnessEventKind;
  timestamp: string;
  model?: string;
  text?: string;
  tool_call_id?: string;
  tool_name?: string;
  tool_args?: string;
  tool_result?: string;
  tool_error?: string;
  duration_ms?: number;
  usage?: HarnessUsage;
  step?: number;
  meta?: Record<string, unknown>;
}

export interface HarnessTurnResult {
  text: string;
  model: string;
  leaf_id: string;
  steps: number;
  tool_calls: number;
  usage: HarnessUsage;
  aborted?: boolean;
}

export interface HarnessExtensionInfo {
  name: string;
  source?: string;
  tools?: string[];
  commands?: string[];
  error?: string;
}

export interface HarnessSessionStatus {
  session_id: string;
  session_path?: string;
  work_dir: string;
  model: string;
  profile: HarnessProfile;
  leaf_id: string;
  entries: number;
  active_messages: number;
  context_tokens: number;
  total_usage: HarnessUsage;
  running: boolean;
  queued_steers: number;
  tools: string[];
  extensions: HarnessExtensionInfo[];
}

export interface HarnessCreateSessionRequest {
  work_dir?: string;
  model?: string;
  profile?: HarnessProfile;
  session_path?: string;
  system_prompt?: string;
  extension_dirs?: string[];
  disable_extensions?: boolean;
  max_turns?: number;
}

export interface HarnessTreeEntry {
  id: string;
  parent_id?: string;
  kind: 'message' | 'compaction' | 'label' | 'model';
  timestamp: string;
  message?: {
    role: string;
    content?: string;
    tool_calls?: Array<{ id: string; name: string; arguments: unknown }>;
    tool_call_id?: string;
    tool_name?: string;
  };
  summary?: string;
  label?: string;
  target_id?: string;
  model?: string;
  usage?: HarnessUsage;
}

export interface HarnessTreeResponse {
  session_id?: string;
  leaf_id: string;
  entries: HarnessTreeEntry[];
  rendered: string;
}

export interface HarnessToolInfo {
  name: string;
  description: string;
  parameters?: unknown;
}

export interface HarnessExtensionsResponse {
  extensions: HarnessExtensionInfo[];
  error?: string;
}

/**
 * Bidirectional newline-delimited JSON transport for HarnessRPCClient.
 * Implement over stdio, WebSocket, Electron/Tauri IPC, or Web Workers.
 */
export interface HarnessLineTransport {
  /** Write one JSON line (without trailing newline; client does not append \n). */
  send(line: string): void;
  /** Subscribe to incoming lines; return an unsubscribe function. */
  onLine(handler: (line: string) => void): () => void;
  /** Optional close/dispose hook. */
  close?(): void;
}

interface PendingCall {
  resolve: (value: unknown) => void;
  reject: (err: Error) => void;
}

interface RPCMessage {
  jsonrpc?: string;
  id?: number | string | null;
  method?: string;
  params?: unknown;
  result?: unknown;
  error?: { code: number; message: string };
}

/**
 * Framework-agnostic JSON-RPC 2.0 client for GoFlow Harness (`goflow code --rpc`).
 * Supports concurrent requests (e.g. calling `steer()` or `abort()` while `prompt()`
 * is running) and real-time `event` notifications.
 */
export class HarnessRPCClient {
  private nextId = 1;
  private pending = new Map<number, PendingCall>();
  private eventListeners = new Set<(event: HarnessEvent) => void>();
  private unsubLine: () => void;
  private closed = false;

  constructor(private transport: HarnessLineTransport) {
    this.unsubLine = transport.onLine((line) => this.handleLine(line));
  }

  private handleLine(raw: string): void {
    const trimmed = raw.trim();
    if (!trimmed) return;
    let msg: RPCMessage;
    try {
      msg = JSON.parse(trimmed) as RPCMessage;
    } catch {
      return;
    }
    if (msg.method === 'event' && msg.params) {
      const ev = msg.params as HarnessEvent;
      for (const fn of this.eventListeners) {
        try {
          fn(ev);
        } catch {
          // isolate listener errors
        }
      }
      return;
    }
    if (typeof msg.id === 'number') {
      const p = this.pending.get(msg.id);
      if (!p) return;
      this.pending.delete(msg.id);
      if (msg.error) {
        p.reject(new Error(`RPC error (${msg.error.code}): ${msg.error.message}`));
      } else {
        p.resolve(msg.result);
      }
    }
  }

  /** Subscribe to streaming `event` notifications (`text_delta`, `tool_start`, `tool_end`, etc.). */
  onEvent(handler: (event: HarnessEvent) => void): () => void {
    this.eventListeners.add(handler);
    return () => {
      this.eventListeners.delete(handler);
    };
  }

  /** Send a raw JSON-RPC 2.0 method call. */
  call<T = unknown>(method: string, params?: Record<string, unknown>): Promise<T> {
    if (this.closed) {
      return Promise.reject(new Error('HarnessRPCClient is closed'));
    }
    const id = this.nextId++;
    return new Promise<T>((resolve, reject) => {
      this.pending.set(id, {
        resolve: resolve as (v: unknown) => void,
        reject,
      });
      const payload: Record<string, unknown> = { jsonrpc: '2.0', id, method };
      if (params !== undefined) {
        payload.params = params;
      }
      try {
        this.transport.send(JSON.stringify(payload));
      } catch (err) {
        this.pending.delete(id);
        reject(err instanceof Error ? err : new Error(String(err)));
      }
    });
  }

  prompt(text: string): Promise<HarnessTurnResult> {
    return this.call<HarnessTurnResult>('prompt', { text });
  }

  steer(text: string): Promise<{ queued: boolean }> {
    return this.call<{ queued: boolean }>('steer', { text });
  }

  abort(): Promise<{ aborted: boolean }> {
    return this.call<{ aborted: boolean }>('abort');
  }

  status(): Promise<HarnessSessionStatus> {
    return this.call<HarnessSessionStatus>('status');
  }

  setModel(model: string): Promise<{ model: string }> {
    return this.call<{ model: string }>('set_model', { model });
  }

  getTree(): Promise<HarnessTreeResponse> {
    return this.call<HarnessTreeResponse>('get_tree');
  }

  branch(target: string): Promise<{ leaf_id: string; entry?: HarnessTreeEntry }> {
    return this.call<{ leaf_id: string; entry?: HarnessTreeEntry }>('branch', { target });
  }

  label(name: string): Promise<HarnessTreeEntry> {
    return this.call<HarnessTreeEntry>('label', { name });
  }

  compact(keepRecent?: number): Promise<HarnessTreeEntry> {
    return this.call<HarnessTreeEntry>('compact', keepRecent !== undefined ? { keep_recent: keepRecent } : {});
  }

  reloadExtensions(): Promise<HarnessExtensionsResponse> {
    return this.call<HarnessExtensionsResponse>('reload_extensions');
  }

  listTools(): Promise<{ tools: HarnessToolInfo[] }> {
    return this.call<{ tools: HarnessToolInfo[] }>('list_tools');
  }

  listExtensions(): Promise<HarnessExtensionsResponse> {
    return this.call<HarnessExtensionsResponse>('list_extensions');
  }

  command(line: string): Promise<{ output: string }> {
    return this.call<{ output: string }>('command', { line });
  }

  /** Reject all in-flight RPC calls and close the underlying transport. */
  close(): void {
    if (this.closed) return;
    this.closed = true;
    this.unsubLine();
    for (const [, p] of this.pending) {
      p.reject(new Error('HarnessRPCClient closed'));
    }
    this.pending.clear();
    this.eventListeners.clear();
    this.transport.close?.();
  }
}

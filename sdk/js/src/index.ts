/**
 * GoFlow JavaScript/TypeScript SDK
 * Real-time agents, AI SDK primitives, AI Gateway routing, durable workflows,
 * managed Connect integrations, durable workspaces, and job queues.
 */

import {
  ChatSession,
  PlatformMonitor,
  type ChatSessionOptions,
  type MonitorOptions,
} from './ui';

export * from './ui';
export * from './harness-core';
import type {
  HarnessCreateSessionRequest,
  HarnessEvent,
  HarnessExtensionsResponse,
  HarnessSessionStatus,
  HarnessToolInfo,
  HarnessTreeEntry,
  HarnessTreeResponse,
  HarnessTurnResult,
} from './harness-core';

// ===== Core & Configuration Types =====

export interface GoFlowConfig {
  /** Base HTTP URL (omit or set to '' for same-origin /api requests in browsers/SSR proxies). */
  baseUrl?: string;
  wsUrl?: string;
  apiKey?: string;
  headers?: Record<string, string>;
  /** Custom fetch implementation (useful for SvelteKit load fetch, Next.js SSR, or Edge tests). */
  fetch?: typeof fetch;
  /** Custom WebSocket constructor (optional in SSR/Node < 22). */
  WebSocket?: typeof WebSocket;
  autoConnect?: boolean;
  reconnect?: boolean;
  reconnectInterval?: number;
}

export interface AgentInfo {
  id: string;
  status: 'idle' | 'running' | 'stopped';
  /** Iteration limit of this agent (from `createAgent` or the server's `max_iterations` setting). */
  max_iterations?: number;
  created_at: string;
  /** Omitted until the agent has run once. */
  last_run_at?: string;
}

/**
 * Result of `agent.run()`. Failed runs are returned by the server as non-2xx responses
 * (504 timeout, 409 stopped/cancelled, 502 other failures) and surface as a {@link GoFlowError}
 * whose `body` is a `RunResult` with `success: false`.
 */
export interface RunResult {
  output: string;
  iterations: number;
  success: boolean;
  error?: string;
}

/** One SSE frame of `POST /api/agents/:id/stream` (an agent RunEvent). */
export interface AgentStreamEvent {
  type: 'start' | 'token' | 'thought' | 'tool_call' | 'tool_result' | 'step' | 'done' | 'error' | 'chunk' | string;
  iteration?: number;
  /** start: the task; token: an LLM output chunk; thought/step: text; done: the final answer. */
  content?: string;
  tool?: string;
  input?: string;
  output?: string;
  error?: string;
  /** done/error: number of think/act cycles. */
  iterations?: number;
  /** error: the HTTP status `/run` would have returned (504, 409, 502). */
  status?: number;
  time?: string;
}

/** @deprecated Use {@link AgentStreamEvent}. */
export type StreamEvent = AgentStreamEvent;

export interface Job {
  id: string;
  type?: string;
  name?: string;
  payload?: any;
  priority?: number;
  status: 'pending' | 'scheduled' | 'running' | 'completed' | 'failed';
  result?: any;
  error?: string;
  attempts?: number;
  max_retries?: number;
  metadata?: Record<string, string>;
  created_at: string;
  /** Set for delayed jobs: the earliest time the job can run. */
  run_at?: string;
  started_at?: string;
  completed_at?: string;
  updated_at?: string;
  /** Handler run time of the last attempt, in milliseconds. */
  duration_ms?: number;
  worker_id?: string;
}

export interface QueueStats {
  pending: number;
  /** Delayed jobs waiting for their run time. */
  scheduled?: number;
  running: number;
  processing?: number;
  completed: number;
  completed_24h?: number;
  failed: number;
  failed_24h?: number;
  retried?: number;
  dlq_size: number;
  /** Worker goroutines of the workers attached to the server (0 when none). */
  workers_active: number;
  /** Finished jobs per second over the last minute. */
  throughput: number;
}

export interface DLQEntry {
  id: string;
  name: string;
  job: Job;
  error: string;
  failed_at: string;
  attempts: number;
  worker_id?: string;
}

export interface EventRecord {
  id: string;
  type: string;
  job_id: string;
  job_type: string;
  timestamp: string;
  data?: Record<string, any>;
  worker_id?: string;
  error?: string;
  /** Handler run time in milliseconds. */
  duration_ms?: number;
}

export interface Workflow {
  id: string;
  name?: string;
  status:
    | 'pending'
    | 'running'
    | 'paused'
    | 'awaiting_signal'
    | 'awaiting_approval'
    | 'completed'
    | 'failed'
    | 'compensating'
    | 'compensated';
  current_state?: string;
  current_step?: number;
  states?: string[];
  started_at?: string;
  created_at?: string;
  completed_at?: string;
  input?: Record<string, any>;
  result?: any;
  error?: string;
}

export interface WorkflowStreamChunk<T = any> {
  run_id: string;
  step_name?: string;
  data: T;
  timestamp: string;
}

export interface StepEvent {
  action: string;
  observation: string;
  is_final: boolean;
}

export interface Settings {
  max_iterations: number;
  /** Default agent run timeout, in seconds. */
  default_timeout: number;
  verbose_logging: boolean;
  allowed_origins: string[];
}

/**
 * Partial settings update: omitted fields keep their value. `default_timeout` is seconds
 * or a duration string such as `"90s"` or `"5m"`.
 */
export interface SettingsUpdate {
  max_iterations?: number;
  default_timeout?: number | string;
  verbose_logging?: boolean;
  allowed_origins?: string[];
}

export interface WSEvent {
  type: string;
  /** Primary topic, e.g. `agent:<id>`, `job:<id>`, `workflow:<run>`, `channel:<name>`. */
  topic?: string;
  agent_id?: string;
  data?: any;
  timestamp: string;
}

// ===== AI SDK & AI Gateway Types =====

export type ContentPart =
  | { type: 'text'; text: string }
  | ({ type: 'image' | 'audio' | 'file'; filename?: string } &
      ({ url: string; mime?: string } | { data: string; mime: string }));

export interface ChatMessage {
  parts?: ContentPart[];
  role: 'system' | 'user' | 'assistant' | 'tool';
  content?: string;
  tool_calls?: ToolCall[];
  tool_call_id?: string;
  tool_name?: string;
}

export interface ToolCall {
  id: string;
  name: string;
  arguments: any;
}

export interface ToolChoice {
  type: 'auto' | 'none' | 'required' | 'tool';
  tool_name?: string;
}

export interface Usage {
  cache_read_tokens?: number;
  cache_write_tokens?: number;
  reasoning_tokens?: number;
  input_tokens: number;
  output_tokens: number;
  total_tokens: number;
}

export interface AIOutputSpec {
  kind?: 'text' | 'object' | 'array' | 'choice' | 'json';
  name?: string;
  schema?: Record<string, any>;
  choices?: string[];
  strict?: boolean;
}

export interface GatewayRoutingOptions {
  order?: string[];
  only?: string[];
  sort?: 'default' | 'latency' | 'cost' | 'uptime';
  fallbacks?: string[];
  allow_byok_fallback?: boolean;
}

export interface AIGenerateRequest {
  reasoning_effort?: string;
  thinking_budget?: number;
  prompt_cache?: string;
  model?: string;
  system?: string;
  instructions?: string;
  prompt?: string;
  messages?: ChatMessage[];
  tools?: string[];
  tool_choice?: ToolChoice;
  output?: AIOutputSpec;
  max_steps?: number;
  gateway?: GatewayRoutingOptions;
}

export interface AIGenerateResult {
  text: string;
  output?: any;
  raw_json?: any;
  steps?: any[];
  tool_calls?: ToolCall[];
  tool_results?: any[];
  usage?: Usage;
  finish_reason?: string;
  stopped_by?: string;
  pending_approvals?: any[];
  model?: string;
}

export interface AIGenerateObjectRequest<TSchema = Record<string, any>> {
  model?: string;
  system?: string;
  instructions?: string;
  prompt?: string;
  messages?: ChatMessage[];
  schema: TSchema;
  schemaName?: string;
  tools?: string[];
  tool_choice?: ToolChoice;
  max_steps?: number;
  gateway?: GatewayRoutingOptions;
}

export interface AIGenerateObjectResult<T = any> {
  object: T;
  raw_json?: any;
  usage?: Usage;
  text: string;
}

export interface AIStreamPart {
  tool_delta?: { index: number; id?: string; name?: string; arguments?: string };
  type:
    | 'reasoning-delta'
    | 'tool-delta'
    | 'text-delta'
    | 'object-delta'
    | 'tool-call'
    | 'tool-result'
    | 'tool-approval-request'
    | 'step-finish'
    | 'finish'
    | 'result'
    | 'error'
    | string;
  text?: string;
  object?: any;
  step?: any;
  tool_call?: ToolCall;
  tool_result?: { tool_call_id: string; content: string; error?: string };
  tool_name?: string;
  approval?: { tool_call: ToolCall; reason?: string };
  finish_reason?: string;
  stopped_by?: string;
  output?: any;
  usage?: Usage;
  /** On the final `result` frame: the resolved model. */
  model?: string;
  error?: string;
}

export interface AIEmbedOptions {
  dimensions?: number;
  /** Embedding model spec (`provider/model`, a bare name, or `default`). */
  model?: string;
  gateway?: GatewayRoutingOptions;
}

export interface AIEmbedResult {
  value: string;
  embedding: number[];
  usage?: Usage;
  model?: string;
  provider?: string;
}

export interface AIEmbedManyResult {
  values: string[];
  embeddings: number[][];
  usage?: Usage;
  model?: string;
  provider?: string;
}

export interface GatewayProviderStats {
  requests: number;
  successes: number;
  failures: number;
  avg_latency_ms: number;
  total_tokens: number;
  estimated_cost_usd: number;
  cooldown_until?: string;
  last_error?: string;
  last_updated?: string;
}

export interface GatewayProviderSummary {
  name: string;
  base_url?: string;
  cost_per_1k: number;
  priority: number;
  has_byok: boolean;
  stats: GatewayProviderStats;
}

export interface GatewayGenerateRequest extends AIGenerateRequest {
  model: string;
  routing?: GatewayRoutingOptions;
}

// ===== Connect (Managed Integrations) Types =====

export type ConnectAuthType = 'oauth2' | 'api_key' | 'mcp';

export interface ConnectSubject {
  type: 'app' | 'user' | 'org' | string;
  id?: string;
}

export interface Connector {
  id: string;
  /** Canonical connector ref (`<provider>/<name>`, provider lowercased). */
  ref: string;
  name: string;
  provider: string;
  team_id?: string;
  auth_type: ConnectAuthType;
  default_scopes?: string[];
  metadata?: Record<string, string>;
  created_at: string;
}

export interface CatalogEntry {
  provider: string;
  display_name: string;
  category: string;
  auth_type: ConnectAuthType;
  default_scopes: string[];
}

export interface Installation {
  id: string;
  connector_ref: string;
  subject: ConnectSubject;
  token_type?: string;
  scopes?: string[];
  expires_at?: string;
}

export interface ProjectLink {
  connector_ref: string;
  project_id: string;
  environment: string;
  linked_at: string;
}

export interface Trigger {
  id: string;
  connector_ref: string;
  event: string;
  environment?: string;
  path?: string;
  /** True when the trigger verifies an HMAC signature. The secret itself is never returned. */
  has_signing_secret?: boolean;
}

export interface TokenRequest {
  connector: string;
  subject: ConnectSubject;
  project_id?: string;
  environment?: string;
  scopes?: string[];
}

export interface TokenResponse {
  token: string;
  token_type: string;
  expires_at: string;
  scopes?: string[];
  connector: string;
}

// ===== Durable Workspace Types =====

export interface WorkspaceTurn {
  index: number;
  principal?: string;
  user_message: string;
  assistant: string;
  steps?: any[];
  usage?: Usage;
  started_at: string;
  completed_at: string;
}

export interface WorkspaceSession {
  id: string;
  principal?: string;
  summary?: string;
  history: ChatMessage[];
  turns: WorkspaceTurn[];
  state?: Record<string, any>;
  created_at: string;
  updated_at: string;
}

export interface WorkspaceRunResult {
  session_id: string;
  turn: WorkspaceTurn;
}

export interface WorkspaceMemoryEntry {
  key: string;
  value: string;
  updated_at: string;
}

type EventHandler<T = any> = (data: T) => void;

/**
 * Compute cosine similarity in [-1, 1] between two embedding vectors.
 */
export function cosineSimilarity(a: number[], b: number[]): number {
  if (a.length === 0 || a.length !== b.length) return 0;
  let dot = 0;
  let normA = 0;
  let normB = 0;
  for (let i = 0; i < a.length; i++) {
    dot += a[i] * b[i];
    normA += a[i] * a[i];
    normB += b[i] * b[i];
  }
  if (normA === 0 || normB === 0) return 0;
  return dot / (Math.sqrt(normA) * Math.sqrt(normB));
}

// ===== Errors =====

export interface GoFlowErrorOptions {
  status: number;
  code?: string;
  body?: unknown;
  cause?: unknown;
}

/**
 * Error thrown for every failed GoFlow HTTP request and for `error` events inside SSE streams.
 *
 * - `status`: HTTP status of the response (for in-stream `error` events, the status of the
 *   streaming response, usually 200).
 * - `code`: machine-readable code from the response body when present, `'stream_error'` for
 *   in-stream errors.
 * - `body`: the parsed JSON body, the raw text body, or the stream event that carried the error.
 * - `message`: the server's `{ error }` string, the plain-text body, or `HTTP <status>`.
 */
export class GoFlowError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly body?: unknown;

  constructor(message: string, options: GoFlowErrorOptions) {
    super(message);
    this.name = 'GoFlowError';
    this.status = options.status;
    if (options.code !== undefined) this.code = options.code;
    if (options.body !== undefined) this.body = options.body;
    if (options.cause !== undefined) (this as any).cause = options.cause;
    Object.setPrototypeOf(this, new.target.prototype);
  }

  /** Build a GoFlowError from a non-2xx Response (JSON `{ error }` or plain-text bodies). */
  static async fromResponse(response: Response): Promise<GoFlowError> {
    const status = typeof response.status === 'number' ? response.status : 0;
    let body: unknown;
    let text = '';
    try {
      if (typeof response.text === 'function') {
        text = await response.text();
        if (text) {
          try {
            body = JSON.parse(text);
          } catch {
            body = text;
          }
        }
      } else if (typeof (response as any).json === 'function') {
        body = await (response as any).json();
      }
    } catch {
      // Body unreadable: fall back to the status line.
    }

    let message = '';
    let code: string | undefined;
    if (body && typeof body === 'object') {
      const obj = body as Record<string, unknown>;
      if (typeof obj.error === 'string') message = obj.error;
      else if (typeof obj.message === 'string') message = obj.message;
      if (typeof obj.code === 'string') code = obj.code;
    } else if (typeof body === 'string') {
      message = body.trim();
    }
    if (!message) {
      const statusText = typeof response.statusText === 'string' ? response.statusText : '';
      message = statusText ? `HTTP ${status} ${statusText}` : `HTTP ${status}`;
    }
    return new GoFlowError(message, { status, code, body });
  }
}

/** Type guard for {@link GoFlowError}. */
export function isGoFlowError(err: unknown): err is GoFlowError {
  return err instanceof GoFlowError;
}

/**
 * Links an optional caller signal to an internal AbortController so the SDK can close the
 * HTTP request itself (e.g. when a consumer `break`s out of a stream loop).
 */
function linkAbort(external?: AbortSignal): { signal?: AbortSignal; abort: () => void } {
  if (typeof AbortController === 'undefined') {
    return { signal: external, abort: () => {} };
  }
  const controller = new AbortController();
  const onAbort = () => controller.abort((external as any)?.reason);
  if (external) {
    if (external.aborted) onAbort();
    else external.addEventListener('abort', onAbort, { once: true });
  }
  return {
    signal: controller.signal,
    abort: () => {
      external?.removeEventListener('abort', onAbort);
      if (!controller.signal.aborted) controller.abort();
    },
  };
}

async function* parseSSEPayloads<T = any>(body: ReadableStream<Uint8Array>): AsyncGenerator<T, void, unknown> {
  const reader = body.getReader();
  const decoder = new TextDecoder();
  let buffer = '';
  let finished = false;

  try {
    while (true) {
      const { done, value } = await reader.read();
      if (done) {
        finished = true;
        break;
      }

      buffer += decoder.decode(value, { stream: true });
      const lines = buffer.split('\n');
      buffer = lines.pop() ?? '';

      for (const line of lines) {
        if (!line.startsWith('data: ')) continue;
        const payload = line.slice(6).trim();
        if (!payload || payload === '[DONE]') continue;
        yield JSON.parse(payload) as T;
      }
    }
  } finally {
    // Consumer stopped early (break/return/throw) or parsing failed: release the connection.
    if (!finished) {
      reader.cancel().catch(() => {});
    }
  }
}

/**
 * GoFlow Client - Main SDK entry point
 */
export class GoFlowClient {
  private config: {
    baseUrl: string;
    wsUrl: string;
    autoConnect: boolean;
    reconnect: boolean;
    reconnectInterval: number;
    apiKey?: string;
    headers?: Record<string, string>;
    fetch?: typeof fetch;
    WebSocket?: typeof WebSocket;
  };
  private ws: WebSocket | null = null;
  private eventHandlers: Map<string, Set<EventHandler>> = new Map();
  private reconnectTimer: ReturnType<typeof setTimeout> | null = null;
  private connected = false;
  private channels: Map<string, ChannelController> = new Map();
  private subscriptions: Set<string> = new Set();

  constructor(config: string | GoFlowConfig = {}) {
    const baseConfig = typeof config === 'string' ? { baseUrl: config } : config;
    const baseUrl = (baseConfig.baseUrl ?? '').replace(/\/$/, '');
    const defaultWsUrl = (() => {
      if (baseUrl) {
        return baseUrl.replace(/^http/, 'ws') + '/ws';
      }
      if (typeof globalThis !== 'undefined' && (globalThis as any).location?.host) {
        const loc = (globalThis as any).location;
        const proto = loc.protocol === 'https:' ? 'wss:' : 'ws:';
        return `${proto}//${loc.host}/ws`;
      }
      return '';
    })();

    const wsCtor = baseConfig.WebSocket ?? (typeof WebSocket !== 'undefined' ? WebSocket : undefined);

    this.config = {
      baseUrl,
      wsUrl: baseConfig.wsUrl || defaultWsUrl,
      autoConnect: baseConfig.autoConnect ?? true,
      reconnect: baseConfig.reconnect ?? true,
      reconnectInterval: baseConfig.reconnectInterval ?? 3000,
      ...(baseConfig.apiKey ? { apiKey: baseConfig.apiKey } : {}),
      ...(baseConfig.headers ? { headers: baseConfig.headers } : {}),
      ...(baseConfig.fetch ? { fetch: baseConfig.fetch } : {}),
      ...(wsCtor ? { WebSocket: wsCtor } : {}),
    };

    // Only auto-connect when a WebSocket runtime and URL exist (SSR-safe)
    if (this.config.autoConnect && wsCtor && this.config.wsUrl) {
      this.connect().catch(() => {});
    }
  }

  /** @internal */
  _doFetch(input: string, init?: RequestInit): Promise<Response> {
    const fn = this.config.fetch ?? globalThis.fetch;
    if (!fn) {
      throw new Error('fetch is not available in this environment; pass config.fetch');
    }
    return fn(input, init);
  }

  // ===== Connection Management =====

  /**
   * Connect to GoFlow WebSocket server
   */
  async connect(): Promise<void> {
    const WebSocketImpl = this.config.WebSocket ?? (typeof WebSocket !== 'undefined' ? WebSocket : undefined);
    if (!WebSocketImpl) {
      throw new Error('WebSocket is not available in this environment (SSR or Node without WebSocket)');
    }
    if (!this.config.wsUrl) {
      throw new Error('wsUrl could not be determined; pass baseUrl or wsUrl');
    }

    return new Promise((resolve, reject) => {
      if (this.ws?.readyState === WebSocketImpl.OPEN) {
        resolve();
        return;
      }

      this.ws = new WebSocketImpl(this.socketUrl());

      this.ws.onopen = () => {
        this.connected = true;
        // Subscriptions are per connection: restore them after a (re)connect.
        if (this.subscriptions.size > 0) {
          this.send({ type: 'subscribe', payload: { topics: [...this.subscriptions] } });
        }
        this.emit('connected', {});
        resolve();
      };

      this.ws.onclose = () => {
        this.connected = false;
        this.emit('disconnected', {});

        if (this.config.reconnect) {
          this.scheduleReconnect();
        }
      };

      this.ws.onerror = (error) => {
        this.emit('error', error);
        reject(error);
      };

      this.ws.onmessage = (event) => {
        try {
          const data: WSEvent = JSON.parse(event.data);
          this.handleEvent(data);
        } catch (e) {
          console.error('Failed to parse WebSocket message:', e);
        }
      };
    });
  }

  /** The WebSocket URL, with `token=<apiKey>` added when an API key is configured. */
  private socketUrl(): string {
    const url = this.config.wsUrl;
    if (!this.config.apiKey || /[?&]token=/.test(url)) return url;
    return `${url}${url.includes('?') ? '&' : '?'}token=${encodeURIComponent(this.config.apiKey)}`;
  }

  /**
   * Disconnect from WebSocket server
   */
  disconnect(): void {
    if (this.reconnectTimer) {
      clearTimeout(this.reconnectTimer);
      this.reconnectTimer = null;
    }

    this.config.reconnect = false;
    this.ws?.close();
    this.ws = null;
    this.connected = false;
  }

  private scheduleReconnect(): void {
    if (this.reconnectTimer) return;

    this.reconnectTimer = setTimeout(() => {
      this.reconnectTimer = null;
      this.connect().catch(() => {});
    }, this.config.reconnectInterval);
  }

  private handleEvent(event: WSEvent): void {
    // The client already emits `connected` when the socket opens; the server's welcome
    // message (also typed `connected`) is only forwarded to `*` listeners.
    if (event.type !== 'connected') {
      this.emit(event.type, event);
    }

    if (event.agent_id) {
      this.emit(`agent:${event.agent_id}`, event);
    }

    this.emit('*', event);
  }

  // ===== Event Handling =====

  on<T = any>(event: string, handler: EventHandler<T>): () => void {
    if (!this.eventHandlers.has(event)) {
      this.eventHandlers.set(event, new Set());
    }
    this.eventHandlers.get(event)!.add(handler);

    return () => this.off(event, handler);
  }

  off(event: string, handler: EventHandler): void {
    this.eventHandlers.get(event)?.delete(handler);
  }

  once<T = any>(event: string, handler: EventHandler<T>): void {
    const wrapper: EventHandler<T> = (data) => {
      this.off(event, wrapper);
      handler(data);
    };
    this.on(event, wrapper);
  }

  private emit(event: string, data: any): void {
    this.eventHandlers.get(event)?.forEach(handler => {
      try {
        handler(data);
      } catch (e) {
        console.error('Event handler error:', e);
      }
    });
  }

  // ===== WebSocket Commands =====

  /**
   * Subscribe this connection to topics (`agent:<id>`, `job:<id>`, `jobs`, `workflow:<run>`,
   * `workflows`, `channel:<name>`, `channels`, `prefix:*` or `*`). A connection with no
   * subscriptions receives every event; once it subscribes it receives only matching topics.
   * Subscriptions are re-sent after a reconnect.
   */
  subscribe(...topics: string[]): void {
    const added = topics.filter(t => t && !this.subscriptions.has(t));
    added.forEach(t => this.subscriptions.add(t));
    if (added.length > 0) {
      this.send({ type: 'subscribe', payload: { topics: added } });
    }
  }

  unsubscribe(...topics: string[]): void {
    const removed = topics.filter(t => this.subscriptions.delete(t));
    if (removed.length > 0) {
      this.send({ type: 'unsubscribe', payload: { topics: removed } });
    }
  }

  publish(channel: string, topic: string, data: any): void {
    this.send({ type: 'publish', payload: { channel, topic, data } });
  }

  private send(message: any): void {
    const openState = this.config.WebSocket?.OPEN ?? (typeof WebSocket !== 'undefined' ? WebSocket.OPEN : 1);
    if (this.ws?.readyState === openState) {
      this.ws.send(JSON.stringify(message));
    }
  }

  // ===== HTTP API =====

  /** @internal */
  _buildHeaders(extra?: HeadersInit): Record<string, string> {
    const headers: Record<string, string> = {
      'Content-Type': 'application/json',
      ...(this.config.headers || {}),
    };
    if (this.config.apiKey) {
      headers['Authorization'] = `Bearer ${this.config.apiKey}`;
    }
    if (extra && typeof extra === 'object' && !Array.isArray(extra) && !(extra instanceof Headers)) {
      Object.assign(headers, extra);
    }
    return headers;
  }

  private async fetch<T>(path: string, options: RequestInit = {}): Promise<T> {
    const response = await this._doFetch(`${this.config.baseUrl}${path}`, {
      ...options,
      headers: this._buildHeaders(options.headers),
    });

    if (!response.ok) {
      throw await GoFlowError.fromResponse(response);
    }

    if (response.status === 204) {
      return undefined as T;
    }

    return response.json();
  }

  // ===== Controllers =====

  agent(id: string): AgentController {
    return new AgentController(this, id);
  }

  async listAgents(): Promise<AgentInfo[]> {
    const result = await this.fetch<{ agents: AgentInfo[] }>('/api/agents');
    return result.agents;
  }

  async createAgent(id?: string, options: { max_iterations?: number } = {}): Promise<AgentInfo> {
    return this.fetch<AgentInfo>('/api/agents', {
      method: 'POST',
      body: JSON.stringify({ id, ...options }),
    });
  }

  get ai(): AIController {
    return new AIController(this);
  }

  get gateway(): GatewayController {
    return new GatewayController(this);
  }

  get connectors(): ConnectController {
    return new ConnectController(this);
  }

  get workspace(): WorkspaceController {
    return new WorkspaceController(this);
  }

  get settings(): SettingsController {
    return new SettingsController(this);
  }

  /**
   * Get the pub/sub channel controller for `name`. Controllers are cached per name, so
   * calling this repeatedly (e.g. on every render) returns the same instance.
   */
  channel(name: string): ChannelController {
    let ch = this.channels.get(name);
    if (!ch) {
      ch = new ChannelController(this, name);
      this.channels.set(name, ch);
    }
    return ch;
  }

  /** @internal */
  _releaseChannel(name: string, channel: ChannelController): void {
    if (this.channels.get(name) === channel) {
      this.channels.delete(name);
    }
  }

  workflow(id: string): WorkflowController {
    return new WorkflowController(this, id);
  }

  async listWorkflows(): Promise<Workflow[]> {
    return this.fetch<Workflow[]>('/api/workflows');
  }

  async resumeWorkflowHook(token: string, payload?: any): Promise<{ status: string }> {
    return this.fetch<{ status: string }>(`/api/workflows/hooks/${encodeURIComponent(token)}`, {
      method: 'POST',
      body: JSON.stringify(payload ?? {}),
    });
  }

  async triggerWorkflowWebhook(
    token: string,
    payload?: any,
    headers?: Record<string, string>
  ): Promise<{ ok: boolean }> {
    return this.fetch<{ ok: boolean }>(
      `/.well-known/workflow/v1/webhook/${encodeURIComponent(token)}`,
      {
        method: 'POST',
        headers,
        body: payload === undefined ? undefined : JSON.stringify(payload),
      }
    );
  }

  get queue(): QueueController {
    return new QueueController(this);
  }

  get dlq(): DLQController {
    return new DLQController(this);
  }

  get events(): EventsController {
    return new EventsController(this);
  }

  /** Cron schedules (`/api/schedules`). */
  get schedules(): SchedulesController {
    return new SchedulesController(this);
  }

  /** Tool hub and custom tool definitions (`/api/tools`). */
  get tools(): ToolsController {
    return new ToolsController(this);
  }

  /** Upstream MCP servers (`/api/mcp/servers`). */
  get mcp(): MCPController {
    return new MCPController(this);
  }

  /** Long-term memory (`/api/memory`). */
  get memory(): MemoryController {
    return new MemoryController(this);
  }

  /** Traces and spans (`/api/traces`). */
  get traces(): TracesController {
    return new TracesController(this);
  }

  /** Software factory (`/api/factory/v1`). */
  get factory(): FactoryController {
    return new FactoryController(this);
  }

  /**
   * Workflow Kit (`/api/workflow-kit`): end-user workflows, runs, events, tenant tokens and
   * remote action endpoints. Use the API key server-side, e.g. to mint tenant tokens for the
   * browser components in `@nuulab/workflow-kit`.
   */
  get workflowKit(): WorkflowKitController {
    return new WorkflowKitController(this);
  }

  /**
   * Minimalist coding-agent Harness (`/api/harness`): tree-structured JSONL sessions,
   * mid-session model hot-swapping, live steering, hot-reloadable JS extensions, and SSE events.
   */
  get harness(): HarnessController {
    return new HarnessController(this);
  }

  /**
   * Create a framework-agnostic reactive chat/agent session store (React, Svelte, Vue, Solid, Vanilla).
   */
  createChat(options?: ChatSessionOptions): ChatSession {
    return new ChatSession(this, options);
  }

  /**
   * Create a framework-agnostic reactive dashboard monitor store.
   */
  createMonitor(options?: MonitorOptions): PlatformMonitor {
    return new PlatformMonitor(this, options);
  }

  // ===== Internal API for controllers =====

  /** @internal */
  _fetch<T>(path: string, options?: RequestInit): Promise<T> {
    return this.fetch(path, options);
  }

  /** @internal */
  _on<T>(event: string, handler: EventHandler<T>): () => void {
    return this.on(event, handler);
  }

  /** @internal */
  _send(message: any): void {
    return this.send(message);
  }

  /** @internal */
  get isConnected(): boolean {
    return this.connected;
  }

  /** @internal */
  get baseUrl(): string {
    return this.config.baseUrl;
  }
}

/**
 * Agent Controller - Control a specific agent
 */
export class AgentController {
  constructor(
    private client: GoFlowClient,
    public readonly id: string
  ) {}

  async run(task: string, timeout?: number): Promise<RunResult> {
    return this.client._fetch<RunResult>(`/api/agents/${this.id}/run`, {
      method: 'POST',
      body: JSON.stringify({ task, timeout }),
    });
  }

  async status(): Promise<AgentInfo> {
    return this.client._fetch<AgentInfo>(`/api/agents/${this.id}`);
  }

  async stop(): Promise<void> {
    await this.client._fetch(`/api/agents/${this.id}/stop`, { method: 'POST' });
  }

  async reset(): Promise<void> {
    await this.client._fetch(`/api/agents/${this.id}/reset`, { method: 'POST' });
  }

  async delete(): Promise<void> {
    await this.client._fetch(`/api/agents/${this.id}`, { method: 'DELETE' });
  }

  onStep(handler: EventHandler<StepEvent>): () => void {
    this.client.subscribe(`agent:${this.id}`);
    return this.client._on(`agent:${this.id}`, (event: WSEvent) => {
      if (event.type === 'agent.step') {
        handler(event.data as StepEvent);
      }
    });
  }

  onToolCall(handler: EventHandler<{ tool: string; input: string }>): () => void {
    this.client.subscribe(`agent:${this.id}`);
    return this.client._on(`agent:${this.id}`, (event: WSEvent) => {
      if (event.type === 'agent.tool_call') {
        handler(event.data);
      }
    });
  }

  onComplete(handler: EventHandler<{ output: string; iterations: number }>): () => void {
    this.client.subscribe(`agent:${this.id}`);
    return this.client._on(`agent:${this.id}`, (event: WSEvent) => {
      if (event.type === 'agent.completed') {
        handler(event.data);
      }
    });
  }

  /**
   * Run a task and yield its answer text. Yields the final answer once the run finishes
   * (servers that send `chunk` frames have each chunk yielded instead). Throws a
   * {@link GoFlowError} (`code: 'stream_error'`, `status` 504/409/502) when the run fails.
   * Use {@link streamEvents} for incremental tokens, thoughts and tool calls.
   */
  async *runStream(
    task: string,
    options?: { signal?: AbortSignal; timeout?: number }
  ): AsyncGenerator<string, void, unknown> {
    let yielded = false;
    for await (const event of this.streamEvents(task, options)) {
      if (event.type === 'chunk' && event.content) {
        yielded = true;
        yield event.content;
      } else if (event.type === 'done' && !yielded) {
        const answer = event.output ?? event.content;
        if (answer) yield answer;
      }
    }
  }

  /**
   * Run a task and yield every SSE frame as it happens: `start`, `token` (raw LLM output),
   * `thought`, `tool_call`, `tool_result`, `step`, then `done` (with `output` and `iterations`).
   * A failed run ends with an `error` frame, which is thrown as a {@link GoFlowError}.
   */
  async *streamEvents(
    task: string,
    options?: { signal?: AbortSignal; timeout?: number }
  ): AsyncGenerator<AgentStreamEvent, void, unknown> {
    const { signal, abort } = linkAbort(options?.signal);
    try {
      const body: Record<string, unknown> = { task };
      if (options?.timeout !== undefined) body.timeout = options.timeout;
      const response = await this.client._doFetch(`${this.client.baseUrl}/api/agents/${this.id}/stream`, {
        method: 'POST',
        headers: this.client._buildHeaders(),
        body: JSON.stringify(body),
        ...(signal ? { signal } : {}),
      });

      if (!response.ok) {
        throw await GoFlowError.fromResponse(response);
      }

      if (!response.body) {
        const result = await this.run(task, options?.timeout);
        yield { type: 'done', content: result.output, output: result.output, iterations: result.iterations };
        return;
      }

      for await (const event of parseSSEPayloads<AgentStreamEvent>(response.body)) {
        if (event.type === 'error') {
          throw new GoFlowError(event.error || 'Stream error', {
            status: typeof event.status === 'number' ? event.status : response.status,
            code: 'stream_error',
            body: event,
          });
        }
        yield event;
      }
    } finally {
      abort();
    }
  }
}

/**
 * AI Controller - AI SDK v6 text, structured objects, streaming, and embeddings
 */
export class AIController {
  constructor(private client: GoFlowClient) {}

  async generateText(request: AIGenerateRequest): Promise<AIGenerateResult> {
    return this.client._fetch<AIGenerateResult>('/api/ai/generate', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  async generateObject<T = any>(request: AIGenerateObjectRequest): Promise<AIGenerateObjectResult<T>> {
    const res = await this.generateText({
      model: request.model,
      system: request.system,
      instructions: request.instructions,
      prompt: request.prompt,
      messages: request.messages,
      tools: request.tools,
      tool_choice: request.tool_choice,
      max_steps: request.max_steps,
      gateway: request.gateway,
      output: {
        kind: 'object',
        name: request.schemaName || 'output',
        schema: request.schema,
        strict: true,
      },
    });

    let obj: T = res.output as T;
    if (obj === undefined || obj === null) {
      obj = res.text ? (JSON.parse(res.text) as T) : ({} as T);
    }
    return {
      object: obj,
      raw_json: res.raw_json,
      usage: res.usage,
      text: res.text,
    };
  }

  async *streamText(
    request: AIGenerateRequest,
    options?: { signal?: AbortSignal }
  ): AsyncGenerator<AIStreamPart, void, unknown> {
    const { signal, abort } = linkAbort(options?.signal);
    try {
      const response = await this.client._doFetch(`${this.client.baseUrl}/api/ai/stream`, {
        method: 'POST',
        headers: this.client._buildHeaders(),
        body: JSON.stringify(request),
        ...(signal ? { signal } : {}),
      });

      if (!response.ok) {
        throw await GoFlowError.fromResponse(response);
      }

      if (!response.body) {
        const fallback = await this.generateText(request);
        if (fallback.text) {
          yield { type: 'text-delta', text: fallback.text };
        }
        yield { type: 'result', text: fallback.text, output: fallback.output, usage: fallback.usage };
        return;
      }

      for await (const part of parseSSEPayloads<AIStreamPart>(response.body)) {
        if (part.type === 'error') {
          throw new GoFlowError(part.error || 'AI stream error', {
            status: response.status,
            code: 'stream_error',
            body: part,
          });
        }
        yield part;
      }
    } finally {
      abort();
    }
  }

  async embed(value: string, options: AIEmbedOptions = {}): Promise<AIEmbedResult> {
    return this.client._fetch<AIEmbedResult>('/api/ai/embed', {
      method: 'POST',
      body: JSON.stringify({ value, ...options }),
    });
  }

  async embedMany(values: string[], options: AIEmbedOptions = {}): Promise<AIEmbedManyResult> {
    return this.client._fetch<AIEmbedManyResult>('/api/ai/embed', {
      method: 'POST',
      body: JSON.stringify({ values, ...options }),
    });
  }

  cosineSimilarity(a: number[], b: number[]): number {
    return cosineSimilarity(a, b);
  }
}

/**
 * Gateway Controller - Multi-provider routing, fallbacks, BYOK & telemetry
 */
export class GatewayController {
  constructor(private client: GoFlowClient) {}

  async stats(): Promise<Record<string, GatewayProviderStats>> {
    return this.client._fetch<Record<string, GatewayProviderStats>>('/api/gateway/stats');
  }

  async providers(): Promise<GatewayProviderSummary[]> {
    return this.client._fetch<GatewayProviderSummary[]>('/api/gateway/providers');
  }

  async generate(request: GatewayGenerateRequest): Promise<AIGenerateResult> {
    return this.client._fetch<AIGenerateResult>('/api/gateway/generate', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }
}

/**
 * Connect Controller - Managed OAuth/API-key/MCP connectors, tokens & webhook triggers
 */
export class ConnectController {
  constructor(private client: GoFlowClient) {}

  async discover(query?: string): Promise<CatalogEntry[]> {
    const qs = query ? `?q=${encodeURIComponent(query)}` : '';
    return this.client._fetch<CatalogEntry[]>(`/api/connect/discover${qs}`);
  }

  async list(): Promise<Connector[]> {
    return this.client._fetch<Connector[]>('/api/connect/connectors');
  }

  async create(request: {
    provider: string;
    name: string;
    auth_type: ConnectAuthType;
    scopes?: string[];
  }): Promise<Connector> {
    return this.client._fetch<Connector>('/api/connect/connectors', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  async get(ref: string): Promise<Connector> {
    return this.client._fetch<Connector>(`/api/connect/connectors/${ref}`);
  }

  async delete(ref: string): Promise<void> {
    await this.client._fetch(`/api/connect/connectors/${ref}`, { method: 'DELETE' });
  }

  /**
   * Store a credential for a connector and subject. `expires_at` (RFC 3339) marks when the
   * access token expires so the server refreshes it; `token_type` defaults to `Bearer`.
   * The response echoes the installation without its tokens.
   */
  async install(request: {
    connector: string;
    subject: ConnectSubject;
    access_token: string;
    refresh_token?: string;
    token_type?: string;
    expires_at?: string;
    scopes?: string[];
  }): Promise<{ status: string; connector?: string; installation?: Installation }> {
    return this.client._fetch<{ status: string; connector?: string; installation?: Installation }>('/api/connect/installations', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  /** List installations. Omit `connector` to list installations for every connector. */
  async listInstallations(connector?: string): Promise<Installation[]> {
    const qs = connector ? `?connector=${encodeURIComponent(connector)}` : '';
    return this.client._fetch<Installation[]>(`/api/connect/installations${qs}`);
  }

  async attach(connector: string, projectId: string, environment = 'production'): Promise<{ status: string }> {
    return this.client._fetch<{ status: string }>('/api/connect/links', {
      method: 'POST',
      body: JSON.stringify({ connector, project_id: projectId, environment }),
    });
  }

  /**
   * Detach a connector from a project. Pass `environment` to detach a single environment;
   * omit it to detach the project from every environment.
   */
  async detach(connector: string, projectId: string, environment?: string): Promise<{ status: string }> {
    const params = new URLSearchParams({
      connector,
      project_id: projectId,
    });
    if (environment !== undefined) {
      params.set('environment', environment);
    }
    return this.client._fetch<{ status: string }>(`/api/connect/links?${params.toString()}`, {
      method: 'DELETE',
    });
  }

  /** List project links. Omit `connector` to list links for every connector. */
  async listLinks(connector?: string): Promise<ProjectLink[]> {
    const qs = connector ? `?connector=${encodeURIComponent(connector)}` : '';
    return this.client._fetch<ProjectLink[]>(`/api/connect/links${qs}`);
  }

  async getToken(request: TokenRequest): Promise<TokenResponse> {
    return this.client._fetch<TokenResponse>('/api/connect/tokens', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  /** List triggers (signing secrets are never returned). Omit `connector` to list all. */
  async listTriggers(connector?: string): Promise<Trigger[]> {
    const qs = connector ? `?connector=${encodeURIComponent(connector)}` : '';
    return this.client._fetch<Trigger[]>(`/api/connect/triggers${qs}`);
  }

  async deleteTrigger(triggerId: string): Promise<{ deleted: string }> {
    return this.client._fetch<{ deleted: string }>(`/api/connect/triggers/${encodeURIComponent(triggerId)}`, {
      method: 'DELETE',
    });
  }

  async registerTrigger(request: {
    connector: string;
    event: string;
    environment?: string;
    path?: string;
    signing_secret?: string;
  }): Promise<Trigger> {
    return this.client._fetch<Trigger>('/api/connect/triggers', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  async dispatchTrigger(
    connectorRef: string,
    event: string,
    payload: any,
    signature?: string,
    environment?: string
  ): Promise<{ dispatched: number }> {
    const headers: Record<string, string> = {
      'X-Connect-Event': event,
    };
    if (signature) {
      headers['X-Connect-Signature'] = signature;
    }
    if (environment) {
      headers['X-Connect-Environment'] = environment;
    }
    return this.client._fetch<{ dispatched: number }>(`/api/connect/triggers/${connectorRef}`, {
      method: 'POST',
      headers,
      body: typeof payload === 'string' ? payload : JSON.stringify(payload),
    });
  }
}

/**
 * Workspace Controller - Durable filesystem-first sessions, skills & principal memory
 */
export class WorkspaceController {
  constructor(private client: GoFlowClient) {}

  async run(request: {
    session_id?: string;
    principal?: string;
    message: string;
  }): Promise<WorkspaceRunResult> {
    return this.client._fetch<WorkspaceRunResult>('/api/workspace/run', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  async listSessions(): Promise<string[]> {
    const res = await this.client._fetch<{ sessions: string[] }>('/api/workspace/sessions');
    return res.sessions;
  }

  async getSession(sessionId: string): Promise<WorkspaceSession> {
    return this.client._fetch<WorkspaceSession>(`/api/workspace/sessions/${encodeURIComponent(sessionId)}`);
  }

  async listSkills(): Promise<Record<string, string>> {
    return this.client._fetch<Record<string, string>>('/api/workspace/skills');
  }

  async recallMemory(slot = 'default', principal?: string, query?: string): Promise<WorkspaceMemoryEntry[]> {
    const params = new URLSearchParams({ slot });
    if (principal) params.set('principal', principal);
    if (query) params.set('q', query);
    return this.client._fetch<WorkspaceMemoryEntry[]>(`/api/workspace/memory?${params.toString()}`);
  }

  async saveMemory(request: {
    slot?: string;
    principal?: string;
    key: string;
    value: string;
  }): Promise<{ status: string; key: string }> {
    return this.client._fetch<{ status: string; key: string }>('/api/workspace/memory', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  async removeMemory(
    key: string,
    slot = 'default',
    principal?: string
  ): Promise<{ status: string; key: string }> {
    const params = new URLSearchParams({ slot, key });
    if (principal) params.set('principal', principal);
    return this.client._fetch<{ status: string; key: string }>(`/api/workspace/memory?${params.toString()}`, {
      method: 'DELETE',
    });
  }
}

/**
 * Workflow Controller - Manage workflows, signals, hooks & step streams
 */
export class WorkflowController {
  constructor(
    private client: GoFlowClient,
    public readonly id: string
  ) {}

  async start(input: any): Promise<Workflow> {
    return this.client._fetch<Workflow>(`/api/workflows/${this.id}/start`, {
      method: 'POST',
      body: JSON.stringify({ input }),
    });
  }

  async status(): Promise<Workflow> {
    return this.client._fetch<Workflow>(`/api/workflows/${this.id}`);
  }

  async pause(): Promise<void> {
    await this.client._fetch(`/api/workflows/${this.id}/pause`, { method: 'POST' });
  }

  async resume(): Promise<void> {
    await this.client._fetch(`/api/workflows/${this.id}/resume`, { method: 'POST' });
  }

  async signal(signal: string, data: any): Promise<void> {
    await this.client._fetch(`/api/workflows/${this.id}/signal`, {
      method: 'POST',
      body: JSON.stringify({ signal, data }),
    });
  }

  async resumeHook(token: string, payload?: any): Promise<{ status: string }> {
    return this.client.resumeWorkflowHook(token, payload);
  }

  async *stream<T = any>(
    options?: { signal?: AbortSignal }
  ): AsyncGenerator<WorkflowStreamChunk<T>, void, unknown> {
    const { signal, abort } = linkAbort(options?.signal);
    try {
      const response = await this.client._doFetch(`${this.client.baseUrl}/api/workflows/${this.id}/stream`, {
        method: 'GET',
        headers: this.client._buildHeaders(),
        ...(signal ? { signal } : {}),
      });

      if (!response.ok) {
        throw await GoFlowError.fromResponse(response);
      }

      if (!response.body) {
        return;
      }

      for await (const chunk of parseSSEPayloads<WorkflowStreamChunk<T>>(response.body)) {
        yield chunk;
      }
    } finally {
      abort();
    }
  }
}

/**
 * Queue Controller - Manage job queues
 */
export class QueueController {
  constructor(private client: GoFlowClient) {}

  /**
   * Enqueue a job. `options.delay` is in milliseconds and is sent as `delay_ms`.
   */
  async enqueue(
    name: string,
    data: any,
    options: { delay?: number; priority?: number; maxRetries?: number; metadata?: Record<string, string> } = {}
  ): Promise<Job> {
    const body: Record<string, unknown> = { name, data };
    if (options.priority !== undefined) body.priority = options.priority;
    if (options.delay !== undefined) body.delay_ms = options.delay;
    if (options.maxRetries !== undefined) body.max_retries = options.maxRetries;
    if (options.metadata !== undefined) body.metadata = options.metadata;
    return this.client._fetch<Job>('/api/queue/enqueue', {
      method: 'POST',
      body: JSON.stringify(body),
    });
  }

  async get(jobId: string): Promise<Job> {
    return this.client._fetch<Job>(`/api/queue/jobs/${jobId}`);
  }

  /**
   * Re-enqueue a completed or failed job (also one that only exists in the Redis DLQ).
   * Rejects with 409 while the job is still pending or running.
   */
  async retry(jobId: string): Promise<{ status: string; id: string; job?: Job }> {
    return this.client._fetch<{ status: string; id: string; job?: Job }>(`/api/queue/jobs/${jobId}/retry`, {
      method: 'POST',
    });
  }

  async list(status?: string): Promise<Job[]> {
    const query = status ? `?status=${status}` : '';
    return this.client._fetch<Job[]>(`/api/queue/jobs${query}`);
  }

  async stats(): Promise<QueueStats> {
    return this.client._fetch<QueueStats>('/api/queue/stats');
  }

  /** Delayed jobs waiting for their run time, soonest first: `GET /api/queue/scheduled?limit=`. */
  async scheduled(limit?: number): Promise<Job[]> {
    const qs = limit !== undefined ? `?limit=${encodeURIComponent(String(limit))}` : '';
    const res = await this.client._fetch<{ jobs: Job[] }>(`/api/queue/scheduled${qs}`);
    return res.jobs;
  }
}

/**
 * DLQ Controller - Dead-letter queue inspection and recovery
 */
export class DLQController {
  constructor(private client: GoFlowClient) {}

  async list(): Promise<DLQEntry[]> {
    return this.client._fetch<DLQEntry[]>('/api/dlq');
  }

  async retry(jobId: string): Promise<{ status: string; id: string; job?: Job }> {
    return this.client._fetch<{ status: string; id: string; job?: Job }>(`/api/dlq/${jobId}/retry`, {
      method: 'POST',
    });
  }

  async retryAll(): Promise<{ status: string; count: number }> {
    return this.client._fetch<{ status: string; count: number }>('/api/dlq/retry-all', {
      method: 'POST',
    });
  }

  async purge(): Promise<{ status: string }> {
    return this.client._fetch<{ status: string }>('/api/dlq', { method: 'DELETE' });
  }
}

/**
 * Events Controller - Query execution event feed
 */
export class EventsController {
  constructor(private client: GoFlowClient) {}

  async list(options: { jobId?: string; limit?: number } = {}): Promise<EventRecord[]> {
    const params = new URLSearchParams();
    if (options.jobId) params.set('job_id', options.jobId);
    if (options.limit !== undefined) params.set('limit', String(options.limit));
    const qs = params.toString();
    return this.client._fetch<EventRecord[]>(`/api/events${qs ? `?${qs}` : ''}`);
  }
}

/**
 * Settings Controller - Manage server settings
 */
export class SettingsController {
  constructor(private client: GoFlowClient) {}

  async get(): Promise<Settings> {
    return this.client._fetch<Settings>('/api/settings');
  }

  /** Partial update: omitted fields keep their value. Resolves to the updated settings. */
  async update(settings: SettingsUpdate): Promise<Settings> {
    return this.client._fetch<Settings>('/api/settings', {
      method: 'PUT',
      body: JSON.stringify(settings),
    });
  }
}

/**
 * Channel Controller - Real-time pub/sub channels
 */
export class ChannelController {
  private handlers: Map<string, Set<EventHandler>> = new Map();
  private unlisten: (() => void) | null = null;

  constructor(
    private client: GoFlowClient,
    public readonly name: string
  ) {}

  /**
   * Subscribe to a topic (or `'*'` for every message on this channel). The client-level
   * listener is attached on the first subscription and removed after the last unsubscribe.
   */
  subscribe<T = any>(topic: string, handler: EventHandler<T>): () => void {
    if (!this.handlers.has(topic)) {
      this.handlers.set(topic, new Set());
    }
    this.handlers.get(topic)!.add(handler);
    this.ensureListening();

    return () => {
      const set = this.handlers.get(topic);
      if (!set) return;
      set.delete(handler);
      if (set.size === 0) this.handlers.delete(topic);
      if (this.handlers.size === 0) this.stopListening();
    };
  }

  /** Remove every handler and the client-level listener, and drop this channel from the client cache. */
  dispose(): void {
    this.handlers.clear();
    this.stopListening();
    this.client._releaseChannel(this.name, this);
  }

  private ensureListening(): void {
    if (this.unlisten) return;
    this.client.subscribe(`channel:${this.name}`);
    const off = this.client._on('channel.message', (event: WSEvent) => {
      if (event.data?.channel === this.name) {
        this.handlers.get(event.data.topic)?.forEach(h => h(event.data.data));
        this.handlers.get('*')?.forEach(h => h(event.data));
      }
    });
    this.unlisten = () => {
      off();
      this.client.unsubscribe(`channel:${this.name}`);
    };
  }

  private stopListening(): void {
    if (this.unlisten) {
      this.unlisten();
      this.unlisten = null;
    }
  }

  publish(topic: string, data: any): void {
    this.client._send({
      type: 'publish',
      payload: { channel: this.name, topic, data },
    });
  }
}

// ===== Shared helpers for the platform controllers =====

/** Builds `?a=1&b=2` from defined values; arrays repeat the key. Returns '' when empty. */
function queryString(params: Record<string, string | number | boolean | string[] | undefined | null>): string {
  const qs = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === '') continue;
    if (Array.isArray(value)) value.forEach((v) => qs.append(key, v));
    else qs.set(key, String(value));
  }
  const s = qs.toString();
  return s ? `?${s}` : '';
}

const enc = encodeURIComponent;

/** GET an SSE endpoint and yield each `data:` payload as JSON; closes the request when the consumer stops. */
async function* streamSSE<T>(client: GoFlowClient, path: string, external?: AbortSignal): AsyncGenerator<T, void, unknown> {
  const { signal, abort } = linkAbort(external);
  try {
    const response = await client._doFetch(`${client.baseUrl}${path}`, {
      method: 'GET',
      headers: client._buildHeaders({ Accept: 'text/event-stream' }),
      ...(signal ? { signal } : {}),
    });
    if (!response.ok) {
      throw await GoFlowError.fromResponse(response);
    }
    if (!response.body) return;
    for await (const payload of parseSSEPayloads<T>(response.body)) {
      yield payload;
    }
  } finally {
    abort();
  }
}

// ===== Tool hub types (/api/tools) =====

/** Compact tool entry returned by a tool search. */
export interface ToolSummary {
  /** Qualified name: `<source>.<tool>`. */
  name: string;
  description?: string;
  /** Argument names; required ones end with `*`. */
  args?: string[];
  read_only?: boolean;
  score?: number;
}

/** Full description of one tool, including its JSON Schema. */
export interface ToolInfo {
  name: string;
  source: string;
  description?: string;
  input_schema?: Record<string, any>;
  read_only?: boolean;
  destructive?: boolean;
}

/** One call inside a tool batch. */
export interface ToolBatchCall {
  /** Names the call so later calls can reference its output (`{"$ref": "<id>.<path>"}` or `"${<id>.<path>}"`). Defaults to c1, c2, ... */
  id?: string;
  /** Qualified tool name. */
  tool: string;
  args?: Record<string, any>;
  /** Project the output down to these paths. */
  select?: string[];
}

/** Several tool calls run in one round trip. */
export interface ToolBatchRequest {
  calls: ToolBatchCall[];
  concurrency?: number;
  max_output_bytes?: number;
  stop_on_error?: boolean;
  /** Only these call IDs appear in the result (others still run). */
  return?: string[];
}

/** Outcome of one call in a batch. */
export interface ToolCallResult {
  id: string;
  tool: string;
  ok: boolean;
  output?: any;
  error?: string;
  skipped?: boolean;
  truncated?: boolean;
  duration_ms: number;
}

/** Outcome of a tool batch. */
export interface ToolBatchResult {
  results: ToolCallResult[];
  duration_ms: number;
}

/** Limits for a code-mode script run. */
export interface ToolRunOptions {
  timeout_ms?: number;
  max_calls?: number;
  max_output_bytes?: number;
}

/** Outcome of a code-mode script run. */
export interface ToolRunResult {
  result?: any;
  logs?: string[];
  calls: number;
  truncated?: boolean;
  error?: string;
  duration_ms: number;
}

// ===== Custom tool definitions (/api/tools/definitions) =====

/** HTTP tool spec; string fields are `{{arg}}` / `{{env.NAME}}` templates. */
export interface CustomToolHTTPSpec {
  method: string;
  url: string;
  query?: Record<string, string>;
  headers?: Record<string, string>;
  body?: any;
  select?: string[];
  timeout_ms?: number;
}

/** Script tool spec, run in the code-mode sandbox with `args` bound. */
export interface CustomToolScriptSpec {
  code: string;
  timeout_ms?: number;
}

/** Body for creating or replacing a custom tool. */
export interface CustomToolInput {
  /** Lowercase snake_case, `^[a-z][a-z0-9_]{0,63}$`. */
  name: string;
  description: string;
  kind: 'http' | 'script';
  input_schema?: Record<string, any>;
  read_only?: boolean;
  destructive?: boolean;
  http?: CustomToolHTTPSpec;
  script?: CustomToolScriptSpec;
}

/** A stored custom tool definition. */
export interface CustomToolDefinition extends CustomToolInput {
  created_at: string;
  updated_at: string;
}

// ===== Upstream MCP servers (/api/mcp/servers) =====

/** Upstream MCP server config: exactly one of `command` (stdio) or `url` (Streamable HTTP). */
export interface MCPServerConfig {
  /** Namespace for the server's tools; may not contain a dot. */
  name: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  dir?: string;
  url?: string;
  headers?: Record<string, string>;
  /** A Go duration string such as `"30s"` or `"2m"`, or integer nanoseconds. Default 60s. */
  timeout?: string | number;
}

/** A connected upstream MCP server (secret headers and env values redacted). */
export interface MCPServerStatus {
  config: MCPServerConfig;
  connected: boolean;
  /** `<name> <version>` reported by the server. */
  server?: string;
  tools: number;
  error?: string;
}

// ===== Long-term memory (/api/memory) =====

/** Scope of a memory; at least one field is required for writes and bulk deletes. */
export interface MemoryScope {
  user_id?: string;
  agent_id?: string;
  run_id?: string;
  namespace?: string;
}

/** One stored memory. */
export interface MemoryItem extends MemoryScope {
  id: string;
  text: string;
  categories?: string[];
  metadata?: Record<string, any>;
  importance: number;
  hash?: string;
  created_at: string;
  updated_at: string;
  valid_from: string;
  valid_to?: string;
  superseded_by?: string;
  version_of?: string;
  version: number;
}

/** A search hit: a memory plus its ranking scores. */
export interface MemoryHit extends MemoryItem {
  score: number;
  vector_score?: number;
  keyword_score?: number;
}

/** Kind of change recorded for a memory. */
export type MemoryEventType = 'ADD' | 'UPDATE' | 'INVALIDATE' | 'DELETE' | 'NOOP';

/** One entry in a memory's history. */
export interface MemoryEvent {
  id: string;
  memory_id: string;
  event: MemoryEventType;
  old_text?: string;
  new_text?: string;
  related_id?: string;
  reason?: string;
  created_at: string;
}

/** One change made by `memory.add`. */
export interface MemoryChange {
  id: string;
  text: string;
  event: MemoryEventType;
  previous_text?: string;
  superseded_by?: string;
}

/** Body of `memory.add`: messages (or `text`) to learn from. */
export interface MemoryAddRequest extends MemoryScope {
  messages?: { role: string; content: string }[];
  /** Shorthand for one user message. */
  text?: string;
  metadata?: Record<string, any>;
  categories?: string[];
  /** Run LLM extraction; defaults to true when the server has an LLM. */
  infer?: boolean;
  importance?: number;
  valid_from?: string;
  instructions?: string;
}

/** Result of `memory.add`. Async backends set `status: 'PENDING'` and `event_id`. */
export interface MemoryAddResult {
  results: MemoryChange[];
  event_id?: string;
  status?: string;
}

/** Body of `memory.search`. */
export interface MemorySearchRequest extends MemoryScope {
  query: string;
  limit?: number;
  threshold?: number;
  /** Exact top-level metadata matches. */
  filters?: Record<string, any>;
  categories?: string[];
  as_of?: string;
  include_invalid?: boolean;
}

/** Query options of `memory.list`. */
export interface MemoryListOptions extends MemoryScope {
  categories?: string[];
  /** Exact top-level metadata matches (sent as a JSON string). */
  filters?: Record<string, any>;
  /** RFC 3339 time: list memories valid at that time. */
  as_of?: string;
  include_invalid?: boolean;
  limit?: number;
  offset?: number;
}

// ===== Traces (/api/traces) =====

/** Span kind. */
export type SpanKind = 'workflow' | 'step' | 'job' | 'agent' | 'llm' | 'tool' | 'http' | 'mission' | 'stage' | 'internal';

/** Span outcome. */
export type SpanStatus = 'running' | 'ok' | 'error' | 'cancelled';

/** One recorded span. */
export interface SpanData {
  trace_id: string;
  span_id: string;
  parent_id?: string;
  name: string;
  kind: SpanKind | string;
  status: SpanStatus | string;
  start: string;
  end?: string;
  duration_ms?: number;
  attrs?: Record<string, any>;
  events?: { time: string; name: string; attrs?: Record<string, any> }[];
  error?: string;
  input?: string;
  output?: string;
}

/** One trace in a trace search. */
export interface TraceSummary {
  trace_id: string;
  root: SpanData;
  spans: number;
  errors: number;
  running: number;
  duration_ms: number;
  kinds: (SpanKind | string)[];
}

/** A trace with all of its spans. */
export interface TraceDetail {
  trace_id: string;
  spans: SpanData[];
}

/** Filters of `traces.list`. */
export interface TraceListOptions {
  /** Root span kind. */
  kind?: SpanKind | string;
  /** Root status; `error` also matches traces with any failed span. */
  status?: SpanStatus | string;
  /** Free-text match. */
  q?: string;
  /** RFC 3339 time or a Go duration such as `15m` (that long ago). */
  since?: string;
  /** Attribute matches, sent as repeated `attr=key:value`. */
  attr?: Record<string, string>;
  /** Max traces (server caps at 1000, default 100). */
  limit?: number;
}

// ===== Schedules (/api/schedules) =====

/** A cron schedule. */
export interface Schedule {
  id: string;
  name: string;
  /** Cron expression. */
  spec: string;
  /** Human-readable target, e.g. `workflow nightly-report`. */
  target: string;
  workflow: string;
  enabled: boolean;
  next_run?: string;
  last_run?: string;
}

// ===== Factory (/api/factory/v1) =====

/** Factory risk tier: t0 (docs and tests) to t3 (needs one person's review). */
export type FactoryRiskTier = 't0' | 't1' | 't2' | 't3';

/** How agents execute a mission inside its workspace. */
export type FactoryExecutionMode = 'pipeline' | 'loop' | 'swarm' | 'foreman';

/** How verified, receipt-backed code reaches the default branch. */
export type FactoryDeliveryMode = '' | 'tiered' | 'pr' | 'release' | 'fleet' | 'dark';

/** Deterministic wrapper around any execution mode (back-pressure, budgets, stall detection). */
export interface FactoryHarnessConfig {
  backpressure_checks?: FactoryCheck[];
  max_iterations?: number;
  max_duration_seconds?: number;
  max_tokens?: number;
  stall_limit?: number;
  denied_paths?: string[];
  require_checks?: boolean;
  /** Run factory agent stages on pkg/harness.Session (tree transcripts, surgical edit, JS extensions). */
  use_coding_harness?: boolean;
  /** Safety profile when use_coding_harness is true ('safe' default, or 'yolo'). */
  coding_harness_profile?: 'safe' | 'yolo';
  /** Extra directories containing *.js extensions loaded into factory coding harness stages. */
  coding_harness_extensions?: string[];
  /** Optional directory outside the git worktree for persisting per-stage JSONL tree transcripts. */
  coding_harness_session_dir?: string;
}

/** Single-thread Agentic Loop ("Ralph loop" / "dark loop") settings. */
export interface FactoryLoopConfig {
  max_iterations?: number;
  max_duration_seconds?: number;
  max_tokens?: number;
  stall_window?: number;
  auto_commit_each_step?: boolean;
  skip_review_stages?: boolean;
}

/** Dynamic peer-to-peer Agent Swarm settings. */
export interface FactorySwarmConfig {
  initial_roles?: string[];
  max_peers?: number;
  max_rounds?: number;
  consensus_threshold?: number;
  allow_dynamic_spawn?: boolean;
}

/** Hierarchical Foreman / Orchestrator pipeline settings. */
export interface FactoryForemanConfig {
  specialists?: string[];
  max_subtasks?: number;
  max_reassignments?: number;
  parallel_read_only?: boolean;
}

/** Blast-radius guardrails for zero-human Fleet Factory auto-merges. */
export interface FactoryFleetPolicy {
  allowed_labels?: string[];
  allowed_paths?: string[];
  denied_paths?: string[];
  max_files_changed?: number;
  max_lines_changed?: number;
  max_tier?: FactoryRiskTier;
}

/** Dark Factory (zero-human spec-to-production) settings and comprehension-debt guardrails. */
export interface FactoryDarkPolicy {
  acknowledge_risk: boolean;
  allow_t3_auto_merge?: boolean;
  max_debt_lines?: number;
  pause_on_debt_threshold?: boolean;
}

/** Telemetry-driven meta-agent optimization settings. */
export interface FactorySelfImprovementConfig {
  enabled: boolean;
  auto_apply?: boolean;
  min_missions?: number;
  failure_rate_threshold?: number;
}

/** Deterministic git diff metrics captured for Harness, Fleet, and Dark Factory checks. */
export interface FactoryDiffStats {
  files_changed: number;
  lines_added: number;
  lines_deleted: number;
  changed_paths?: string[];
}

/** One cycle inside an Agent Harness. */
export interface FactoryHarnessIteration {
  number: number;
  summary?: string;
  passed: boolean;
  checks?: { name: string; status: 'pass' | 'fail' | 'error' | 'skipped'; duration_ms: number; output_tail: string }[];
  fingerprint?: string;
  tokens_used?: number;
  duration_ms?: number;
}

/** Summary of a harness-wrapped execution run. */
export interface FactoryHarnessReport {
  mode: FactoryExecutionMode;
  iterations: number;
  passed: boolean;
  stop_reason: string;
  stall_count?: number;
  tokens_used: number;
  duration_ms: number;
  diff_stats: FactoryDiffStats;
  policy_errors?: string[];
  history?: FactoryHarnessIteration[];
  completed_at: string;
}

/** Unreviewed code shipped under Dark Factory mode. */
export interface FactoryComprehensionDebt {
  unreviewed_merges: number;
  unreviewed_lines: number;
  unreviewed_files: number;
  unreviewed_t3: number;
  last_audited_at?: string;
  last_shipped_at?: string;
  warning_active?: boolean;
}

export interface FactorySwarmPeer {
  id: string;
  role: string;
  write: boolean;
  spawned_by?: string;
  objective?: string;
  status: string;
  created_at: string;
}

export interface FactorySwarmMessage {
  seq: number;
  round: number;
  from: string;
  role: string;
  kind: string;
  content: string;
  created_at: string;
}

export interface FactorySwarmProposal {
  id: string;
  author: string;
  summary: string;
  votes: Record<string, string>;
  created_at: string;
}

export interface FactorySwarmSubtask {
  id: string;
  title: string;
  created_by: string;
  claimed_by?: string;
  status: string;
}

export interface FactorySwarmSummary {
  rounds: number;
  peers: FactorySwarmPeer[];
  messages: FactorySwarmMessage[];
  proposals?: FactorySwarmProposal[];
  subtasks?: FactorySwarmSubtask[];
  winning_proposal?: string;
  converged: boolean;
}

export interface FactoryForemanSubtask {
  id: string;
  title: string;
  role: string;
  instructions: string;
  depends_on?: string[];
  write: boolean;
}

export interface FactoryForemanPlan {
  summary: string;
  subtasks: FactoryForemanSubtask[];
}

export interface FactoryForemanHandoff {
  subtask_id: string;
  title: string;
  role: string;
  passed: boolean;
  summary: string;
  artifacts?: string[];
  blocking_issues?: string[];
  completed_at: string;
}

export interface FactoryForemanSummary {
  plan: FactoryForemanPlan;
  handoffs: FactoryForemanHandoff[];
  reassignments: number;
  passed: boolean;
}

export type FactoryTriggerKind = 'ci_failure' | 'error_log' | 'security_alert' | 'sentinel_alert' | 'custom';

export interface FactoryTriggerRule {
  id: string;
  project_id: string;
  name: string;
  kind: FactoryTriggerKind;
  enabled: boolean;
  branch_filter?: string;
  severity_filter?: string[];
  execution_mode?: FactoryExecutionMode;
  risk_tier?: FactoryRiskTier;
  priority?: FactoryPriority;
  labels?: string[];
  cooldown_seconds?: number;
  max_concurrent?: number;
  auto_start: boolean;
  created_at: string;
  updated_at: string;
}

export interface FactoryTriggerRuleInput {
  name: string;
  kind: FactoryTriggerKind;
  enabled?: boolean;
  branch_filter?: string;
  severity_filter?: string[];
  execution_mode?: FactoryExecutionMode;
  risk_tier?: FactoryRiskTier;
  priority?: FactoryPriority;
  labels?: string[];
  cooldown_seconds?: number;
  max_concurrent?: number;
  auto_start?: boolean;
}

export interface FactorySystemEvent {
  kind: FactoryTriggerKind;
  source?: string;
  fingerprint?: string;
  title: string;
  summary?: string;
  severity?: string;
  branch?: string;
  commit_sha?: string;
  logs?: string;
  url?: string;
  labels?: string[];
  metadata?: Record<string, unknown>;
  occurred_at?: string;
}

export interface FactoryTriggerResult {
  matched: boolean;
  deduplicated?: boolean;
  throttled?: boolean;
  reason?: string;
  rule_id?: string;
  fingerprint?: string;
  work_order?: FactoryWorkOrder;
  mission?: FactoryMission;
}

export type FactoryReleaseStatus =
  | 'planning' | 'building' | 'staging' | 'awaiting_approval' | 'promoted' | 'rejected' | 'failed';

export interface FactoryRelease {
  id: string;
  key: string;
  project_id: string;
  name: string;
  description?: string;
  branch: string;
  base_sha?: string;
  head_sha?: string;
  merge_sha?: string;
  staging_url?: string;
  work_order_ids: string[];
  mission_ids?: string[];
  status: FactoryReleaseStatus;
  receipt_id?: string;
  approval_id?: string;
  approved_by?: string;
  comment?: string;
  error?: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
  promoted_at?: string;
}

export interface FactoryReleaseInput {
  name: string;
  description?: string;
  staging_url?: string;
  work_order_ids: string[];
  created_by?: string;
}

export interface FactoryStageTelemetry {
  stage: string;
  runs: number;
  passed: number;
  failed: number;
  errors: number;
  failure_rate: number;
  avg_duration_ms: number;
}

export interface FactoryTelemetryReport {
  project_id: string;
  total_missions: number;
  merged_missions: number;
  blocked_missions: number;
  active_missions: number;
  merge_rate: number;
  failure_rate: number;
  avg_qa_failures: number;
  avg_tokens_per_run: number;
  bottleneck_stage?: string;
  top_block_reasons?: string[];
  stages: FactoryStageTelemetry[];
  comprehension_debt?: FactoryComprehensionDebt;
  generated_at: string;
}

export type FactoryOptimizationKind = 'prompt_update' | 'execution_mode' | 'harness_tuning' | 'guardrail_update';
export type FactoryOptimizationStatus = 'pending' | 'applied' | 'rolled_back' | 'rejected';

export interface FactoryOptimizationProposal {
  id: string;
  project_id: string;
  kind: FactoryOptimizationKind;
  title: string;
  rationale: string;
  status: FactoryOptimizationStatus;
  target_role?: string;
  prompt_append?: string;
  execution_mode?: FactoryExecutionMode;
  max_iterations?: number;
  stall_limit?: number;
  denied_paths?: string[];
  previous_state?: FactoryProjectSettings;
  baseline_failure_rate?: number;
  created_at: string;
  applied_at?: string;
  rolled_back_at?: string;
}

export interface FactoryProposeOptimizationsResponse {
  optimizations: FactoryOptimizationProposal[];
  telemetry: FactoryTelemetryReport;
}

/** A project's repository. */
export interface FactoryRepo {
  provider: 'github' | 'local';
  owner?: string;
  name?: string;
  path?: string;
  default_branch: string;
}

/** A required QA gate check. */
export interface FactoryCheck {
  name: string;
  command: string;
  timeout_seconds?: number;
}

/** How the factory works on a project. */
export interface FactoryProjectSettings {
  checks: FactoryCheck[];
  auto_merge_tiers: FactoryRiskTier[];
  shell_allow: string[];
  model?: string;
  simulated: boolean;
  execution_mode?: FactoryExecutionMode;
  delivery_mode?: FactoryDeliveryMode;
  harness?: FactoryHarnessConfig;
  loop?: FactoryLoopConfig;
  swarm?: FactorySwarmConfig;
  foreman?: FactoryForemanConfig;
  fleet?: FactoryFleetPolicy;
  dark?: FactoryDarkPolicy;
  self_improvement?: FactorySelfImprovementConfig;
  role_prompt_overrides?: Record<string, string>;
}

/** A repository the factory works on. */
export interface FactoryProject {
  id: string;
  key: string;
  name: string;
  description?: string;
  repo: FactoryRepo;
  settings: FactoryProjectSettings;
  created_at: string;
  updated_at: string;
}

/** Body of `factory.projects.create`. */
export interface FactoryProjectInput {
  /** `^[A-Z][A-Z0-9]{1,9}$`. */
  key: string;
  name: string;
  description?: string;
  repo: Partial<FactoryRepo> & { provider: 'github' | 'local' };
  settings?: Partial<FactoryProjectSettings>;
}

/** Body of `factory.projects.update`; omitted fields are kept. The key never changes. */
export interface FactoryProjectPatch {
  name?: string;
  description?: string;
  repo?: Partial<FactoryRepo> & { provider: 'github' | 'local' };
  settings?: Partial<FactoryProjectSettings>;
}

/** Work order status. */
export type FactoryWorkOrderStatus =
  | 'new' | 'approved' | 'ready' | 'planning' | 'in_mission' | 'in_review' | 'done' | 'blocked' | 'cancelled';

/** Work order priority. */
export type FactoryPriority = 'critical' | 'high' | 'normal' | 'low';

/** Who works a work order. */
export interface FactoryAssignee {
  type: 'agent' | 'person';
  id: string;
}

/** One piece of work. */
export interface FactoryWorkOrder {
  id: string;
  key: string;
  project_id: string;
  title: string;
  description: string;
  acceptance_criteria: string[];
  risk_tier: FactoryRiskTier;
  priority: FactoryPriority;
  labels: string[];
  status: FactoryWorkOrderStatus;
  blocked_reason?: string;
  blocked_from_status?: FactoryWorkOrderStatus;
  assignee: FactoryAssignee;
  mission_ids: string[];
  execution_mode?: FactoryExecutionMode;
  release_id?: string;
  trigger_id?: string;
  created_by?: string;
  created_at: string;
  updated_at: string;
}

/** Body of `factory.workOrders.create`. */
export interface FactoryWorkOrderInput {
  title: string;
  description?: string;
  acceptance_criteria?: string[];
  risk_tier?: FactoryRiskTier;
  priority?: FactoryPriority;
  labels?: string[];
  status?: FactoryWorkOrderStatus;
  assignee?: FactoryAssignee;
  execution_mode?: FactoryExecutionMode;
  release_id?: string;
  created_by?: string;
}

/** Body of `factory.workOrders.update`; `blocked_reason` is required when `status` is `blocked`. */
export interface FactoryWorkOrderPatch {
  title?: string;
  description?: string;
  acceptance_criteria?: string[];
  risk_tier?: FactoryRiskTier;
  priority?: FactoryPriority;
  labels?: string[];
  assignee?: FactoryAssignee;
  execution_mode?: FactoryExecutionMode;
  status?: FactoryWorkOrderStatus;
  blocked_reason?: string;
}

/** Mission status. */
export type FactoryMissionStatus =
  | 'draft' | 'planning' | 'in_progress' | 'awaiting_review' | 'changes_requested' | 'merge_queued' | 'merged' | 'blocked' | 'cancelled';

/** One mission stage (plan, implement, validate, critic, qa, merge). */
export interface FactoryStage {
  name: string;
  status: 'pending' | 'running' | 'passed' | 'failed' | 'error' | 'skipped' | 'waiting' | 'cancelled';
  attempts: number;
  role: string;
  started_at?: string;
  finished_at?: string;
  summary?: string;
  error?: string;
  trace_id?: string;
  span_id?: string;
}

/** The merge decision's outcome. */
export interface FactoryMergeDecision {
  tier: FactoryRiskTier;
  decision: 'auto_merge' | 'needs_approval' | 'blocked';
  reason: string;
  mismatches?: string[];
  decided_at: string;
}

/** One run of a work order through the loop. */
export interface FactoryMission {
  id: string;
  key: string;
  project_id: string;
  work_order_id: string;
  status: FactoryMissionStatus;
  blocked_reason?: string;
  blocked_from_status?: FactoryMissionStatus;
  risk_tier: FactoryRiskTier;
  attempt: number;
  qa_failures: number;
  branch: string;
  base_sha?: string;
  head_sha?: string;
  pr?: { number: number; url: string };
  stages: FactoryStage[];
  receipt_id?: string;
  merge_decision?: FactoryMergeDecision;
  merge_sha?: string;
  run_id?: string;
  trace_id?: string;
  usage: { tokens_in: number; tokens_out: number };
  workspace?: string;
  plan?: { summary: string; steps?: string[]; files?: string[] };
  execution_mode?: FactoryExecutionMode;
  delivery_mode?: FactoryDeliveryMode;
  release_id?: string;
  trigger_id?: string;
  target_branch?: string;
  diff_stats?: FactoryDiffStats;
  harness_report?: FactoryHarnessReport;
  swarm_summary?: FactorySwarmSummary;
  foreman_summary?: FactoryForemanSummary;
  created_at: string;
  updated_at: string;
  finished_at?: string;
}

/** The QA gate's signed statement of what was checked on one head commit. */
export interface FactoryReceipt {
  id: string;
  mission_id: string;
  repo: string;
  branch: string;
  head_sha: string;
  checks: { name: string; status: 'pass' | 'fail' | 'error' | 'skipped'; duration_ms: number; output_tail: string }[];
  verdict: 'pass' | 'fail';
  created_at: string;
  key_id: string;
  signature: string;
}

/** Result of `factory.receipts.verify`. */
export interface FactoryVerifyResult {
  valid: boolean;
  reason: string;
}

/** The receipt signing key's public half. */
export interface FactoryKeyInfo {
  key_id: string;
  algorithm: string;
  /** Raw Ed25519 public key, base64. */
  public_key: string;
  public_key_pem: string;
}

/** Approval state. */
export type FactoryApprovalStatus = 'pending' | 'approved' | 'rejected' | 'cancelled';

/** A person's decision the merge waits for. */
export interface FactoryApproval {
  id: string;
  mission_id: string;
  project_id: string;
  work_order_id: string;
  kind: string;
  status: FactoryApprovalStatus;
  requested_at: string;
  decided_by?: string;
  decided_at?: string;
  comment?: string;
  receipt_id: string;
  head_sha: string;
}

/** Body of approve/reject; `decided_by` must name a person. */
export interface FactoryApprovalDecision {
  decided_by: string;
  comment?: string;
}

/** Factory summary counts. */
export interface FactoryStats {
  work_orders: Partial<Record<FactoryWorkOrderStatus, number>>;
  missions: Partial<Record<FactoryMissionStatus, number>>;
  pending_approvals: number;
  merged_last_24h: number;
  merged_last_7d: number;
  throughput_per_day_7d: number;
  generated_at: string;
}

/** One factory state change from the event stream. */
export interface FactoryEvent {
  seq: number;
  /** e.g. `mission.updated`, `approval.requested`. */
  type: string;
  at: string;
  project_id?: string;
  work_order_id?: string;
  mission_id?: string;
  data?: any;
}

// ===== Platform controllers =====

/**
 * Tool hub - search, describe and call every tool the server exposes (`/api/tools`).
 * Requires the server's MCP/tool platform to be enabled.
 */
export class ToolsController {
  /** Custom tool definitions (`/api/tools/definitions`). */
  readonly definitions: CustomToolsController;

  constructor(private client: GoFlowClient) {
    this.definitions = new CustomToolsController(client);
  }

  /** List tools, optionally ranked by a search query: `GET /api/tools?q=&limit=`. */
  async list(options: { q?: string; limit?: number } = {}): Promise<ToolSummary[]> {
    const res = await this.client._fetch<{ tools: ToolSummary[] }>(`/api/tools${queryString({ q: options.q, limit: options.limit })}`);
    return res.tools;
  }

  /** Search tools by query: shorthand for `list({ q, limit })`. */
  async search(query: string, limit?: number): Promise<ToolSummary[]> {
    return this.list({ q: query, limit });
  }

  /** Describe one tool with its full input schema: `GET /api/tools/{name}`. */
  async get(name: string): Promise<ToolInfo> {
    return this.client._fetch<ToolInfo>(`/api/tools/${enc(name)}`);
  }

  /** Call one tool and resolve to its output: `POST /api/tools/{name}/call`. */
  async call<T = any>(name: string, args: Record<string, any> = {}): Promise<T> {
    const res = await this.client._fetch<{ output: T }>(`/api/tools/${enc(name)}/call`, {
      method: 'POST',
      body: JSON.stringify(args),
    });
    return res.output;
  }

  /** Run several tool calls in one round trip: `POST /api/tools/batch`. */
  async batch(request: ToolBatchRequest): Promise<ToolBatchResult> {
    return this.client._fetch<ToolBatchResult>('/api/tools/batch', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  /** Run a code-mode script against the tool API: `POST /api/tools/run` (501 when code mode is off). */
  async run(code: string, options: ToolRunOptions = {}): Promise<ToolRunResult> {
    return this.client._fetch<ToolRunResult>('/api/tools/run', {
      method: 'POST',
      body: JSON.stringify({ code, ...options }),
    });
  }
}

/**
 * Custom tool definitions - user-defined HTTP and script tools (`/api/tools/definitions`).
 * New tools are callable right away as `custom.<name>`.
 */
export class CustomToolsController {
  constructor(private client: GoFlowClient) {}

  /** List custom tool definitions. */
  async list(): Promise<CustomToolDefinition[]> {
    const res = await this.client._fetch<{ tools: CustomToolDefinition[] }>('/api/tools/definitions');
    return res.tools;
  }

  /** Create a custom tool (409 when the name is taken). */
  async create(definition: CustomToolInput): Promise<CustomToolDefinition> {
    return this.client._fetch<CustomToolDefinition>('/api/tools/definitions', {
      method: 'POST',
      body: JSON.stringify(definition),
    });
  }

  /** Get one custom tool definition. */
  async get(name: string): Promise<CustomToolDefinition> {
    return this.client._fetch<CustomToolDefinition>(`/api/tools/definitions/${enc(name)}`);
  }

  /** Replace a custom tool definition. */
  async update(name: string, definition: CustomToolInput): Promise<CustomToolDefinition> {
    return this.client._fetch<CustomToolDefinition>(`/api/tools/definitions/${enc(name)}`, {
      method: 'PUT',
      body: JSON.stringify(definition),
    });
  }

  /** Delete a custom tool. */
  async delete(name: string): Promise<{ status: string }> {
    return this.client._fetch<{ status: string }>(`/api/tools/definitions/${enc(name)}`, { method: 'DELETE' });
  }

  /** Call a custom tool with arguments and resolve to its output. */
  async test<T = any>(name: string, args: Record<string, any> = {}): Promise<T> {
    const res = await this.client._fetch<{ output: T }>(`/api/tools/definitions/${enc(name)}/test`, {
      method: 'POST',
      body: JSON.stringify(args),
    });
    return res.output;
  }
}

/**
 * MCP Controller - Attach and detach upstream MCP servers (`/api/mcp/servers`).
 */
export class MCPController {
  constructor(private client: GoFlowClient) {}

  /** List connected upstream MCP servers (secrets redacted). */
  async listServers(): Promise<MCPServerStatus[]> {
    const res = await this.client._fetch<{ servers: MCPServerStatus[] }>('/api/mcp/servers');
    return res.servers;
  }

  /** Attach an upstream MCP server; 409 when the name exists, 502 when it cannot connect. */
  async addServer(config: MCPServerConfig): Promise<MCPServerStatus | { name: string }> {
    return this.client._fetch<MCPServerStatus | { name: string }>('/api/mcp/servers', {
      method: 'POST',
      body: JSON.stringify(config),
    });
  }

  /** Detach an upstream MCP server. */
  async removeServer(name: string): Promise<{ status: string; name: string }> {
    return this.client._fetch<{ status: string; name: string }>(`/api/mcp/servers/${enc(name)}`, { method: 'DELETE' });
  }
}

/**
 * Memory Controller - Long-term memory (`/api/memory`).
 */
export class MemoryController {
  constructor(private client: GoFlowClient) {}

  /** Remember messages or text; resolves to the changes made. */
  async add(request: MemoryAddRequest): Promise<MemoryAddResult> {
    return this.client._fetch<MemoryAddResult>('/api/memory/memories', {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  /** List memories in a scope (current ones unless `as_of` / `include_invalid`). */
  async list(options: MemoryListOptions = {}): Promise<MemoryItem[]> {
    const qs = queryString({
      user_id: options.user_id,
      agent_id: options.agent_id,
      run_id: options.run_id,
      namespace: options.namespace,
      category: options.categories,
      filters: options.filters ? JSON.stringify(options.filters) : undefined,
      as_of: options.as_of,
      include_invalid: options.include_invalid,
      limit: options.limit,
      offset: options.offset,
    });
    const res = await this.client._fetch<{ results: MemoryItem[] }>(`/api/memory/memories${qs}`);
    return res.results;
  }

  /** Delete every memory in a scope (at least one scope field is required). */
  async deleteAll(scope: MemoryScope): Promise<{ deleted: boolean }> {
    const qs = queryString({ user_id: scope.user_id, agent_id: scope.agent_id, run_id: scope.run_id, namespace: scope.namespace });
    return this.client._fetch<{ deleted: boolean }>(`/api/memory/memories${qs}`, { method: 'DELETE' });
  }

  /** Get one memory. */
  async get(id: string): Promise<MemoryItem> {
    return this.client._fetch<MemoryItem>(`/api/memory/memories/${enc(id)}`);
  }

  /** Change a memory's text and/or metadata (at least one is required). */
  async update(id: string, update: { text?: string; metadata?: Record<string, any> }): Promise<MemoryItem> {
    return this.client._fetch<MemoryItem>(`/api/memory/memories/${enc(id)}`, {
      method: 'PUT',
      body: JSON.stringify(update),
    });
  }

  /** Delete one memory. */
  async delete(id: string): Promise<{ deleted: boolean }> {
    return this.client._fetch<{ deleted: boolean }>(`/api/memory/memories/${enc(id)}`, { method: 'DELETE' });
  }

  /** A memory's change history. */
  async history(id: string): Promise<MemoryEvent[]> {
    const res = await this.client._fetch<{ results: MemoryEvent[] }>(`/api/memory/memories/${enc(id)}/history`);
    return res.results;
  }

  /** Find the memories most relevant to a query. */
  async search(request: MemorySearchRequest): Promise<MemoryHit[]> {
    const res = await this.client._fetch<{ results: MemoryHit[] }>('/api/memory/search', {
      method: 'POST',
      body: JSON.stringify(request),
    });
    return res.results;
  }
}

/**
 * Traces Controller - Search traces, read span trees and stream spans (`/api/traces`).
 */
export class TracesController {
  constructor(private client: GoFlowClient) {}

  /** Search trace summaries, newest first. */
  async list(options: TraceListOptions = {}): Promise<TraceSummary[]> {
    const attr = options.attr ? Object.entries(options.attr).map(([k, v]) => `${k}:${v}`) : undefined;
    const qs = queryString({ kind: options.kind, status: options.status, q: options.q, since: options.since, attr, limit: options.limit });
    const res = await this.client._fetch<{ traces: TraceSummary[] }>(`/api/traces${qs}`);
    return res.traces;
  }

  /** Get one trace with all of its spans. */
  async get(traceId: string): Promise<TraceDetail> {
    return this.client._fetch<TraceDetail>(`/api/traces/${enc(traceId)}`);
  }

  /** Get one span. */
  async span(traceId: string, spanId: string): Promise<SpanData> {
    return this.client._fetch<SpanData>(`/api/traces/${enc(traceId)}/spans/${enc(spanId)}`);
  }

  /**
   * Stream spans as they start and end (`GET /api/traces/stream`). With `trace_id`, the spans
   * already recorded for that trace are replayed first. Break out of the loop to close it.
   */
  stream(options: { trace_id?: string; kind?: SpanKind | string; signal?: AbortSignal } = {}): AsyncGenerator<SpanData, void, unknown> {
    const qs = queryString({ trace_id: options.trace_id, kind: options.kind });
    return streamSSE<SpanData>(this.client, `/api/traces/stream${qs}`, options.signal);
  }
}

/**
 * Schedules Controller - Cron schedules (`/api/schedules`).
 */
export class SchedulesController {
  constructor(private client: GoFlowClient) {}

  /** List cron schedules; throws a 404 GoFlowError when the server runs no cron scheduler. */
  async list(): Promise<Schedule[]> {
    const res = await this.client._fetch<{ schedules: Schedule[] }>('/api/schedules');
    return res.schedules;
  }
}

const FACTORY_V1 = '/api/factory/v1';

/** Factory projects (`/api/factory/v1/projects`). */
export class FactoryProjectsController {
  constructor(private client: GoFlowClient) {}

  /** List projects. */
  async list(): Promise<FactoryProject[]> {
    const res = await this.client._fetch<{ projects: FactoryProject[] }>(`${FACTORY_V1}/projects`);
    return res.projects;
  }

  /** Create a project. */
  async create(input: FactoryProjectInput): Promise<FactoryProject> {
    return this.client._fetch<FactoryProject>(`${FACTORY_V1}/projects`, { method: 'POST', body: JSON.stringify(input) });
  }

  /** Get a project. */
  async get(id: string): Promise<FactoryProject> {
    return this.client._fetch<FactoryProject>(`${FACTORY_V1}/projects/${enc(id)}`);
  }

  /** Change a project (PATCH); omitted fields are kept. */
  async update(id: string, patch: FactoryProjectPatch): Promise<FactoryProject> {
    return this.client._fetch<FactoryProject>(`${FACTORY_V1}/projects/${enc(id)}`, { method: 'PATCH', body: JSON.stringify(patch) });
  }

  /** Delete a project (the server answers 204). */
  async delete(id: string): Promise<void> {
    await this.client._fetch<void>(`${FACTORY_V1}/projects/${enc(id)}`, { method: 'DELETE' });
  }
}

/** Factory work orders. */
export class FactoryWorkOrdersController {
  constructor(private client: GoFlowClient) {}

  /** List a project's work orders; `status` may list several, comma-separated. */
  async list(projectId: string, options: { status?: string; q?: string } = {}): Promise<FactoryWorkOrder[]> {
    const qs = queryString({ status: options.status, q: options.q });
    const res = await this.client._fetch<{ work_orders: FactoryWorkOrder[] }>(`${FACTORY_V1}/projects/${enc(projectId)}/work-orders${qs}`);
    return res.work_orders;
  }

  /** Create a work order in a project. */
  async create(projectId: string, input: FactoryWorkOrderInput): Promise<FactoryWorkOrder> {
    return this.client._fetch<FactoryWorkOrder>(`${FACTORY_V1}/projects/${enc(projectId)}/work-orders`, {
      method: 'POST',
      body: JSON.stringify(input),
    });
  }

  /** Get a work order. */
  async get(id: string): Promise<FactoryWorkOrder> {
    return this.client._fetch<FactoryWorkOrder>(`${FACTORY_V1}/work-orders/${enc(id)}`);
  }

  /** Change a work order (PATCH); status changes are checked against the state machine. */
  async update(id: string, patch: FactoryWorkOrderPatch): Promise<FactoryWorkOrder> {
    return this.client._fetch<FactoryWorkOrder>(`${FACTORY_V1}/work-orders/${enc(id)}`, { method: 'PATCH', body: JSON.stringify(patch) });
  }

  /** Start a mission for a work order; resolves to the new mission. */
  async start(id: string): Promise<FactoryMission> {
    const res = await this.client._fetch<{ mission: FactoryMission }>(`${FACTORY_V1}/work-orders/${enc(id)}/start`, { method: 'POST' });
    return res.mission;
  }
}

/** Factory missions. */
export class FactoryMissionsController {
  constructor(private client: GoFlowClient) {}

  /** List missions, optionally filtered. */
  async list(options: { project_id?: string; status?: string; work_order_id?: string } = {}): Promise<FactoryMission[]> {
    const qs = queryString({ project_id: options.project_id, status: options.status, work_order_id: options.work_order_id });
    const res = await this.client._fetch<{ missions: FactoryMission[] }>(`${FACTORY_V1}/missions${qs}`);
    return res.missions;
  }

  /** Get a mission. */
  async get(id: string): Promise<FactoryMission> {
    return this.client._fetch<FactoryMission>(`${FACTORY_V1}/missions/${enc(id)}`);
  }

  /** Cancel a mission, with an optional reason. */
  async cancel(id: string, reason?: string): Promise<FactoryMission> {
    return this.client._fetch<FactoryMission>(`${FACTORY_V1}/missions/${enc(id)}/cancel`, {
      method: 'POST',
      ...(reason !== undefined ? { body: JSON.stringify({ reason }) } : {}),
    });
  }

  /** Retry a blocked or cancelled mission. */
  async retry(id: string): Promise<FactoryMission> {
    return this.client._fetch<FactoryMission>(`${FACTORY_V1}/missions/${enc(id)}/retry`, { method: 'POST' });
  }
}

/** Factory QA receipts. */
export class FactoryReceiptsController {
  constructor(private client: GoFlowClient) {}

  /** Get a receipt. */
  async get(id: string): Promise<FactoryReceipt> {
    return this.client._fetch<FactoryReceipt>(`${FACTORY_V1}/receipts/${enc(id)}`);
  }

  /** Verify a receipt's signature, and that it is for `headSha` (or its mission's current head). */
  async verify(receipt: FactoryReceipt, headSha?: string): Promise<FactoryVerifyResult> {
    return this.client._fetch<FactoryVerifyResult>(`${FACTORY_V1}/receipts/verify`, {
      method: 'POST',
      body: JSON.stringify(headSha ? { receipt, head_sha: headSha } : { receipt }),
    });
  }
}

/** Factory approvals (t3 reviews). */
export class FactoryApprovalsController {
  constructor(private client: GoFlowClient) {}

  /** List approvals, oldest first, optionally by status. */
  async list(status?: FactoryApprovalStatus): Promise<FactoryApproval[]> {
    const res = await this.client._fetch<{ approvals: FactoryApproval[] }>(`${FACTORY_V1}/approvals${queryString({ status })}`);
    return res.approvals;
  }

  /** Get an approval. */
  async get(id: string): Promise<FactoryApproval> {
    return this.client._fetch<FactoryApproval>(`${FACTORY_V1}/approvals/${enc(id)}`);
  }

  /** Approve; `decided_by` must name a person. */
  async approve(id: string, decision: FactoryApprovalDecision): Promise<FactoryApproval> {
    return this.client._fetch<FactoryApproval>(`${FACTORY_V1}/approvals/${enc(id)}/approve`, {
      method: 'POST',
      body: JSON.stringify(decision),
    });
  }

  /** Reject; `decided_by` must name a person. */
  async reject(id: string, decision: FactoryApprovalDecision): Promise<FactoryApproval> {
    return this.client._fetch<FactoryApproval>(`${FACTORY_V1}/approvals/${enc(id)}/reject`, {
      method: 'POST',
      body: JSON.stringify(decision),
    });
  }
}

/** Event-driven / Self-Healing CI triggers (`/api/factory/v1/projects/{id}/triggers`). */
export class FactoryTriggersController {
  constructor(private client: GoFlowClient) {}

  async list(projectId: string): Promise<FactoryTriggerRule[]> {
    const res = await this.client._fetch<{ triggers: FactoryTriggerRule[] }>(
      `${FACTORY_V1}/projects/${enc(projectId)}/triggers`
    );
    return res.triggers;
  }

  async create(projectId: string, input: FactoryTriggerRuleInput): Promise<FactoryTriggerRule> {
    return this.client._fetch<FactoryTriggerRule>(`${FACTORY_V1}/projects/${enc(projectId)}/triggers`, {
      method: 'POST',
      body: JSON.stringify(input),
    });
  }

  async delete(id: string): Promise<void> {
    await this.client._fetch<void>(`${FACTORY_V1}/triggers/${enc(id)}`, { method: 'DELETE' });
  }

  async ingest(projectId: string, event: FactorySystemEvent): Promise<FactoryTriggerResult> {
    return this.client._fetch<FactoryTriggerResult>(`${FACTORY_V1}/projects/${enc(projectId)}/events/ingest`, {
      method: 'POST',
      body: JSON.stringify(event),
    });
  }
}

/** Release Factory batches (`/api/factory/v1/projects/{id}/releases`, `/api/factory/v1/releases/{id}`). */
export class FactoryReleasesController {
  constructor(private client: GoFlowClient) {}

  async list(projectId: string): Promise<FactoryRelease[]> {
    const res = await this.client._fetch<{ releases: FactoryRelease[] }>(
      `${FACTORY_V1}/projects/${enc(projectId)}/releases`
    );
    return res.releases;
  }

  async create(projectId: string, input: FactoryReleaseInput): Promise<FactoryRelease> {
    return this.client._fetch<FactoryRelease>(`${FACTORY_V1}/projects/${enc(projectId)}/releases`, {
      method: 'POST',
      body: JSON.stringify(input),
    });
  }

  async get(id: string): Promise<FactoryRelease> {
    return this.client._fetch<FactoryRelease>(`${FACTORY_V1}/releases/${enc(id)}`);
  }

  async start(id: string): Promise<FactoryRelease> {
    return this.client._fetch<FactoryRelease>(`${FACTORY_V1}/releases/${enc(id)}/start`, { method: 'POST' });
  }

  async assemble(id: string): Promise<FactoryRelease> {
    return this.client._fetch<FactoryRelease>(`${FACTORY_V1}/releases/${enc(id)}/assemble`, { method: 'POST' });
  }

  async approve(id: string, decision: FactoryApprovalDecision): Promise<FactoryRelease> {
    return this.client._fetch<FactoryRelease>(`${FACTORY_V1}/releases/${enc(id)}/approve`, {
      method: 'POST',
      body: JSON.stringify(decision),
    });
  }

  async reject(id: string, decision: FactoryApprovalDecision): Promise<FactoryRelease> {
    return this.client._fetch<FactoryRelease>(`${FACTORY_V1}/releases/${enc(id)}/reject`, {
      method: 'POST',
      body: JSON.stringify(decision),
    });
  }
}

/** Self-Improving Factory optimization proposals (`/api/factory/v1/projects/{id}/optimizations`). */
export class FactoryOptimizationsController {
  constructor(private client: GoFlowClient) {}

  async list(projectId: string): Promise<FactoryOptimizationProposal[]> {
    const res = await this.client._fetch<{ optimizations: FactoryOptimizationProposal[] }>(
      `${FACTORY_V1}/projects/${enc(projectId)}/optimizations`
    );
    return res.optimizations;
  }

  async propose(projectId: string): Promise<FactoryProposeOptimizationsResponse> {
    return this.client._fetch<FactoryProposeOptimizationsResponse>(
      `${FACTORY_V1}/projects/${enc(projectId)}/optimizations`,
      { method: 'POST' }
    );
  }

  async apply(id: string): Promise<FactoryOptimizationProposal> {
    return this.client._fetch<FactoryOptimizationProposal>(`${FACTORY_V1}/optimizations/${enc(id)}/apply`, {
      method: 'POST',
    });
  }

  async rollback(id: string): Promise<FactoryOptimizationProposal> {
    return this.client._fetch<FactoryOptimizationProposal>(`${FACTORY_V1}/optimizations/${enc(id)}/rollback`, {
      method: 'POST',
    });
  }
}

/**
 * Factory Controller - Software factory projects, work orders, missions, receipts,
 * approvals, triggers, releases, telemetry, optimizations, and comprehension debt (`/api/factory/v1`).
 */
export class FactoryController {
  readonly projects: FactoryProjectsController;
  readonly workOrders: FactoryWorkOrdersController;
  readonly missions: FactoryMissionsController;
  readonly receipts: FactoryReceiptsController;
  readonly approvals: FactoryApprovalsController;
  readonly triggers: FactoryTriggersController;
  readonly releases: FactoryReleasesController;
  readonly optimizations: FactoryOptimizationsController;

  constructor(private client: GoFlowClient) {
    this.projects = new FactoryProjectsController(client);
    this.workOrders = new FactoryWorkOrdersController(client);
    this.missions = new FactoryMissionsController(client);
    this.receipts = new FactoryReceiptsController(client);
    this.approvals = new FactoryApprovalsController(client);
    this.triggers = new FactoryTriggersController(client);
    this.releases = new FactoryReleasesController(client);
    this.optimizations = new FactoryOptimizationsController(client);
  }

  /** The receipt signing key's public half. */
  async keys(): Promise<FactoryKeyInfo> {
    return this.client._fetch<FactoryKeyInfo>(`${FACTORY_V1}/keys`);
  }

  /** Work order and mission counts, pending approvals and merge throughput. */
  async stats(): Promise<FactoryStats> {
    return this.client._fetch<FactoryStats>(`${FACTORY_V1}/stats`);
  }

  /** Project telemetry report for Self-Improving Factory analysis. */
  async telemetry(projectId: string): Promise<FactoryTelemetryReport> {
    return this.client._fetch<FactoryTelemetryReport>(`${FACTORY_V1}/projects/${enc(projectId)}/telemetry`);
  }

  /** Unreviewed code metrics tracked under Dark Factory mode. */
  async comprehensionDebt(projectId: string): Promise<FactoryComprehensionDebt> {
    return this.client._fetch<FactoryComprehensionDebt>(
      `${FACTORY_V1}/projects/${enc(projectId)}/comprehension-debt`
    );
  }

  /** Acknowledge and reset Dark Factory comprehension debt after a human audit. */
  async acknowledgeComprehensionDebt(projectId: string): Promise<FactoryComprehensionDebt> {
    return this.client._fetch<FactoryComprehensionDebt>(
      `${FACTORY_V1}/projects/${enc(projectId)}/comprehension-debt/acknowledge`,
      { method: 'POST' }
    );
  }

  /** Stream factory events (SSE), optionally for one project, work order or mission. Break to close. */
  events(
    options: { project_id?: string; work_order_id?: string; mission_id?: string; signal?: AbortSignal } = {}
  ): AsyncGenerator<FactoryEvent, void, unknown> {
    const qs = queryString({ project_id: options.project_id, work_order_id: options.work_order_id, mission_id: options.mission_id });
    return streamSSE<FactoryEvent>(this.client, `${FACTORY_V1}/events${qs}`, options.signal);
  }
}

// ===== Workflow Kit =====

const KIT = '/api/workflow-kit';

export interface KitRule {
  left: string;
  op: string;
  right?: unknown;
}

export interface KitCondition {
  match?: 'all' | 'any';
  rules: KitRule[];
}

export interface KitTrigger {
  type: 'event' | 'cron' | 'webhook' | 'manual' | string;
  event?: string;
  filter?: KitCondition;
  cron?: string;
  webhook_token?: string;
}

export interface KitNode {
  id: string;
  type: 'action' | 'condition' | 'parallel' | 'delay' | 'wait_for_event' | string;
  name?: string;
  action?: string;
  inputs?: Record<string, unknown>;
  condition?: KitCondition;
  delay?: string;
  until?: string;
  event?: string;
  match?: KitCondition;
  timeout?: string;
  retry?: { attempts: number; backoff?: string; max_backoff?: string };
  step_timeout?: string;
  on_error?: 'fail' | 'continue';
  position?: { x: number; y: number };
  disabled?: boolean;
}

export interface KitWorkflow {
  id?: string;
  tenant_id?: string;
  name: string;
  description?: string;
  version?: number;
  enabled?: boolean;
  trigger: KitTrigger;
  nodes: KitNode[];
  edges: { id?: string; from: string; to: string; handle?: string }[];
  layout?: 'auto' | 'manual';
  created_at?: string;
  updated_at?: string;
  meta?: Record<string, unknown>;
}

export interface KitIssue {
  severity: 'error' | 'warning';
  code: string;
  message: string;
  node_id?: string;
  edge_id?: string;
  field?: string;
}

export interface KitAction {
  kind: string;
  name: string;
  description?: string;
  category?: string;
  icon?: string;
  input_schema?: Record<string, unknown>;
  output_schema?: Record<string, unknown>;
  source?: string;
}

export interface KitNodeRun {
  node_id: string;
  status: string;
  attempts?: number;
  input?: unknown;
  output?: unknown;
  error?: string;
  branch?: string;
  wake_at?: string;
  memoized?: boolean;
  started_at?: string;
  ended_at?: string;
}

export interface KitRunSummary {
  id: string;
  tenant_id: string;
  workflow_id: string;
  workflow_name: string;
  workflow_version: number;
  status: 'running' | 'waiting' | 'completed' | 'failed' | 'cancelled' | string;
  trigger: string;
  event_name?: string;
  error?: string;
  failed_node?: string;
  test?: boolean;
  trace_id?: string;
  started_at: string;
  ended_at?: string;
  duration_ms?: number;
  node_counts?: Record<string, number>;
}

export interface KitRun extends Omit<KitRunSummary, 'event_name' | 'node_counts'> {
  event?: { id: string; name: string; data: Record<string, unknown>; ts: string };
  nodes: Record<string, KitNodeRun>;
  retry_of?: string;
  workflow?: KitWorkflow;
}

export interface KitUpdate {
  type: string;
  tenant_id?: string;
  workflow_id?: string;
  run_id?: string;
  run?: KitRunSummary;
  node?: KitNodeRun;
}

export interface KitTokenResponse {
  token: string;
  tenant_id: string;
  scopes: string[];
  expires_at: string;
}

export interface KitRemote {
  id: string;
  url: string;
  actions?: string[];
  last_sync?: string;
  error?: string;
}

/** Workflow Kit options: `tenant` selects the tenant when calling with the API key. */
export interface KitTenantOption {
  tenant?: string;
}

/**
 * Workflow Kit Controller (`/api/workflow-kit`). With the API key, pass `{ tenant }` to act on
 * one tenant; with a tenant token (as `apiKey`) the server scopes every call to that tenant.
 */
export class WorkflowKitController {
  constructor(private client: GoFlowClient) {}

  private t(o?: KitTenantOption, extra: Record<string, string | number | undefined> = {}): string {
    return queryString({ tenant_id: o?.tenant, ...extra });
  }

  /** Mint a short-lived tenant token for a browser (API key only). */
  async mintToken(tenantId: string, options: { ttl_seconds?: number; scopes?: ('read' | 'write' | 'run')[]; subject?: string } = {}): Promise<KitTokenResponse> {
    return this.client._fetch<KitTokenResponse>(`${KIT}/tokens`, { method: 'POST', body: JSON.stringify({ tenant_id: tenantId, ...options }) });
  }

  /** Available actions and event types. */
  async actions(): Promise<{ actions: KitAction[]; events: { name: string; description?: string; schema?: Record<string, unknown> }[] }> {
    return this.client._fetch(`${KIT}/actions`);
  }

  async listWorkflows(o?: KitTenantOption): Promise<KitWorkflow[]> {
    return (await this.client._fetch<{ workflows: KitWorkflow[] }>(`${KIT}/workflows${this.t(o)}`)).workflows;
  }

  async getWorkflow(id: string): Promise<{ workflow: KitWorkflow; issues: KitIssue[] }> {
    return this.client._fetch(`${KIT}/workflows/${enc(id)}`);
  }

  /** Create a workflow. Drafts with errors are saved disabled; enabled=true requires no errors (422). */
  async createWorkflow(workflow: KitWorkflow, o?: KitTenantOption): Promise<{ workflow: KitWorkflow; issues: KitIssue[] }> {
    return this.client._fetch(`${KIT}/workflows${this.t(o)}`, { method: 'POST', body: JSON.stringify(workflow) });
  }

  /** Replace a workflow; `version` must match the stored version (409 otherwise). */
  async updateWorkflow(workflow: KitWorkflow & { id: string }): Promise<{ workflow: KitWorkflow; issues: KitIssue[] }> {
    return this.client._fetch(`${KIT}/workflows/${enc(workflow.id)}`, { method: 'PUT', body: JSON.stringify(workflow) });
  }

  async deleteWorkflow(id: string): Promise<void> {
    await this.client._fetch(`${KIT}/workflows/${enc(id)}`, { method: 'DELETE' });
  }

  async setEnabled(id: string, enabled: boolean): Promise<{ workflow: KitWorkflow; issues: KitIssue[] }> {
    return this.client._fetch(`${KIT}/workflows/${enc(id)}/${enabled ? 'enable' : 'disable'}`, { method: 'POST' });
  }

  async duplicateWorkflow(id: string): Promise<{ workflow: KitWorkflow; issues: KitIssue[] }> {
    return this.client._fetch(`${KIT}/workflows/${enc(id)}/duplicate`, { method: 'POST' });
  }

  /** Validate a definition: issues by node id and the variables available at each node. */
  async validate(workflow: KitWorkflow): Promise<{ valid: boolean; issues: KitIssue[]; variables: Record<string, { path: string; type?: string; source: string }[]> }> {
    return this.client._fetch(`${KIT}/workflows/validate`, { method: 'POST', body: JSON.stringify(workflow) });
  }

  /** Start a manual run of a saved workflow. */
  async runWorkflow(id: string, data: Record<string, unknown> = {}): Promise<KitRun> {
    return (await this.client._fetch<{ run: KitRun }>(`${KIT}/workflows/${enc(id)}/run`, { method: 'POST', body: JSON.stringify({ data }) })).run;
  }

  /** Test an unsaved definition against sample event data (delays skipped by default). */
  async testRun(workflow: KitWorkflow, data: Record<string, unknown> = {}, options: { skip_delays?: boolean; tenant?: string } = {}): Promise<KitRun> {
    return (await this.client._fetch<{ run: KitRun }>(`${KIT}/workflows/test${this.t({ tenant: options.tenant })}`, { method: 'POST', body: JSON.stringify({ workflow, data, skip_delays: options.skip_delays }) })).run;
  }

  /** Send an event for a tenant: starts matching workflows and resumes runs waiting for it. */
  async sendEvent(event: { name: string; data?: Record<string, unknown>; id?: string }, o?: KitTenantOption): Promise<{ event_id: string; runs: string[]; resumed: number; duplicate?: boolean }> {
    return this.client._fetch(`${KIT}/events${this.t(o)}`, { method: 'POST', body: JSON.stringify(event) });
  }

  async listRuns(options: KitTenantOption & { workflow_id?: string; status?: string; limit?: number; before?: string } = {}): Promise<{ runs: KitRunSummary[]; next_before?: string }> {
    return this.client._fetch(`${KIT}/runs${this.t(options, { workflow_id: options.workflow_id, status: options.status, limit: options.limit, before: options.before })}`);
  }

  async getRun(id: string): Promise<KitRun> {
    return (await this.client._fetch<{ run: KitRun }>(`${KIT}/runs/${enc(id)}`)).run;
  }

  async cancelRun(id: string): Promise<KitRun> {
    return (await this.client._fetch<{ run: KitRun }>(`${KIT}/runs/${enc(id)}/cancel`, { method: 'POST' })).run;
  }

  /** Retry a finished run: from the failed step (completed steps reused) or from the start. */
  async retryRun(id: string, options: { from_start?: boolean } = {}): Promise<KitRun> {
    return (await this.client._fetch<{ run: KitRun }>(`${KIT}/runs/${enc(id)}/retry`, { method: 'POST', body: JSON.stringify(options) })).run;
  }

  /** Live run and workflow updates (SSE). Break to close. */
  stream(options: KitTenantOption & { workflow_id?: string; run_id?: string; signal?: AbortSignal } = {}): AsyncGenerator<KitUpdate, void, unknown> {
    return streamSSE<KitUpdate>(this.client, `${KIT}/stream${this.t(options, { workflow_id: options.workflow_id, run_id: options.run_id })}`, options.signal);
  }

  /** Register a remote action endpoint (API key only); GoFlow fetches its catalog. */
  async addRemote(url: string, secret: string): Promise<KitRemote> {
    return (await this.client._fetch<{ remote: KitRemote }>(`${KIT}/remotes`, { method: 'POST', body: JSON.stringify({ url, secret }) })).remote;
  }

  async listRemotes(): Promise<KitRemote[]> {
    return (await this.client._fetch<{ remotes: KitRemote[] }>(`${KIT}/remotes`)).remotes;
  }

  async syncRemote(id: string): Promise<KitRemote> {
    return (await this.client._fetch<{ remote: KitRemote }>(`${KIT}/remotes/${enc(id)}/sync`, { method: 'POST' })).remote;
  }

  async removeRemote(id: string): Promise<void> {
    await this.client._fetch(`${KIT}/remotes/${enc(id)}`, { method: 'DELETE' });
  }

  /** Tenants that have workflows (API key only). */
  async tenants(): Promise<{ tenant_id: string; workflows: number; enabled: number; updated_at: string }[]> {
    return (await this.client._fetch<{ tenants: { tenant_id: string; workflows: number; enabled: number; updated_at: string }[] }>(`${KIT}/tenants`)).tenants;
  }
}

const HARNESS = '/api/harness';

/**
 * Harness Controller — Minimalist coding-agent sessions (`/api/harness`).
 * Works in any JS framework or runtime (browser, React, Vue, Svelte, Solid, Node, Bun, Deno).
 */
export class HarnessController {
  constructor(private client: GoFlowClient) {}

  /** List all active Harness sessions on the server. */
  async listSessions(): Promise<HarnessSessionStatus[]> {
    const res = await this.client._fetch<{ sessions: HarnessSessionStatus[] }>(`${HARNESS}/sessions`);
    return res.sessions;
  }

  /** Create a new Harness session. */
  async createSession(request: HarnessCreateSessionRequest = {}): Promise<HarnessSessionStatus> {
    return this.client._fetch<HarnessSessionStatus>(`${HARNESS}/sessions`, {
      method: 'POST',
      body: JSON.stringify(request),
    });
  }

  /** Get current status for one Harness session. */
  async getSession(sessionId: string): Promise<HarnessSessionStatus> {
    return this.client._fetch<HarnessSessionStatus>(`${HARNESS}/sessions/${enc(sessionId)}`);
  }

  /** Abort any running turn and delete a Harness session. */
  async deleteSession(sessionId: string): Promise<{ deleted: boolean; session_id: string }> {
    return this.client._fetch<{ deleted: boolean; session_id: string }>(`${HARNESS}/sessions/${enc(sessionId)}`, {
      method: 'DELETE',
    });
  }

  /** Run a prompt turn in a Harness session. */
  async prompt(sessionId: string, text: string): Promise<HarnessTurnResult> {
    return this.client._fetch<HarnessTurnResult>(`${HARNESS}/sessions/${enc(sessionId)}/prompt`, {
      method: 'POST',
      body: JSON.stringify({ text }),
    });
  }

  /** Queue a steering message injected between tool iterations of an active turn. */
  async steer(sessionId: string, text: string): Promise<{ queued: boolean }> {
    return this.client._fetch<{ queued: boolean }>(`${HARNESS}/sessions/${enc(sessionId)}/steer`, {
      method: 'POST',
      body: JSON.stringify({ text }),
    });
  }

  /** Abort the currently running turn without closing the session. */
  async abort(sessionId: string): Promise<{ aborted: boolean }> {
    return this.client._fetch<{ aborted: boolean }>(`${HARNESS}/sessions/${enc(sessionId)}/abort`, {
      method: 'POST',
    });
  }

  /** Hot-swap the LLM model mid-session without losing tree history. */
  async setModel(sessionId: string, model: string): Promise<{ model: string }> {
    return this.client._fetch<{ model: string }>(`${HARNESS}/sessions/${enc(sessionId)}/model`, {
      method: 'POST',
      body: JSON.stringify({ model }),
    });
  }

  /** Fetch the full tree of JSONL entries, active leaf ID, and ASCII rendering. */
  async getTree(sessionId: string): Promise<HarnessTreeResponse> {
    return this.client._fetch<HarnessTreeResponse>(`${HARNESS}/sessions/${enc(sessionId)}/tree`);
  }

  /** Move the active leaf pointer to any previous entry ID or label to branch in place. */
  async branch(sessionId: string, target: string): Promise<{ leaf_id: string; entry?: HarnessTreeEntry }> {
    return this.client._fetch<{ leaf_id: string; entry?: HarnessTreeEntry }>(`${HARNESS}/sessions/${enc(sessionId)}/branch`, {
      method: 'POST',
      body: JSON.stringify({ target }),
    });
  }

  /** Attach a bookmark label to the current leaf entry. */
  async label(sessionId: string, name: string): Promise<HarnessTreeEntry> {
    return this.client._fetch<HarnessTreeEntry>(`${HARNESS}/sessions/${enc(sessionId)}/label`, {
      method: 'POST',
      body: JSON.stringify({ name }),
    });
  }

  /** Compact the active branch into a summary checkpoint node. */
  async compact(sessionId: string, keepRecent?: number): Promise<HarnessTreeEntry> {
    return this.client._fetch<HarnessTreeEntry>(`${HARNESS}/sessions/${enc(sessionId)}/compact`, {
      method: 'POST',
      body: JSON.stringify(keepRecent !== undefined ? { keep_recent: keepRecent } : {}),
    });
  }

  /** Hot-reload `.goflow/extensions/*.js` extensions without restarting the session. */
  async reloadExtensions(sessionId: string): Promise<HarnessExtensionsResponse> {
    return this.client._fetch<HarnessExtensionsResponse>(`${HARNESS}/sessions/${enc(sessionId)}/reload`, {
      method: 'POST',
    });
  }

  /** Run a slash command (e.g. `/tree`, `/tools`, `/ext`, `/compact`) in the session. */
  async command(sessionId: string, line: string): Promise<{ output: string }> {
    return this.client._fetch<{ output: string }>(`${HARNESS}/sessions/${enc(sessionId)}/command`, {
      method: 'POST',
      body: JSON.stringify({ line }),
    });
  }

  /** List registered tools (core tools + extension tools). */
  async listTools(sessionId: string): Promise<HarnessToolInfo[]> {
    const res = await this.client._fetch<{ tools: HarnessToolInfo[] }>(`${HARNESS}/sessions/${enc(sessionId)}/tools`);
    return res.tools;
  }

  /** List loaded extensions and custom slash commands. */
  async listExtensions(sessionId: string): Promise<HarnessExtensionsResponse> {
    return this.client._fetch<HarnessExtensionsResponse>(`${HARNESS}/sessions/${enc(sessionId)}/extensions`);
  }

  /**
   * Stream live `HarnessEvent` frames over SSE (`GET /api/harness/sessions/{id}/events`).
   * Break out of the loop or abort `signal` to close the stream.
   */
  streamEvents(sessionId: string, options: { signal?: AbortSignal } = {}): AsyncGenerator<HarnessEvent, void, unknown> {
    return streamSSE<HarnessEvent>(this.client, `${HARNESS}/sessions/${enc(sessionId)}/events`, options.signal);
  }
}

// Default export
export default GoFlowClient;

export type { paths as ApiPaths, components as ApiComponents, operations as ApiOperations } from "./openapi";

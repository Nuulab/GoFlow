/**
 * Framework-agnostic UI primitives for GoFlow.
 * Zero runtime dependencies: works in React (useSyncExternalStore), Svelte ($store),
 * Vue (ref/watch), Solid, Angular, Next.js/Nuxt/SvelteKit (SSR-safe), and Vanilla JS.
 */

import type {
  AIGenerateRequest,
  AIStreamPart,
  CatalogEntry,
  ChatMessage,
  Connector,
  DLQEntry,
  EventRecord,
  GatewayProviderSummary,
  GatewayRoutingOptions,
  GoFlowClient,
  Job,
  QueueStats,
  Usage,
  Workflow,
} from './index';

const MONITOR_TOPICS = ['jobs', 'workflows'];

export interface UIMessage {
  id: string;
  role: 'system' | 'user' | 'assistant' | 'tool';
  content: string;
  toolCalls?: any[];
  createdAt: string;
}

export type ChatStatus = 'idle' | 'submitted' | 'streaming' | 'error';

export interface ChatState {
  messages: UIMessage[];
  status: ChatStatus;
  error: string | null;
  usage?: Usage;
  sessionId?: string;
}

export interface ChatSessionOptions {
  /** Backend execution mode: 'ai' (/api/ai/stream), 'agent' (/api/agents/:id/stream), or 'workspace' (/api/workspace/run). */
  mode?: 'ai' | 'agent' | 'workspace';
  model?: string;
  system?: string;
  instructions?: string;
  tools?: string[];
  gateway?: GatewayRoutingOptions;
  maxSteps?: number;
  agentId?: string;
  sessionId?: string;
  principal?: string;
  initialMessages?: UIMessage[];
  onFinish?: (message: UIMessage, state: ChatState) => void;
  onError?: (error: Error) => void;
}

export interface ReactiveStore<T> {
  /** Current state. Bound: safe to pass by reference, e.g. `useSyncExternalStore(store.subscribe, store.getSnapshot)`. */
  getSnapshot(): T;
  /** Subscribe to state changes (compatible with React's useSyncExternalStore). */
  subscribe(listener: (state: T) => void): () => void;
  /** Immediately invokes listener with current snapshot, then on every change. */
  watch(listener: (state: T) => void): () => void;
  /** Returns a Svelte-compatible Readable store adapter ($store syntax). */
  asSvelteStore(): { subscribe: (run: (value: T) => void) => () => void };
}

class BaseStore<T> implements ReactiveStore<T> {
  private listeners = new Set<(state: T) => void>();
  protected state: T;

  constructor(initial: T) {
    this.state = initial;
  }

  getSnapshot = (): T => {
    return this.state;
  };

  subscribe = (listener: (state: T) => void): (() => void) => {
    this.listeners.add(listener);
    return () => {
      this.listeners.delete(listener);
    };
  };

  watch = (listener: (state: T) => void): (() => void) => {
    listener(this.state);
    return this.subscribe(listener);
  };

  asSvelteStore = (): { subscribe: (run: (value: T) => void) => () => void } => {
    return {
      subscribe: (run) => this.watch(run),
    };
  };

  protected setState(updater: T | ((prev: T) => T)): void {
    this.state = typeof updater === 'function' ? (updater as (prev: T) => T)(this.state) : updater;
    this.listeners.forEach((listener) => {
      try {
        listener(this.state);
      } catch (err) {
        console.error('GoFlow store subscriber error:', err);
      }
    });
  }
}

let msgCounter = 0;
function nextMessageId(): string {
  msgCounter += 1;
  return `msg_${Date.now()}_${msgCounter}`;
}

/**
 * Framework-agnostic interactive Chat & Agent session store with SSE streaming and abort control.
 */
export class ChatSession extends BaseStore<ChatState> {
  private abortController: AbortController | null = null;
  /** Incremented for every new turn and on stop()/clear(); stale turns never touch state. */
  private turnId = 0;

  constructor(
    private client: GoFlowClient,
    private options: ChatSessionOptions = {}
  ) {
    super({
      messages: options.initialMessages ? [...options.initialMessages] : [],
      status: 'idle',
      error: null,
      sessionId: options.sessionId,
    });
  }

  setMessages = (messages: UIMessage[]): void => {
    this.setState((prev) => ({ ...prev, messages: [...messages] }));
  };

  clear = (): void => {
    this.stop();
    this.setState({
      messages: [],
      status: 'idle',
      error: null,
      usage: undefined,
      sessionId: this.options.sessionId,
    });
  };

  stop = (): void => {
    this.cancelActiveTurn();
    if (this.state.status === 'streaming' || this.state.status === 'submitted') {
      this.setState((prev) => ({ ...prev, status: 'idle' }));
    }
  };

  send = async (content: string): Promise<UIMessage | null> => {
    const trimmed = content.trim();
    if (!trimmed) return null;

    const turn = this.cancelActiveTurn();
    const userMsg: UIMessage = {
      id: nextMessageId(),
      role: 'user',
      content: trimmed,
      createdAt: new Date().toISOString(),
    };

    const nextMessages = [...this.state.messages, userMsg];
    this.setState((prev) => ({
      ...prev,
      messages: nextMessages,
      status: 'submitted',
      error: null,
    }));

    return this.executeAssistantTurn(nextMessages, turn);
  };

  reload = async (): Promise<UIMessage | null> => {
    const msgs = [...this.state.messages];
    while (msgs.length > 0 && msgs[msgs.length - 1].role === 'assistant') {
      msgs.pop();
    }
    if (msgs.length === 0) return null;
    const turn = this.cancelActiveTurn();
    this.setState((prev) => ({
      ...prev,
      messages: msgs,
      status: 'submitted',
      error: null,
    }));
    return this.executeAssistantTurn(msgs, turn);
  };

  /** Aborts the in-flight request (without touching state) and starts a new turn generation. */
  private cancelActiveTurn(): number {
    if (this.abortController) {
      this.abortController.abort();
      this.abortController = null;
    }
    this.turnId += 1;
    return this.turnId;
  }

  private async executeAssistantTurn(history: UIMessage[], turn: number): Promise<UIMessage | null> {
    const controller = typeof AbortController !== 'undefined' ? new AbortController() : null;
    this.abortController = controller;
    const isCurrent = () => this.turnId === turn;
    const update = (updater: (prev: ChatState) => ChatState) => {
      if (isCurrent()) this.setState(updater);
    };

    const assistantMsg: UIMessage = {
      id: nextMessageId(),
      role: 'assistant',
      content: '',
      createdAt: new Date().toISOString(),
    };
    const syncAssistant = (prev: ChatState) =>
      prev.messages.map((m) => (m.id === assistantMsg.id ? { ...assistantMsg } : m));

    update((prev) => ({
      ...prev,
      messages: [...history, { ...assistantMsg }],
      status: 'streaming',
    }));

    const mode = this.options.mode || 'ai';

    try {
      if (mode === 'workspace') {
        const lastUser = history[history.length - 1];
        const res = await this.client.workspace.run({
          session_id: this.state.sessionId,
          principal: this.options.principal,
          message: lastUser?.content || '',
        });
        assistantMsg.content = res.turn.assistant;
        update((prev) => ({
          ...prev,
          status: 'idle',
          sessionId: res.session_id,
          usage: res.turn.usage,
          messages: syncAssistant(prev),
        }));
      } else if (mode === 'agent') {
        const agentId = this.options.agentId || 'default';
        const lastUser = history[history.length - 1];
        for await (const chunk of this.client.agent(agentId).runStream(lastUser?.content || '', {
          signal: controller?.signal,
        })) {
          if (!isCurrent()) break;
          assistantMsg.content += chunk;
          update((prev) => ({ ...prev, messages: syncAssistant(prev) }));
        }
        update((prev) => ({ ...prev, status: 'idle' }));
      } else {
        const coreMessages: ChatMessage[] = history.map((m) => ({
          role: m.role,
          content: m.content,
        }));
        const req: AIGenerateRequest = {
          model: this.options.model,
          system: this.options.system,
          instructions: this.options.instructions,
          messages: coreMessages,
          tools: this.options.tools,
          gateway: this.options.gateway,
          max_steps: this.options.maxSteps,
        };
        let finalUsage: Usage | undefined;
        for await (const part of this.client.ai.streamText(req, { signal: controller?.signal })) {
          if (!isCurrent()) break;
          this.applyStreamPart(assistantMsg, part);
          if (part.usage) {
            finalUsage = part.usage;
          }
          update((prev) => ({
            ...prev,
            usage: finalUsage ?? prev.usage,
            messages: syncAssistant(prev),
          }));
        }
        update((prev) => ({ ...prev, status: 'idle' }));
      }

      if (isCurrent()) {
        this.options.onFinish?.(assistantMsg, this.state);
      }
      return assistantMsg;
    } catch (err: any) {
      if (err?.name === 'AbortError' || !isCurrent()) {
        update((prev) => ({ ...prev, status: 'idle' }));
        return assistantMsg;
      }
      const message = err instanceof Error ? err.message : String(err);
      update((prev) => ({
        ...prev,
        status: 'error',
        error: message,
      }));
      this.options.onError?.(err instanceof Error ? err : new Error(message));
      return null;
    } finally {
      if (this.abortController === controller) {
        this.abortController = null;
      }
    }
  }

  private applyStreamPart(assistantMsg: UIMessage, part: AIStreamPart): void {
    if (part.type === 'text-delta' && part.text) {
      assistantMsg.content += part.text;
    } else if (part.type === 'object-delta' && part.object !== undefined) {
      assistantMsg.content = JSON.stringify(part.object, null, 2);
    } else if (part.type === 'result' && part.text && !assistantMsg.content) {
      assistantMsg.content = part.text;
    }
  }
}

export interface MonitorState {
  stats: QueueStats | null;
  jobs: Job[];
  workflows: Workflow[];
  events: EventRecord[];
  dlq: DLQEntry[];
  gatewayProviders: GatewayProviderSummary[];
  connectors: Connector[];
  catalog: CatalogEntry[];
  workspaceSessions: string[];
  workspaceSkills: Record<string, string>;
  loading: boolean;
  error: string | null;
  lastUpdated: string | null;
}

export interface MonitorOptions {
  /** Auto-poll interval in ms (0 or undefined disables auto-polling). */
  pollIntervalMs?: number;
  eventLimit?: number;
  /**
   * WebSocket events are coalesced: a burst of events triggers one refresh this many ms
   * after the first event in the burst. Default 250.
   */
  eventDebounceMs?: number;
  autoStart?: boolean;
}

/**
 * Framework-agnostic live GoFlow Platform Monitor for custom dashboards in any JS framework.
 */
export class PlatformMonitor extends BaseStore<MonitorState> {
  private timer: ReturnType<typeof setInterval> | null = null;
  private eventTimer: ReturnType<typeof setTimeout> | null = null;
  private unsubWS: (() => void) | null = null;
  private inflight: Promise<void> | null = null;
  private rerunRequested = false;

  constructor(
    private client: GoFlowClient,
    private options: MonitorOptions = {}
  ) {
    super({
      stats: null,
      jobs: [],
      workflows: [],
      events: [],
      dlq: [],
      gatewayProviders: [],
      connectors: [],
      catalog: [],
      workspaceSessions: [],
      workspaceSkills: {},
      loading: false,
      error: null,
      lastUpdated: null,
    });

    if (options.autoStart) {
      this.start();
    }
  }

  start = (): void => {
    void this.refresh();
    if (this.options.pollIntervalMs && this.options.pollIntervalMs > 0 && !this.timer) {
      this.timer = setInterval(() => {
        void this.refresh();
      }, this.options.pollIntervalMs);
    }
    if (!this.unsubWS) {
      // Job and workflow events drive refreshes; subscribing also keeps them flowing when
      // the same connection subscribes to other topics.
      this.client.subscribe(...MONITOR_TOPICS);
      const off = this.client.on('*', () => {
        this.scheduleEventRefresh();
      });
      this.unsubWS = () => {
        off();
        this.client.unsubscribe(...MONITOR_TOPICS);
      };
    }
  };

  destroy = (): void => {
    if (this.timer) {
      clearInterval(this.timer);
      this.timer = null;
    }
    if (this.eventTimer) {
      clearTimeout(this.eventTimer);
      this.eventTimer = null;
    }
    if (this.unsubWS) {
      this.unsubWS();
      this.unsubWS = null;
    }
    this.rerunRequested = false;
  };

  /**
   * Refresh the snapshot. Refreshes never overlap: a call made while one is in flight
   * schedules a single follow-up refresh and resolves when that follow-up completes.
   */
  refresh = (): Promise<void> => {
    if (this.inflight) {
      this.rerunRequested = true;
      return this.inflight;
    }
    const run = async () => {
      try {
        do {
          this.rerunRequested = false;
          await this.refreshOnce();
        } while (this.rerunRequested);
      } finally {
        this.inflight = null;
      }
    };
    this.inflight = run();
    return this.inflight;
  };

  /** Coalesce bursts of WebSocket events into one trailing refresh. */
  private scheduleEventRefresh(): void {
    if (this.eventTimer) return;
    const delay = this.options.eventDebounceMs ?? 250;
    this.eventTimer = setTimeout(() => {
      this.eventTimer = null;
      void this.refresh();
    }, delay);
  }

  private async refreshOnce(): Promise<void> {
    if (!this.state.loading) {
      this.setState((prev) => ({ ...prev, loading: true }));
    }
    try {
      const limit = this.options.eventLimit ?? 50;
      const [
        stats,
        jobs,
        workflows,
        events,
        dlq,
        gatewayProviders,
        connectors,
        catalog,
        workspaceSessions,
        workspaceSkills,
      ] = await Promise.all([
        this.client.queue.stats().catch(() => null),
        this.client.queue.list().catch(() => [] as Job[]),
        this.client.listWorkflows().catch(() => [] as Workflow[]),
        this.client.events.list({ limit }).catch(() => [] as EventRecord[]),
        this.client.dlq.list().catch(() => [] as DLQEntry[]),
        this.client.gateway.providers().catch(() => [] as GatewayProviderSummary[]),
        this.client.connectors.list().catch(() => [] as Connector[]),
        this.client.connectors.discover().catch(() => [] as CatalogEntry[]),
        this.client.workspace.listSessions().catch(() => [] as string[]),
        this.client.workspace.listSkills().catch(() => ({})),
      ]);

      this.setState({
        stats,
        jobs,
        workflows,
        events,
        dlq,
        gatewayProviders,
        connectors,
        catalog,
        workspaceSessions,
        workspaceSkills,
        loading: false,
        error: null,
        lastUpdated: new Date().toISOString(),
      });
    } catch (err) {
      this.setState((prev) => ({
        ...prev,
        loading: false,
        error: err instanceof Error ? err.message : String(err),
      }));
    }
  }
}

export function createChat(client: GoFlowClient, options?: ChatSessionOptions): ChatSession {
  return new ChatSession(client, options);
}

export function createMonitor(client: GoFlowClient, options?: MonitorOptions): PlatformMonitor {
  return new PlatformMonitor(client, options);
}

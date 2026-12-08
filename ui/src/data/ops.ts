// Reads and writes for the ops screens. Endpoints come from pkg/api (see
// docs/lib/api-catalog.ts). The SDK is used where it has a method; plain
// fetch elsewhere, so every failure carries the ApiError semantics.
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, listOf, withQuery } from '@/lib/api';
import type {
  AgentInfo,
  Connector,
  CustomTool,
  DLQEntry,
  EventRecord,
  GatewayProviderSummary,
  Job,
  McpServer,
  McpServerConfig,
  QueueStats,
  ServerSettings,
  ToolInfo,
  ToolSummary,
  Trigger,
  Workflow,
} from '@/types/api';
import { qk } from './keys';

const LIVE = 5_000;
const SLOW = 15_000;

/* ── Health and queue ─────────────────────────────────────────── */

export function useHealth() {
  return useQuery({ queryKey: qk.health, queryFn: () => api.get<{ status: string }>('/health'), refetchInterval: SLOW, retry: 0 });
}

export function useQueueStats() {
  return useQuery({ queryKey: qk.queueStats, queryFn: () => api.get<QueueStats>('/api/queue/stats'), refetchInterval: LIVE });
}

export function useJobs(status?: string, limit = 200) {
  return useQuery({
    queryKey: qk.jobs(status),
    queryFn: async () => listOf<Job>(await api.get('/api/jobs', { status: status && status !== 'all' ? status : undefined, limit }), 'jobs'),
    refetchInterval: LIVE,
    placeholderData: keepPreviousData,
  });
}

export function useJob(id: string) {
  return useQuery({ queryKey: qk.job(id), queryFn: () => api.get<Job & Record<string, unknown>>(`/api/jobs/${encodeURIComponent(id)}`), refetchInterval: LIVE });
}

export function useDLQ() {
  return useQuery({ queryKey: qk.dlq, queryFn: async () => listOf<DLQEntry>(await api.get('/api/dlq'), 'entries'), refetchInterval: SLOW });
}

/** Scheduled (delayed) jobs, soonest first (GET /api/queue/scheduled). Older servers answer 404, which shows the "not available" state. */
export function useScheduledJobs() {
  return useQuery({
    queryKey: qk.scheduled,
    queryFn: async () => listOf<Job & { run_at?: string }>(await api.get('/api/queue/scheduled'), 'jobs'),
    refetchInterval: SLOW,
    retry: 0,
  });
}

export function useEvents(jobId?: string, limit = 50) {
  return useQuery({
    queryKey: qk.events(jobId, limit),
    queryFn: async () => listOf<EventRecord>(await api.get('/api/events', { job_id: jobId, limit }), 'events'),
    refetchInterval: LIVE,
    placeholderData: keepPreviousData,
  });
}

export function useRetryJob() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => api.post<{ status: string; id: string }>(`/api/jobs/${encodeURIComponent(id)}/retry`),
    onSettled: () => qc.invalidateQueries({ queryKey: ['queue'] }),
  });
}

export function useDLQActions() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ['queue'] });
  return {
    retry: useMutation({ mutationFn: (id: string) => api.post(`/api/dlq/${encodeURIComponent(id)}/retry`), onSettled: done }),
    retryAll: useMutation({ mutationFn: () => api.post<{ status: string; count: number }>('/api/dlq/retry-all'), onSettled: done }),
    purge: useMutation({ mutationFn: () => api.post('/api/dlq/purge'), onSettled: done }),
  };
}

/* ── Workflows ───────────────────────────────────────────────── */

export function useWorkflows() {
  return useQuery({ queryKey: qk.workflows, queryFn: async () => listOf<Workflow>(await api.get('/api/workflows'), 'workflows'), refetchInterval: LIVE });
}

export function useWorkflow(id: string) {
  return useQuery({ queryKey: qk.workflow(id), queryFn: () => api.get<Workflow>(`/api/workflows/${encodeURIComponent(id)}`), refetchInterval: LIVE });
}

export function useWorkflowActions(id: string) {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: qk.workflows });
  const path = `/api/workflows/${encodeURIComponent(id)}`;
  return {
    pause: useMutation({ mutationFn: () => api.post(`${path}/pause`), onSettled: done }),
    resume: useMutation({ mutationFn: () => api.post(`${path}/resume`), onSettled: done }),
    signal: useMutation({ mutationFn: (v: { signal: string; data?: unknown }) => api.post(`${path}/signal`, v), onSettled: done }),
  };
}

export function useStartWorkflow() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { name: string; input?: unknown }) => api.post<Workflow>(`/api/workflows/${encodeURIComponent(v.name)}/start`, { input: v.input ?? {} }),
    onSettled: () => qc.invalidateQueries({ queryKey: qk.workflows }),
  });
}

/* ── Agents ──────────────────────────────────────────────────── */

export function useAgents() {
  return useQuery({ queryKey: qk.agents, queryFn: async () => listOf<AgentInfo>(await api.get('/api/agents'), 'agents'), refetchInterval: LIVE });
}

export function useAgent(id: string) {
  return useQuery({ queryKey: qk.agent(id), queryFn: () => api.get<AgentInfo & { max_iterations?: number }>(`/api/agents/${encodeURIComponent(id)}`), refetchInterval: LIVE });
}

export function useAgentActions() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: qk.agents });
  return {
    create: useMutation({ mutationFn: (v: { id: string; max_iterations?: number }) => api.post<AgentInfo>('/api/agents', v), onSettled: done }),
    stop: useMutation({ mutationFn: (id: string) => api.post(`/api/agents/${encodeURIComponent(id)}/stop`), onSettled: done }),
    reset: useMutation({ mutationFn: (id: string) => api.post(`/api/agents/${encodeURIComponent(id)}/reset`), onSettled: done }),
    remove: useMutation({ mutationFn: (id: string) => api.del(`/api/agents/${encodeURIComponent(id)}`), onSettled: done }),
  };
}

/* ── Gateway ─────────────────────────────────────────────────── */

export function useGatewayProviders() {
  return useQuery({
    queryKey: qk.gatewayProviders,
    queryFn: async () => listOf<GatewayProviderSummary>(await api.get('/api/gateway/providers'), 'providers'),
    refetchInterval: SLOW,
  });
}

/* ── Connect and automations ─────────────────────────────────── */

export function useConnectors() {
  return useQuery({ queryKey: qk.connectors, queryFn: async () => listOf<Connector>(await api.get('/api/connect/connectors'), 'connectors') });
}

export function useTriggers(connectorRef: string | undefined) {
  return useQuery({
    queryKey: qk.triggers(connectorRef ?? ''),
    queryFn: async () => listOf<Trigger>(await api.get('/api/connect/triggers', { connector: connectorRef }), 'triggers'),
    enabled: !!connectorRef,
  });
}

export function useRegisterTrigger() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { connector: string; event: string; environment?: string; path?: string; signing_secret?: string }) => api.post<Trigger>('/api/connect/triggers', v),
    onSettled: (_d, _e, v) => qc.invalidateQueries({ queryKey: qk.triggers(v.connector) }),
  });
}

export interface Schedule {
  id?: string;
  name: string;
  spec: string;
  target?: string;
  next_run?: string;
  last_run?: string;
  last_status?: string;
  enabled?: boolean;
}

export interface WebhookEndpoint {
  id?: string;
  path: string;
  target?: string;
  events?: string[];
  last_delivery_at?: string;
  last_status?: string;
  deliveries?: number;
}

/** Cron schedules (GET /api/schedules). A server without a cron scheduler answers 404, which shows the "not available" state. */
export function useSchedules() {
  return useQuery({ queryKey: qk.schedules, queryFn: async () => listOf<Schedule>(await api.get('/api/schedules'), 'schedules'), retry: 0 });
}

/** Registered inbound webhooks. Also optional on the server. */
export function useWebhooks() {
  return useQuery({ queryKey: qk.webhooks, queryFn: async () => listOf<WebhookEndpoint>(await api.get('/api/webhooks'), 'webhooks'), retry: 0 });
}

/* ── Settings ────────────────────────────────────────────────── */

export function useServerSettings() {
  return useQuery({ queryKey: qk.settings, queryFn: () => api.get<ServerSettings>('/api/settings') });
}

export function useUpdateServerSettings() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: Partial<ServerSettings>) => api.put<ServerSettings>('/api/settings', v),
    onSuccess: (d) => {
      if (d && typeof d === 'object' && 'max_iterations' in d) qc.setQueryData(qk.settings, d);
      else void qc.invalidateQueries({ queryKey: qk.settings });
    },
  });
}

/* ── Tools and MCP ───────────────────────────────────────────── */

export function useToolSearch(q: string) {
  return useQuery({
    queryKey: qk.tools(q),
    queryFn: async () => listOf<ToolSummary>(await api.get('/api/tools', { q, limit: 100 }), 'tools'),
    placeholderData: keepPreviousData,
    retry: 0,
  });
}

export function useToolInfo(name: string | null) {
  return useQuery({ queryKey: qk.tool(name ?? ''), queryFn: () => api.get<ToolInfo>(`/api/tools/${encodeURIComponent(name ?? '')}`), enabled: !!name });
}

export function useCallTool() {
  return useMutation({
    mutationFn: (v: { name: string; args: unknown }) => api.post<{ output: unknown }>(`/api/tools/${encodeURIComponent(v.name)}/call`, v.args),
  });
}

export function useCustomTools() {
  return useQuery({ queryKey: qk.customTools, queryFn: async () => listOf<CustomTool>(await api.get('/api/tools/definitions'), 'tools'), retry: 0 });
}

export function useCustomToolActions() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: ['tools'] });
  return {
    create: useMutation({ mutationFn: (d: CustomTool) => api.post<CustomTool>('/api/tools/definitions', d), onSettled: done }),
    update: useMutation({ mutationFn: (v: { name: string; def: CustomTool }) => api.put<CustomTool>(`/api/tools/definitions/${encodeURIComponent(v.name)}`, v.def), onSettled: done }),
    remove: useMutation({ mutationFn: (name: string) => api.del(`/api/tools/definitions/${encodeURIComponent(name)}`), onSettled: done }),
    test: useMutation({ mutationFn: (v: { name: string; args: unknown }) => api.post<{ output: unknown }>(`/api/tools/definitions/${encodeURIComponent(v.name)}/test`, v.args) }),
  };
}

export function useMcpServers() {
  return useQuery({ queryKey: qk.mcpServers, queryFn: async () => listOf<McpServer>(await api.get('/api/mcp/servers'), 'servers'), refetchInterval: SLOW, retry: 0 });
}

export function useMcpActions() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: qk.mcpServers });
  return {
    attach: useMutation({ mutationFn: (cfg: McpServerConfig) => api.post<McpServer>('/api/mcp/servers', cfg), onSettled: done }),
    detach: useMutation({ mutationFn: (name: string) => api.del(`/api/mcp/servers/${encodeURIComponent(name)}`), onSettled: done }),
  };
}

export const streamUrls = {
  workflow: (id: string) => `/api/workflows/${encodeURIComponent(id)}/stream`,
  agent: (id: string) => `/api/agents/${encodeURIComponent(id)}/stream`,
  traces: (traceId?: string) => withQuery('/api/traces/stream', { trace_id: traceId }),
  factory: '/api/factory/v1/events',
};

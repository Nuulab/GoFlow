// Wire types for the endpoints the console reads. Ops types that the GoFlow
// JS SDK already defines are re-exported from it; the trace and factory
// contracts are defined here until the SDK grows them.
export type {
  AgentInfo,
  CatalogEntry,
  Connector,
  DLQEntry,
  EventRecord,
  GatewayProviderStats,
  GatewayProviderSummary,
  Job,
  QueueStats,
  Settings as ServerSettings,
  Trigger,
  Workflow,
  WorkflowStreamChunk,
} from '@nuulab/goflow';

/* ───────────── Traces (/api/traces) ───────────── */

export type SpanKind =
  | 'workflow'
  | 'step'
  | 'job'
  | 'agent'
  | 'llm'
  | 'tool'
  | 'http'
  | 'mission'
  | 'stage'
  | 'internal';

export type SpanStatus = 'running' | 'ok' | 'error' | 'cancelled';

export interface SpanEvent {
  time: string;
  name: string;
  attrs?: Record<string, unknown>;
}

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
  attrs?: Record<string, unknown>;
  events?: SpanEvent[];
  error?: string;
  input?: string;
  output?: string;
}

export interface TraceSummary {
  trace_id: string;
  root: SpanData;
  spans: number;
  errors: number;
  running: number;
  duration_ms: number;
  kinds: string[];
}

export interface TraceList {
  traces: TraceSummary[];
}

export interface TraceDetail {
  trace_id: string;
  spans: SpanData[];
}

/* ───────────── Factory (/api/factory/v1) ───────────── */

export interface Repo {
  provider: string;
  owner: string;
  name: string;
  path?: string;
  default_branch?: string;
}

export interface ProjectCheck {
  name: string;
  command: string;
  timeout_seconds?: number;
}

export interface ProjectSettings {
  checks?: ProjectCheck[];
  auto_merge_tiers?: string[];
  shell_allow?: string[];
  model?: string;
  simulated?: boolean;
}

export interface Project {
  id: string;
  key: string;
  name: string;
  description?: string;
  repo?: Repo;
  settings?: ProjectSettings;
  created_at: string;
  updated_at: string;
}

export type RiskTier = 't0' | 't1' | 't2' | 't3';

export interface Assignee {
  type: string;
  id?: string;
}

export interface WorkOrder {
  id: string;
  key: string;
  project_id: string;
  title: string;
  description?: string;
  acceptance_criteria?: string[];
  risk_tier?: RiskTier | string;
  priority?: string | number;
  labels?: string[];
  status: string;
  assignee?: Assignee;
  mission_ids?: string[];
  created_by?: string;
  created_at: string;
  updated_at: string;
}

export type StageName = 'plan' | 'implement' | 'validate' | 'critic' | 'qa' | 'merge';

export interface Stage {
  name: StageName | string;
  status: string;
  attempts?: number;
  role?: string;
  started_at?: string;
  finished_at?: string;
  summary?: string;
  error?: string;
  trace_id?: string;
  span_id?: string;
}

export interface MergeDecision {
  tier?: string;
  decision: 'auto_merge' | 'needs_approval' | 'blocked' | string;
  reason?: string;
  decided_at?: string;
}

export interface Mission {
  id: string;
  key: string;
  project_id: string;
  work_order_id: string;
  status: string;
  attempt?: number;
  branch?: string;
  head_sha?: string;
  pr?: { number: number; url: string };
  stages?: Stage[];
  receipt_id?: string;
  merge_decision?: MergeDecision;
  trace_id?: string;
  usage?: { tokens_in?: number; tokens_out?: number };
  created_at: string;
  updated_at: string;
}

export interface ReceiptCheck {
  name: string;
  status: 'pass' | 'fail' | 'error' | 'skipped' | string;
  duration_ms?: number;
  output_tail?: string;
}

export interface Receipt {
  id: string;
  mission_id: string;
  repo?: string;
  branch?: string;
  head_sha?: string;
  checks?: ReceiptCheck[];
  verdict: string;
  created_at: string;
  key_id?: string;
  signature?: string;
}

export interface VerifyResult {
  valid: boolean;
  reason?: string;
}

export interface Approval {
  id: string;
  mission_id: string;
  kind: string;
  status: 'pending' | 'approved' | 'rejected' | string;
  requested_at: string;
  decided_by?: string;
  decided_at?: string;
  comment?: string;
  receipt_id?: string;
}

export interface FactoryStats {
  [key: string]: unknown;
}

export interface FactoryEvent {
  type: string;
  at: string;
  project_id?: string;
  work_order_id?: string;
  mission_id?: string;
  data?: unknown;
}

/* ───────────── Tools and MCP ───────────── */

export interface ToolSummary {
  name: string;
  description?: string;
  args?: string[];
  read_only?: boolean;
  score?: number;
}

export interface ToolInfo {
  name: string;
  source: string;
  description?: string;
  input_schema?: unknown;
  read_only?: boolean;
  destructive?: boolean;
}

export interface CustomToolHTTP {
  method: string;
  url: string;
  query?: Record<string, string>;
  headers?: Record<string, string>;
  body?: unknown;
  select?: string[];
  timeout_ms?: number;
}

export interface CustomTool {
  name: string;
  description: string;
  kind: 'http' | 'script' | string;
  input_schema?: unknown;
  read_only?: boolean;
  destructive?: boolean;
  http?: CustomToolHTTP;
  script?: { code: string; timeout_ms?: number };
  created_at?: string;
  updated_at?: string;
}

export interface McpServerConfig {
  name: string;
  command?: string;
  args?: string[];
  env?: Record<string, string>;
  dir?: string;
  url?: string;
  headers?: Record<string, string>;
  timeout?: number;
}

export interface McpServer {
  config: McpServerConfig;
  connected: boolean;
  server?: string;
  tools: number;
  error?: string;
}

/* ───────────── Console session (/console/api/session) ───────────── */

export interface ConsoleSession {
  mode: 'password' | 'off';
  authenticated: boolean;
  password_configured: boolean;
}

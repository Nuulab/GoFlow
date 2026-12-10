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

export type ExecutionMode = 'pipeline' | 'loop' | 'swarm' | 'foreman';
export type DeliveryMode = '' | 'tiered' | 'pr' | 'release' | 'fleet' | 'dark';

export interface HarnessConfig {
  backpressure_checks?: ProjectCheck[];
  max_iterations?: number;
  max_duration_seconds?: number;
  max_tokens?: number;
  stall_limit?: number;
  denied_paths?: string[];
  require_checks?: boolean;
}

export interface LoopConfig {
  max_iterations?: number;
  max_duration_seconds?: number;
  max_tokens?: number;
  stall_window?: number;
  auto_commit_each_step?: boolean;
  skip_review_stages?: boolean;
}

export interface SwarmConfig {
  initial_roles?: string[];
  max_peers?: number;
  max_rounds?: number;
  consensus_threshold?: number;
  allow_dynamic_spawn?: boolean;
}

export interface ForemanConfig {
  specialists?: string[];
  max_subtasks?: number;
  max_reassignments?: number;
  parallel_read_only?: boolean;
}

export interface FleetPolicy {
  allowed_labels?: string[];
  allowed_paths?: string[];
  denied_paths?: string[];
  max_files_changed?: number;
  max_lines_changed?: number;
  max_tier?: string;
}

export interface DarkPolicy {
  acknowledge_risk: boolean;
  allow_t3_auto_merge?: boolean;
  max_debt_lines?: number;
  pause_on_debt_threshold?: boolean;
}

export interface SelfImprovementConfig {
  enabled: boolean;
  auto_apply?: boolean;
  min_missions?: number;
  failure_rate_threshold?: number;
}

export interface DiffStats {
  files_changed: number;
  lines_added: number;
  lines_deleted: number;
  changed_paths?: string[];
}

export interface HarnessIteration {
  number: number;
  summary?: string;
  passed: boolean;
  checks?: ReceiptCheck[];
  fingerprint?: string;
  tokens_used?: number;
  duration_ms?: number;
}

export interface HarnessReport {
  mode: ExecutionMode | string;
  iterations: number;
  passed: boolean;
  stop_reason: string;
  stall_count?: number;
  tokens_used: number;
  duration_ms: number;
  diff_stats: DiffStats;
  policy_errors?: string[];
  history?: HarnessIteration[];
  completed_at: string;
}

export interface SwarmPeer {
  id: string;
  role: string;
  write: boolean;
  spawned_by?: string;
  objective?: string;
  status: string;
  created_at: string;
}

export interface SwarmMessage {
  seq: number;
  round: number;
  from: string;
  role: string;
  kind: string;
  content: string;
  created_at: string;
}

export interface SwarmProposal {
  id: string;
  author: string;
  summary: string;
  votes: Record<string, string>;
  created_at: string;
}

export interface SwarmSubtask {
  id: string;
  title: string;
  created_by: string;
  claimed_by?: string;
  status: string;
}

export interface SwarmSummary {
  rounds: number;
  peers: SwarmPeer[];
  messages: SwarmMessage[];
  proposals?: SwarmProposal[];
  subtasks?: SwarmSubtask[];
  winning_proposal?: string;
  converged: boolean;
}

export interface ForemanSubtask {
  id: string;
  title: string;
  role: string;
  instructions: string;
  depends_on?: string[];
  write: boolean;
}

export interface ForemanPlan {
  summary: string;
  subtasks: ForemanSubtask[];
}

export interface ForemanHandoff {
  subtask_id: string;
  title: string;
  role: string;
  passed: boolean;
  summary: string;
  artifacts?: string[];
  blocking_issues?: string[];
  completed_at: string;
}

export interface ForemanSummary {
  plan: ForemanPlan;
  handoffs: ForemanHandoff[];
  reassignments: number;
  passed: boolean;
}

export type TriggerKind = 'ci_failure' | 'error_log' | 'security_alert' | 'sentinel_alert' | 'custom';

export interface TriggerRule {
  id: string;
  project_id: string;
  name: string;
  kind: TriggerKind | string;
  enabled: boolean;
  branch_filter?: string;
  severity_filter?: string[];
  execution_mode?: ExecutionMode | string;
  risk_tier?: string;
  priority?: string;
  labels?: string[];
  cooldown_seconds?: number;
  max_concurrent?: number;
  auto_start: boolean;
  created_at: string;
  updated_at: string;
}

export interface SystemEvent {
  kind: TriggerKind | string;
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
}

export interface TriggerResult {
  matched: boolean;
  deduplicated?: boolean;
  throttled?: boolean;
  reason?: string;
  rule_id?: string;
  fingerprint?: string;
  work_order?: WorkOrder;
  mission?: Mission;
}

export interface Release {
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
  status: string;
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

export interface ComprehensionDebt {
  unreviewed_merges: number;
  unreviewed_lines: number;
  unreviewed_files: number;
  unreviewed_t3: number;
  last_audited_at?: string;
  last_shipped_at?: string;
  warning_active?: boolean;
}

export interface StageTelemetry {
  stage: string;
  runs: number;
  passed: number;
  failed: number;
  errors: number;
  failure_rate: number;
  avg_duration_ms: number;
}

export interface TelemetryReport {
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
  stages: StageTelemetry[];
  comprehension_debt?: ComprehensionDebt;
  generated_at: string;
}

export interface OptimizationProposal {
  id: string;
  project_id: string;
  kind: string;
  title: string;
  rationale: string;
  status: 'pending' | 'applied' | 'rolled_back' | 'rejected' | string;
  target_role?: string;
  prompt_append?: string;
  execution_mode?: string;
  max_iterations?: number;
  stall_limit?: number;
  denied_paths?: string[];
  baseline_failure_rate?: number;
  created_at: string;
  applied_at?: string;
  rolled_back_at?: string;
}

export interface ProjectSettings {
  checks?: ProjectCheck[];
  auto_merge_tiers?: string[];
  shell_allow?: string[];
  model?: string;
  simulated?: boolean;
  execution_mode?: ExecutionMode | string;
  delivery_mode?: DeliveryMode | string;
  harness?: HarnessConfig;
  loop?: LoopConfig;
  swarm?: SwarmConfig;
  foreman?: ForemanConfig;
  fleet?: FleetPolicy;
  dark?: DarkPolicy;
  self_improvement?: SelfImprovementConfig;
  role_prompt_overrides?: Record<string, string>;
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
  execution_mode?: ExecutionMode | string;
  release_id?: string;
  trigger_id?: string;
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
  execution_mode?: ExecutionMode | string;
  delivery_mode?: DeliveryMode | string;
  release_id?: string;
  trigger_id?: string;
  target_branch?: string;
  diff_stats?: DiffStats;
  harness_report?: HarnessReport;
  swarm_summary?: SwarmSummary;
  foreman_summary?: ForemanSummary;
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

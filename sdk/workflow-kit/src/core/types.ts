/** Wire types of the GoFlow Workflow Kit API (mirrors pkg/workflowkit). */

export type JSONSchema = Record<string, any>;

export const TRIGGER_SOURCE = '$trigger';

export type TriggerType = 'event' | 'cron' | 'webhook' | 'manual';
export type NodeType = 'action' | 'condition' | 'parallel' | 'delay' | 'wait_for_event';

export type RuleOp =
  | 'eq' | 'neq' | 'gt' | 'gte' | 'lt' | 'lte'
  | 'contains' | 'not_contains' | 'starts_with' | 'ends_with'
  | 'in' | 'not_in' | 'exists' | 'not_exists' | 'empty' | 'not_empty'
  | 'matches' | 'is_true' | 'is_false';

export interface Rule {
  left: string;
  op: RuleOp | string;
  right?: unknown;
}

export interface Condition {
  match?: 'all' | 'any';
  rules: Rule[];
}

export interface Trigger {
  type: TriggerType | string;
  event?: string;
  filter?: Condition;
  cron?: string;
  /** Assigned by the server for webhook triggers. */
  webhook_token?: string;
}

export interface RetryConfig {
  attempts: number;
  backoff?: string;
  max_backoff?: string;
}

export interface Position {
  x: number;
  y: number;
}

export interface WorkflowNode {
  id: string;
  type: NodeType | string;
  name?: string;
  action?: string;
  inputs?: Record<string, unknown>;
  condition?: Condition;
  delay?: string;
  until?: string;
  event?: string;
  match?: Condition;
  timeout?: string;
  retry?: RetryConfig;
  step_timeout?: string;
  on_error?: 'fail' | 'continue';
  position?: Position;
  disabled?: boolean;
}

export interface WorkflowEdge {
  id?: string;
  from: string;
  to: string;
  /** "true" / "false" on condition nodes. */
  handle?: string;
}

export interface Definition {
  id?: string;
  tenant_id?: string;
  name: string;
  description?: string;
  version?: number;
  enabled?: boolean;
  trigger: Trigger;
  nodes: WorkflowNode[];
  edges: WorkflowEdge[];
  /** "auto" (default) or "manual": use node positions. */
  layout?: 'auto' | 'manual';
  created_at?: string;
  updated_at?: string;
  meta?: Record<string, unknown>;
}

export interface Action {
  kind: string;
  name: string;
  description?: string;
  category?: string;
  icon?: string;
  input_schema?: JSONSchema;
  output_schema?: JSONSchema;
  retry?: RetryConfig;
  timeout?: string;
  source?: string;
}

export interface EventType {
  name: string;
  description?: string;
  schema?: JSONSchema;
}

export interface Catalog {
  actions: Action[];
  events: EventType[];
}

export type Severity = 'error' | 'warning';

export interface Issue {
  severity: Severity;
  code: string;
  message: string;
  node_id?: string;
  edge_id?: string;
  field?: string;
}

export interface Variable {
  path: string;
  type?: string;
  description?: string;
  source: 'event' | 'step' | 'run' | 'incoming' | string;
  node_id?: string;
  conditional?: boolean;
}

export interface KitEvent {
  id?: string;
  name: string;
  data?: Record<string, unknown>;
  tenant_id?: string;
  ts?: string;
}

export type RunStatus = 'running' | 'waiting' | 'completed' | 'failed' | 'cancelled';
export type NodeStatus = 'pending' | 'running' | 'completed' | 'failed' | 'skipped' | 'sleeping' | 'waiting' | 'cancelled';

export interface NodeRun {
  node_id: string;
  status: NodeStatus;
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

export interface Run {
  id: string;
  tenant_id: string;
  workflow_id: string;
  workflow_name: string;
  workflow_version: number;
  status: RunStatus;
  trigger: string;
  event?: KitEvent;
  nodes: Record<string, NodeRun>;
  error?: string;
  failed_node?: string;
  test?: boolean;
  retry_of?: string;
  trace_id?: string;
  started_at: string;
  ended_at?: string;
  duration_ms?: number;
  workflow?: Definition;
}

export interface RunSummary {
  id: string;
  tenant_id: string;
  workflow_id: string;
  workflow_name: string;
  workflow_version: number;
  status: RunStatus;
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

export interface SaveResult {
  workflow: Definition;
  issues: Issue[];
}

export interface ValidateResult {
  valid: boolean;
  issues: Issue[];
  variables: Record<string, Variable[]>;
}

export interface EventResult {
  event_id: string;
  runs: string[];
  resumed: number;
  duplicate?: boolean;
}

export interface Update {
  type: 'ready' | 'run.updated' | 'node.updated' | 'workflow.updated' | 'workflow.deleted' | 'event.received' | string;
  tenant_id?: string;
  workflow_id?: string;
  run_id?: string;
  run?: RunSummary;
  node?: NodeRun;
  event?: KitEvent;
}

export interface RunFilter {
  workflow_id?: string;
  status?: string;
  limit?: number;
  before?: string;
}

export interface TestRunOptions {
  skip_delays?: boolean;
}

/** Error thrown by adapters; `issues` is set for 422 validation failures. */
export class KitError extends Error {
  readonly status: number;
  readonly code?: string;
  readonly issues?: Issue[];
  constructor(message: string, status = 0, code?: string, issues?: Issue[]) {
    super(message);
    this.name = 'KitError';
    this.status = status;
    this.code = code;
    this.issues = issues;
  }
}

/**
 * The data source of the components: the HTTP client (`KitClient`), the
 * in-memory `MockAdapter`, or your own implementation (e.g. proxying through
 * your backend).
 */
export interface KitAdapter {
  catalog(): Promise<Catalog>;
  listWorkflows(): Promise<Definition[]>;
  getWorkflow(id: string): Promise<SaveResult>;
  createWorkflow(def: Definition): Promise<SaveResult>;
  updateWorkflow(def: Definition): Promise<SaveResult>;
  deleteWorkflow(id: string): Promise<void>;
  setEnabled(id: string, enabled: boolean): Promise<SaveResult>;
  duplicateWorkflow(id: string): Promise<SaveResult>;
  validate(def: Definition): Promise<ValidateResult>;
  testRun(def: Definition, event?: Partial<KitEvent>, options?: TestRunOptions): Promise<Run>;
  runWorkflow(id: string, data?: Record<string, unknown>): Promise<Run>;
  listRuns(filter?: RunFilter): Promise<{ runs: RunSummary[]; next_before?: string }>;
  getRun(id: string): Promise<Run>;
  cancelRun(id: string): Promise<Run>;
  retryRun(id: string, options?: { from_start?: boolean }): Promise<Run>;
  sendEvent(event: KitEvent): Promise<EventResult>;
  /** Live updates; returns an unsubscribe function. */
  subscribe(filter: { workflow_id?: string; run_id?: string }, onUpdate: (u: Update) => void): () => void;
  /** Base URL used to show webhook URLs (optional). */
  webhookUrl?(token: string): string;
}

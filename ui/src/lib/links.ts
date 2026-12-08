// Traceability links: how a span's attributes map to console screens, and
// how a record finds its trace. The attribute names are the ones GoFlow's
// instrumentation records (pkg/trace); unknown attributes are shown as-is.
import type { SpanData } from '@/types/api';

export interface RecordLink {
  kind: 'job' | 'workflow' | 'agent' | 'tool' | 'llm' | 'mission' | 'stage' | 'project' | 'work_order';
  label: string;
  value: string;
  to: string;
}

const enc = encodeURIComponent;

/**
 * Attribute keys for each kind of record. The first key is the one GoFlow's
 * instrumentation records (pkg/trace/attrs.go) and the one record lookups
 * search by; the rest are OpenTelemetry-style names other sources use.
 */
export const attrKeys = {
  job: ['job_id', 'job.id', 'goflow.job.id'],
  workflow: ['run_id', 'workflow.run_id', 'goflow.workflow.run_id'],
  workflowName: ['workflow', 'workflow.name'],
  agent: ['agent_id', 'agent.id', 'goflow.agent.id'],
  tool: ['tool', 'tool.name', 'goflow.tool.name'],
  model: ['model', 'llm.model', 'gen_ai.request.model'],
  provider: ['provider', 'llm.provider', 'gen_ai.system'],
  mission: ['mission.id', 'mission_id', 'factory.mission.id'],
  project: ['project.id', 'project_id', 'factory.project.id'],
  workOrder: ['work_order.id', 'work_order_id', 'factory.work_order.id'],
  stage: ['stage', 'stage.name'],
} as const;

export function attr(span: Pick<SpanData, 'attrs'> | undefined, keys: readonly string[]): string | undefined {
  const a = span?.attrs;
  if (!a) return undefined;
  for (const k of keys) {
    const v = a[k];
    if (v !== undefined && v !== null && v !== '') return String(v);
  }
  return undefined;
}

/** The chain job → workflow → agent → tool → llm (and mission → stage) that a span belongs to. */
export function linksForSpan(span: SpanData): RecordLink[] {
  const out: RecordLink[] = [];
  const job = attr(span, attrKeys.job);
  if (job) out.push({ kind: 'job', label: 'Job', value: job, to: `/queues/jobs/${enc(job)}` });
  const wf = attr(span, attrKeys.workflow);
  if (wf) out.push({ kind: 'workflow', label: 'Workflow run', value: wf, to: `/workflows/${enc(wf)}` });
  const agent = attr(span, attrKeys.agent);
  if (agent) out.push({ kind: 'agent', label: 'Agent', value: agent, to: `/agents/${enc(agent)}` });
  const tool = attr(span, attrKeys.tool) ?? (span.kind === 'tool' ? span.name : undefined);
  if (tool) out.push({ kind: 'tool', label: 'Tool', value: tool, to: `/tools?tab=catalog&q=${enc(tool)}` });
  const model = attr(span, attrKeys.model);
  const provider = attr(span, attrKeys.provider);
  if (provider || model) out.push({ kind: 'llm', label: 'Model', value: [provider, model].filter(Boolean).join(' · '), to: '/gateway' });
  const project = attr(span, attrKeys.project);
  if (project) out.push({ kind: 'project', label: 'Project', value: project, to: `/factory/projects/${enc(project)}` });
  const mission = attr(span, attrKeys.mission);
  if (mission) out.push({ kind: 'mission', label: 'Mission', value: mission, to: `/factory/missions/${enc(mission)}` });
  const wo = attr(span, attrKeys.workOrder);
  if (wo) out.push({ kind: 'work_order', label: 'Work order', value: wo, to: `/factory/work-orders/${enc(wo)}` });
  return out;
}

export type RecordKind = 'job' | 'workflow' | 'agent' | 'mission';

/** The attribute a record's spans carry: job_id, run_id, agent_id or mission.id. */
export function recordAttr(kind: RecordKind, id: string): string {
  const key = { job: attrKeys.job[0], workflow: attrKeys.workflow[0], agent: attrKeys.agent[0], mission: attrKeys.mission[0] }[kind];
  return `${key}:${id}`;
}

/** Trace search for a record, e.g. every trace of a job: /traces?attr=job_id:<id>. */
export function tracesFor(kind: RecordKind, id: string): string {
  return `/traces?attr=${enc(recordAttr(kind, id))}&window=all`;
}

export function traceLink(traceId: string, spanId?: string): string {
  return `/traces/${enc(traceId)}${spanId ? `?span=${enc(spanId)}` : ''}`;
}

// Project operations panels: Self-Healing Triggers, Release Factory batches,
// Telemetry & Self-Improving Factory optimizations, and Dark Comprehension Debt.
import { Activity, CheckCircle2, Package, Play, Plus, RotateCcw, ShieldAlert, Sparkles, Trash2, Zap } from 'lucide-react';
import * as React from 'react';
import { toast } from 'sonner';
import { PageBody, Section } from '@/components/console/page';
import { KeyChip, RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { TonePill } from '@/components/console/status';
import { Alert } from '@/components/ui/alert';
import { Chip } from '@/components/ui/badge';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Segmented } from '@/components/ui/toggle-group';
import {
  useAcknowledgeComprehensionDebt,
  useComprehensionDebt,
  useFactoryOptimizations,
  useFactoryReleases,
  useFactoryTelemetry,
  useFactoryTriggers,
  useOptimizationActions,
  useReleaseActions,
  useTriggerActions,
} from '@/data/factory';
import { errorMessage } from '@/lib/api';
import { duration, percent, shortSha } from '@/lib/format';
import type { OptimizationProposal, Project, Release, TriggerKind, TriggerRule, WorkOrder } from '@/types/api';
import { ExecutionModePill, factoryUnavailable } from './common';

export function TriggersPanel({ project }: { project: Project }) {
  const query = useFactoryTriggers(project.id);
  const actions = useTriggerActions(project.id);
  const [name, setName] = React.useState('Heal CI failures');
  const [kind, setKind] = React.useState<TriggerKind>('ci_failure');
  const [mode, setMode] = React.useState('loop');
  const [branch, setBranch] = React.useState('');
  const [simTitle, setSimTitle] = React.useState('Unit tests failed on main');
  const [simLogs, setSimLogs] = React.useState('');

  return (
    <PageBody className="flex flex-col gap-6">
      <Section title="Event triggers (Self-Healing CI)">
        <p className="mb-3 max-w-[72ch] text-sm text-muted-foreground">
          Automatically spin up self-healing missions when CI builds fail, error logs spike, security alerts arrive, or Sentinel fires. Duplicate fingerprints are coalesced within the cooldown window.
        </p>
        <form
          className="mb-4 flex flex-wrap items-end gap-3 rounded-lg border border-border bg-card p-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!name.trim()) return;
            actions.create.mutate(
              {
                name: name.trim(),
                kind,
                execution_mode: mode,
                branch_filter: branch.trim() || undefined,
                auto_start: true,
              },
              {
                onSuccess: (r) => {
                  toast.success(`Created trigger "${r.name}"`);
                  setName('');
                },
                onError: (err) => toast.error("Couldn't create trigger", { description: errorMessage(err) }),
              },
            );
          }}
        >
          <Field label="Rule name" htmlFor="tr-name" className="min-w-[180px] flex-1">
            <Input id="tr-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="Heal main CI" />
          </Field>
          <div className="flex flex-col gap-1">
            <span className="text-sm font-medium">Event kind</span>
            <Segmented
              label="Event kind"
              value={kind}
              onValueChange={(v) => setKind(v as TriggerKind)}
              items={[
                { value: 'ci_failure', label: 'CI failure' },
                { value: 'error_log', label: 'Error log' },
                { value: 'security_alert', label: 'Security' },
                { value: 'sentinel_alert', label: 'Sentinel' },
              ]}
            />
          </div>
          <div className="flex flex-col gap-1">
            <span className="text-sm font-medium">Mode</span>
            <Segmented
              label="Trigger execution mode"
              value={mode}
              onValueChange={setMode}
              items={[
                { value: 'loop', label: 'Loop' },
                { value: 'pipeline', label: 'Pipeline' },
                { value: 'swarm', label: 'Swarm' },
                { value: 'foreman', label: 'Foreman' },
              ]}
            />
          </div>
          <Field label="Branch filter" htmlFor="tr-branch" optional className="w-36">
            <Input id="tr-branch" value={branch} onChange={(e) => setBranch(e.target.value)} placeholder="main" className="font-mono text-xs" />
          </Field>
          <Button type="submit" size="sm" loading={actions.create.isPending} disabled={!name.trim()}>
            <Plus /> Add trigger
          </Button>
        </form>

        <QueryState query={query} what="triggers" unavailable={factoryUnavailable}>
          {(rules: TriggerRule[]) =>
            rules.length === 0 ? (
              <EmptyState icon={Zap}>No trigger rules on {project.key} yet. Add one above to turn CI failures or alerts into autonomous fixes.</EmptyState>
            ) : (
              <ul className="flex flex-col gap-2">
                {rules.map((r) => (
                  <li key={r.id} className="flex flex-wrap items-center gap-3 rounded-lg border border-border bg-card px-4 py-3">
                    <span className="font-medium">{r.name}</span>
                    <Chip className="font-mono">{r.kind}</Chip>
                    <ExecutionModePill mode={r.execution_mode} showDefault />
                    {r.branch_filter ? <Chip className="font-mono">branch:{r.branch_filter}</Chip> : null}
                    <TonePill tone={r.enabled ? 'success' : 'neutral'}>{r.enabled ? 'Enabled' : 'Paused'}</TonePill>
                    <span className="text-xs text-muted-foreground">
                      cooldown {r.cooldown_seconds ?? 900}s · max {r.max_concurrent ?? 2} concurrent
                    </span>
                    <Button
                      size="xs"
                      variant="ghost"
                      className="ml-auto text-danger-text"
                      loading={actions.remove.isPending}
                      onClick={() =>
                        actions.remove.mutate(r.id, {
                          onSuccess: () => toast.success(`Removed trigger "${r.name}"`),
                          onError: (err) => toast.error("Couldn't delete trigger", { description: errorMessage(err) }),
                        })
                      }
                    >
                      <Trash2 /> Remove
                    </Button>
                  </li>
                ))}
              </ul>
            )
          }
        </QueryState>
      </Section>

      <Section title="Send test event">
        <form
          className="flex max-w-[720px] flex-col gap-3 rounded-lg border border-border bg-card p-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!simTitle.trim()) return;
            actions.ingest.mutate(
              {
                kind,
                source: 'console',
                title: simTitle.trim(),
                branch: branch.trim() || project.repo?.default_branch || 'main',
                logs: simLogs.trim() || undefined,
              },
              {
                onSuccess: (res) => {
                  if (!res.matched) toast.info(res.reason || 'No trigger rule matched this event');
                  else if (res.deduplicated) toast.info('Deduplicated within cooldown window');
                  else if (res.throttled) toast.warning('Throttled by max_concurrent limit');
                  else toast.success(`Fired rule: created ${res.work_order?.key ?? 'work order'}${res.mission ? ` & started ${res.mission.key}` : ''}`);
                },
                onError: (err) => toast.error("Couldn't ingest event", { description: errorMessage(err) }),
              },
            );
          }}
        >
          <Field label="Event title" htmlFor="ev-title">
            <Input id="ev-title" value={simTitle} onChange={(e) => setSimTitle(e.target.value)} />
          </Field>
          <Field label="Failure logs / stack trace" htmlFor="ev-logs" optional>
            <Textarea id="ev-logs" rows={3} value={simLogs} onChange={(e) => setSimLogs(e.target.value)} className="font-mono text-xs" />
          </Field>
          <div className="flex justify-end">
            <Button type="submit" size="sm" variant="secondary" loading={actions.ingest.isPending} disabled={!simTitle.trim()}>
              <Zap /> Ingest {kind} event
            </Button>
          </div>
        </form>
      </Section>
    </PageBody>
  );
}

const releaseTone = (status: string) => {
  if (status === 'promoted') return 'success' as const;
  if (status === 'awaiting_approval') return 'warn' as const;
  if (status === 'rejected' || status === 'failed') return 'danger' as const;
  return 'info' as const;
};

export function ReleasesPanel({ project, workOrders }: { project: Project; workOrders: WorkOrder[] }) {
  const query = useFactoryReleases(project.id);
  const actions = useReleaseActions(project.id);
  const [name, setName] = React.useState('');
  const [selectedIds, setSelectedIds] = React.useState<Set<string>>(new Set());
  const [approver, setApprover] = React.useState('alice');

  const toggle = (id: string) =>
    setSelectedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });

  return (
    <PageBody className="flex flex-col gap-6">
      <Section title="Batch release (Release Factory)">
        <p className="mb-3 max-w-[72ch] text-sm text-muted-foreground">
          Group multiple work orders into one staged release branch (<code className="font-mono">release/&lt;key&gt;</code>), build them in parallel, verify them together with a single signed batch receipt, and promote to <code className="font-mono">{project.repo?.default_branch || 'main'}</code> on one approval.
        </p>
        <form
          className="mb-4 flex flex-col gap-3 rounded-lg border border-border bg-card p-4"
          onSubmit={(e) => {
            e.preventDefault();
            if (!name.trim() || selectedIds.size === 0) return;
            actions.create.mutate(
              { name: name.trim(), work_order_ids: [...selectedIds] },
              {
                onSuccess: (rel) => {
                  toast.success(`Scoped release ${rel.key}`);
                  setName('');
                  setSelectedIds(new Set());
                },
                onError: (err) => toast.error("Couldn't create release", { description: errorMessage(err) }),
              },
            );
          }}
        >
          <div className="flex flex-wrap items-end gap-3">
            <Field label="Release name" htmlFor="rel-name" className="min-w-[220px] flex-1">
              <Input id="rel-name" value={name} onChange={(e) => setName(e.target.value)} placeholder="v0.3.0 Auth & Billing batch" />
            </Field>
            <Field label="Approver name" htmlFor="rel-approver" className="w-40">
              <Input id="rel-approver" value={approver} onChange={(e) => setApprover(e.target.value)} />
            </Field>
            <Button type="submit" size="sm" loading={actions.create.isPending} disabled={!name.trim() || selectedIds.size === 0}>
              <Package /> Create release ({selectedIds.size})
            </Button>
          </div>
          {workOrders.length > 0 ? (
            <div className="flex flex-wrap gap-1.5">
              {workOrders.map((wo) => {
                const on = selectedIds.has(wo.id);
                return (
                  <button
                    key={wo.id}
                    type="button"
                    onClick={() => toggle(wo.id)}
                    className={`inline-flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs transition-colors ${
                      on ? 'border-foreground bg-accent font-medium text-foreground' : 'border-border text-muted-foreground hover:bg-accent/60'
                    }`}
                  >
                    <span className="font-mono">{wo.key}</span>
                    <span className="max-w-[220px] truncate">{wo.title}</span>
                  </button>
                );
              })}
            </div>
          ) : (
            <p className="text-xs text-muted-foreground">Create work orders on this project first to scope a release batch.</p>
          )}
        </form>

        <QueryState query={query} what="releases" unavailable={factoryUnavailable}>
          {(releases: Release[]) =>
            releases.length === 0 ? (
              <EmptyState icon={Package}>No releases scoped for {project.key} yet.</EmptyState>
            ) : (
              <ul className="flex flex-col gap-3">
                {releases.map((rel) => (
                  <li key={rel.id} className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4">
                    <div className="flex flex-wrap items-center gap-2">
                      <KeyChip value={rel.key} />
                      <span className="font-medium">{rel.name}</span>
                      <TonePill tone={releaseTone(rel.status)}>{rel.status.replace('_', ' ')}</TonePill>
                      <Chip className="font-mono">{rel.branch}</Chip>
                      {rel.head_sha ? <Chip className="font-mono">head {shortSha(rel.head_sha)}</Chip> : null}
                      <span className="ml-auto text-xs text-muted-foreground">
                        {rel.work_order_ids.length} work orders · <RelTime value={rel.updated_at} />
                      </span>
                    </div>
                    {rel.error ? <p className="font-mono text-xs text-danger-text">{rel.error}</p> : null}
                    <div className="flex flex-wrap items-center gap-2 pt-1">
                      {rel.status === 'planning' ? (
                        <Button
                          size="xs"
                          loading={actions.start.isPending}
                          onClick={() =>
                            actions.start.mutate(rel.id, {
                              onSuccess: () => toast.success(`Started missions for ${rel.key}`),
                              onError: (err) => toast.error("Couldn't start release", { description: errorMessage(err) }),
                            })
                          }
                        >
                          <Play /> Start missions
                        </Button>
                      ) : null}
                      {rel.status === 'building' ? (
                        <Button
                          size="xs"
                          variant="secondary"
                          loading={actions.assemble.isPending}
                          onClick={() =>
                            actions.assemble.mutate(rel.id, {
                              onSuccess: (r) => toast.success(`${r.key} is ${r.status}`),
                              onError: (err) => toast.error("Couldn't assemble release", { description: errorMessage(err) }),
                            })
                          }
                        >
                          <Package /> Assemble & verify batch
                        </Button>
                      ) : null}
                      {rel.status === 'awaiting_approval' ? (
                        <>
                          <Button
                            size="xs"
                            loading={actions.approve.isPending}
                            onClick={() =>
                              actions.approve.mutate(
                                { id: rel.id, decided_by: approver.trim() || 'reviewer', comment: 'Approved from console' },
                                {
                                  onSuccess: () => toast.success(`Promoted ${rel.key} to default branch`),
                                  onError: (err) => toast.error("Couldn't approve release", { description: errorMessage(err) }),
                                },
                              )
                            }
                          >
                            <CheckCircle2 /> Approve & promote
                          </Button>
                          <Button
                            size="xs"
                            variant="outline"
                            className="text-danger-text"
                            loading={actions.reject.isPending}
                            onClick={() =>
                              actions.reject.mutate(
                                { id: rel.id, decided_by: approver.trim() || 'reviewer', comment: 'Rejected from console' },
                                {
                                  onSuccess: () => toast.info(`Rejected ${rel.key}`),
                                  onError: (err) => toast.error("Couldn't reject release", { description: errorMessage(err) }),
                                },
                              )
                            }
                          >
                            Reject
                          </Button>
                        </>
                      ) : null}
                    </div>
                  </li>
                ))}
              </ul>
            )
          }
        </QueryState>
      </Section>
    </PageBody>
  );
}

export function TelemetryAndOptimizePanel({ project }: { project: Project }) {
  const telemetry = useFactoryTelemetry(project.id);
  const optimizations = useFactoryOptimizations(project.id);
  const debt = useComprehensionDebt(project.id);
  const optActions = useOptimizationActions(project.id);
  const ackDebt = useAcknowledgeComprehensionDebt(project.id);

  return (
    <PageBody className="flex flex-col gap-6">
      {debt.data && (debt.data.unreviewed_merges > 0 || project.settings?.delivery_mode === 'dark') ? (
        <Section title="Dark Factory comprehension debt">
          {debt.data.warning_active ? (
            <Alert tone="warn" title="Comprehension debt threshold exceeded">
              Unreviewed code merged in Dark Factory mode crossed your configured line budget. Audit the recent merges and acknowledge below to reset the ledger.
            </Alert>
          ) : null}
          <div className="mt-2 flex flex-wrap items-center gap-4 rounded-lg border border-border bg-card p-4 text-sm">
            <div>
              <div className="text-xs text-muted-foreground">Unreviewed merges</div>
              <div className="text-lg font-semibold tabular-nums">{debt.data.unreviewed_merges}</div>
            </div>
            <div>
              <div className="text-xs text-muted-foreground">Unreviewed lines</div>
              <div className="text-lg font-semibold tabular-nums">{debt.data.unreviewed_lines}</div>
            </div>
            <div>
              <div className="text-xs text-muted-foreground">Files touched</div>
              <div className="text-lg font-semibold tabular-nums">{debt.data.unreviewed_files}</div>
            </div>
            <div>
              <div className="text-xs text-muted-foreground">Unreviewed T3</div>
              <div className="text-lg font-semibold tabular-nums">{debt.data.unreviewed_t3}</div>
            </div>
            <Button
              size="sm"
              variant="outline"
              className="ml-auto"
              loading={ackDebt.isPending}
              disabled={debt.data.unreviewed_merges === 0}
              onClick={() =>
                ackDebt.mutate(undefined, {
                  onSuccess: () => toast.success('Comprehension debt acknowledged and reset'),
                  onError: (err) => toast.error("Couldn't reset comprehension debt", { description: errorMessage(err) }),
                })
              }
            >
              <ShieldAlert /> Acknowledge audit
            </Button>
          </div>
        </Section>
      ) : null}

      <Section title="Factory telemetry">
        <QueryState query={telemetry} what="telemetry" unavailable={factoryUnavailable}>
          {(rep) => (
            <div className="flex flex-col gap-4">
              <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-5">
                <div className="rounded-lg border border-border bg-card p-3">
                  <div className="text-xs text-muted-foreground">Missions</div>
                  <div className="text-lg font-semibold tabular-nums">{rep.total_missions}</div>
                </div>
                <div className="rounded-lg border border-border bg-card p-3">
                  <div className="text-xs text-muted-foreground">Merge rate</div>
                  <div className="text-lg font-semibold tabular-nums">{percent(rep.merge_rate) ?? '0%'}</div>
                </div>
                <div className="rounded-lg border border-border bg-card p-3">
                  <div className="text-xs text-muted-foreground">Failure rate</div>
                  <div className="text-lg font-semibold tabular-nums">{percent(rep.failure_rate) ?? '0%'}</div>
                </div>
                <div className="rounded-lg border border-border bg-card p-3">
                  <div className="text-xs text-muted-foreground">Avg QA failures</div>
                  <div className="text-lg font-semibold tabular-nums">{rep.avg_qa_failures.toFixed(2)}</div>
                </div>
                <div className="rounded-lg border border-border bg-card p-3">
                  <div className="text-xs text-muted-foreground">Bottleneck stage</div>
                  <div className="font-mono text-sm font-semibold">{rep.bottleneck_stage || 'None'}</div>
                </div>
              </div>
              {rep.stages?.length ? (
                <div className="overflow-x-auto rounded-lg border border-border bg-card">
                  <table className="w-full text-sm">
                    <thead>
                      <tr className="border-b border-border text-left text-xs text-muted-foreground">
                        <th className="px-3 py-2">Stage</th>
                        <th className="px-3 py-2 text-right">Runs</th>
                        <th className="px-3 py-2 text-right">Passed</th>
                        <th className="px-3 py-2 text-right">Failed</th>
                        <th className="px-3 py-2 text-right">Failure rate</th>
                        <th className="px-3 py-2 text-right">Avg duration</th>
                      </tr>
                    </thead>
                    <tbody>
                      {rep.stages.map((s) => (
                        <tr key={s.stage} className="border-b border-border last:border-b-0">
                          <td className="px-3 py-2 font-mono text-xs">{s.stage}</td>
                          <td className="px-3 py-2 text-right tabular-nums">{s.runs}</td>
                          <td className="px-3 py-2 text-right tabular-nums">{s.passed}</td>
                          <td className="px-3 py-2 text-right tabular-nums">{s.failed + s.errors}</td>
                          <td className="px-3 py-2 text-right tabular-nums">{percent(s.failure_rate) ?? '0%'}</td>
                          <td className="px-3 py-2 text-right tabular-nums">{duration(s.avg_duration_ms) ?? '—'}</td>
                        </tr>
                      ))}
                    </tbody>
                  </table>
                </div>
              ) : null}
            </div>
          )}
        </QueryState>
      </Section>

      <Section title="Self-improving optimizations">
        <div className="mb-3 flex flex-wrap items-center justify-between gap-2">
          <p className="max-w-[70ch] text-sm text-muted-foreground">
            Run the meta-agent over mission telemetry to propose auditable prompt updates, harness tuning, execution-mode switches, or path guardrails. Every applied proposal snapshots prior settings for one-click rollback.
          </p>
          <Button
            size="sm"
            loading={optActions.propose.isPending}
            onClick={() =>
              optActions.propose.mutate(undefined, {
                onSuccess: (res) => toast.success(`Generated ${res.optimizations.length} proposal${res.optimizations.length === 1 ? '' : 's'}`),
                onError: (err) => toast.error("Couldn't run meta-agent", { description: errorMessage(err) }),
              })
            }
          >
            <Sparkles /> Analyze & propose
          </Button>
        </div>

        <QueryState query={optimizations} what="optimizations" unavailable={factoryUnavailable}>
          {(props: OptimizationProposal[]) =>
            props.length === 0 ? (
              <EmptyState icon={Activity}>No optimization proposals yet. Run missions, then click Analyze &amp; propose.</EmptyState>
            ) : (
              <ul className="flex flex-col gap-3">
                {props.map((o) => (
                  <li key={o.id} className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-medium">{o.title}</span>
                      <Chip className="font-mono">{o.kind}</Chip>
                      <TonePill tone={o.status === 'applied' ? 'success' : o.status === 'rolled_back' ? 'warn' : 'neutral'}>{o.status.replace('_', ' ')}</TonePill>
                      {o.target_role ? <Chip className="font-mono">role:{o.target_role}</Chip> : null}
                      {o.execution_mode ? <ExecutionModePill mode={o.execution_mode} showDefault /> : null}
                      <span className="ml-auto text-xs text-muted-foreground">
                        <RelTime value={o.created_at} />
                      </span>
                    </div>
                    <p className="text-sm text-muted-foreground">{o.rationale}</p>
                    {o.prompt_append ? <pre className="overflow-x-auto rounded bg-muted p-2 font-mono text-xs">{o.prompt_append}</pre> : null}
                    <div className="flex items-center gap-2 pt-1">
                      {o.status === 'pending' ? (
                        <Button
                          size="xs"
                          loading={optActions.apply.isPending}
                          onClick={() =>
                            optActions.apply.mutate(o.id, {
                              onSuccess: () => toast.success(`Applied "${o.title}"`),
                              onError: (err) => toast.error("Couldn't apply proposal", { description: errorMessage(err) }),
                            })
                          }
                        >
                          <CheckCircle2 /> Apply
                        </Button>
                      ) : null}
                      {o.status === 'applied' ? (
                        <Button
                          size="xs"
                          variant="outline"
                          loading={optActions.rollback.isPending}
                          onClick={() =>
                            optActions.rollback.mutate(o.id, {
                              onSuccess: () => toast.info(`Rolled back "${o.title}"`),
                              onError: (err) => toast.error("Couldn't roll back proposal", { description: errorMessage(err) }),
                            })
                          }
                        >
                          <RotateCcw /> Rollback
                        </Button>
                      ) : null}
                    </div>
                  </li>
                ))}
              </ul>
            )
          }
        </QueryState>
      </Section>
    </PageBody>
  );
}

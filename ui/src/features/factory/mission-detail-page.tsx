// A mission (record header, stage lanes, receipt
// panel): where it is, what each stage did, the signed receipt and its
// verification, the merge decision, approvals, the pull request and the trace.
import { ChartGantt, ChevronRight, CircleStop, GitBranch, GitPullRequest, RotateCcw, ShieldCheck } from 'lucide-react';
import * as React from 'react';
import { Link, useParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { Page, PageBody, PageHeader, Section } from '@/components/console/page';
import { CopyButton, ExternalAnchor, KeyChip, MonoBlock, RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusIcon, StatusPill, TonePill } from '@/components/console/status';
import { Alert } from '@/components/ui/alert';
import { ConfirmDialog } from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { Chip } from '@/components/ui/badge';
import { Skeleton } from '@/components/ui/skeleton';
import { Tooltip } from '@/components/ui/tooltip';
import { useApprovals, useMission, useMissionActions, useReceipt, useVerifyReceipt, useWorkOrder } from '@/data/factory';
import { errorMessage, isUnavailable } from '@/lib/api';
import { cn } from '@/lib/cn';
import { duration, elapsed, shortSha, tokens } from '@/lib/format';
import { useNow } from '@/lib/hooks';
import { traceLink } from '@/lib/links';
import { RecordTrace } from '@/components/console/record-trace';
import { pushRecent } from '@/lib/recents';
import { statusOf } from '@/status/status-map';
import type { Approval, Mission, Receipt, Stage, VerifyResult } from '@/types/api';
import { ApprovalCard, approvalSubject, DecisionDialog } from './approvals';
import { currentStage, DeliveryModePill, ExecutionModePill, factoryUnavailable, isTerminal, missionSpan, ProjectChip, RiskPill, sortedStages, useProjectMap } from './common';

/** Stage strip: done, current (alarmed in danger), future. */
function StageStrip({ m }: { m: Mission }) {
  const stages = sortedStages(m);
  const cur = currentStage(m);
  if (!stages.length) return null;
  return (
    <ol aria-label="Stages" className="flex flex-wrap items-center gap-1">
      {stages.map((s, i) => {
        const st = statusOf('stage', s.status);
        const done = st.tone === 'success' || s.status === 'skipped';
        const current = !isTerminal(m.status) ? s.name === cur?.name : st.tone === 'danger' && s.name === cur?.name;
        const alarmed = current && (st.tone === 'danger' || st.tone === 'warn');
        return (
          <li key={s.name} className="flex items-center gap-1">
            {i > 0 ? <ChevronRight className="size-3 text-subtle-foreground" aria-hidden /> : null}
            <span
              aria-current={current ? 'step' : undefined}
              aria-label={`${s.name}: ${st.label}`}
              className={cn(
                'inline-flex h-7 items-center gap-1.5 rounded-lg px-2 font-mono text-xs',
                current && !alarmed && 'bg-accent font-medium',
                alarmed && 'bg-danger-subtle text-danger-text',
                !current && !done && 'text-muted-foreground',
              )}
            >
              {done || current ? <StatusIcon glyph={st.glyph} tone={st.tone} size={12} /> : null}
              {s.name}
            </span>
          </li>
        );
      })}
    </ol>
  );
}

/** One lane per stage of the factory's linear stages. */
function StageLane({ s, now }: { s: Stage; now: number }) {
  const st = statusOf('stage', s.status);
  const ms = elapsed(s.started_at, s.finished_at, now);
  const failed = st.tone === 'danger';
  const errored = s.status === 'error';
  return (
    <li
      aria-label={`${s.name}: ${st.label}${s.attempts && s.attempts > 1 ? `, attempt ${s.attempts}` : ''}${ms !== null ? `, ${duration(ms)}` : ''}`}
      className={cn(
        'flex flex-col gap-1 rounded-lg border border-border bg-card px-3 py-2',
        failed && 'shadow-[inset_2px_0_0_var(--danger)]',
        errored && 'bg-muted shadow-[inset_2px_0_0_var(--warn)]',
      )}
    >
      <div className="flex min-h-6 flex-wrap items-center gap-x-3 gap-y-1">
        <span className="w-24 shrink-0 font-mono text-xs font-medium">{s.name}</span>
        <StatusPill machine="stage" value={s.status} />
        {s.role ? <span className="text-xs text-muted-foreground">{s.role}</span> : null}
        {s.attempts && s.attempts > 1 ? <span className={cn('text-xs tabular-nums', failed ? 'text-danger-text' : 'text-warn-text')}>attempt {s.attempts}</span> : null}
        <span className="ml-auto flex items-center gap-2">
          {ms !== null ? (
            <span className="text-xs text-muted-foreground tabular-nums">
              {duration(ms)}
              {!s.finished_at && s.started_at ? ' so far' : ''}
            </span>
          ) : (
            <span className="text-xs text-subtle-foreground">Not started</span>
          )}
          {s.trace_id ? (
            <Tooltip content={`Open the ${s.name} stage in its trace`}>
              <Button size="xs" variant="ghost" asChild>
                <Link to={traceLink(s.trace_id, s.span_id)} aria-label={`Open the ${s.name} stage trace`}>
                  <ChartGantt /> Trace
                </Link>
              </Button>
            </Tooltip>
          ) : null}
        </span>
      </div>
      {s.summary ? <p className="pl-0 text-sm text-foreground sm:pl-[108px]">{s.summary}</p> : null}
      {s.error ? <p className="pl-0 font-mono text-xs break-words whitespace-pre-wrap text-danger-text sm:pl-[108px]">{s.error}</p> : null}
    </li>
  );
}

function ReceiptPanel({ receiptId, mission }: { receiptId?: string; mission: Mission }) {
  const receipt = useReceipt(receiptId);
  const verify = useVerifyReceipt();
  const [result, setResult] = React.useState<VerifyResult | null>(null);
  React.useEffect(() => setResult(null), [receiptId]);
  if (!receiptId) {
    return (
      <div className="rounded-lg border border-border bg-card p-4 text-sm text-muted-foreground">
        No receipt yet. {isTerminal(mission.status) ? 'This mission ended before its checks ran.' : 'The checks write a signed receipt when they finish.'}
      </div>
    );
  }
  if (receipt.isPending) {
    return (
      <div className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4">
        <Skeleton className="h-5 w-48" />
        <Skeleton className="h-4 w-full" />
        <Skeleton className="h-4 w-2/3" />
      </div>
    );
  }
  if (receipt.isError) {
    return (
      <Alert tone={isUnavailable(receipt.error) ? 'neutral' : 'danger'} title={`Couldn't load receipt ${receiptId}.`}>
        {errorMessage(receipt.error)}
      </Alert>
    );
  }
  const r: Receipt = receipt.data;
  const checks = r.checks ?? [];
  const failed = checks.filter((c) => c.status === 'fail').length;
  const sig = result ? (result.valid ? 'verified' : 'not_verified') : null;
  return (
    <section data-gf="receipt-panel" aria-label={`Receipt for ${mission.key} at ${shortSha(r.head_sha) ?? 'unknown head'}, ${statusOf('receipt', r.verdict).label}`} className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4">
      {result && !result.valid ? (
        <Alert tone="danger" title="This receipt's signature does not verify, so it proves nothing.">
          {result.reason ?? 'The server gave no reason.'}
        </Alert>
      ) : null}
      <div className="flex flex-wrap items-center gap-2">
        <StatusPill machine="receipt" value={result && !result.valid ? 'not_verified' : r.verdict} variant="pill" />
        <Chip>Mission {mission.key}</Chip>
        {r.head_sha ? (
          <Tooltip content={r.head_sha}>
            <span className="inline-flex items-center">
              <Chip className="font-mono">head {shortSha(r.head_sha)}</Chip>
              <CopyButton value={r.head_sha} label="Copy head SHA" />
            </span>
          </Tooltip>
        ) : null}
        {mission.attempt ? <span className="text-xs text-muted-foreground tabular-nums">attempt {mission.attempt}</span> : null}
        <span className="ml-auto flex items-center gap-2">
          <Button
            size="sm"
            variant="secondary"
            loading={verify.isPending}
            onClick={() =>
              verify.mutate(r, {
                onSuccess: (v) => {
                  setResult(v);
                  if (v.valid) toast.success('The receipt signature verifies');
                },
                onError: (e) => toast.error("Couldn't verify the receipt", { description: errorMessage(e) }),
              })
            }
          >
            <ShieldCheck /> Verify signature
          </Button>
        </span>
      </div>
      <p className={cn('flex flex-wrap items-center gap-1.5 text-xs', sig === 'not_verified' ? 'text-danger-text' : 'text-muted-foreground')}>
        <ShieldCheck className="size-3" strokeWidth={1.5} aria-hidden />
        {r.signature ? (
          <>
            Signed{r.key_id ? <> with key <span className="font-mono">{r.key_id}</span></> : null}
            {' · '}
            {sig === 'verified' ? <span className="text-success-text">verified just now</span> : sig === 'not_verified' ? 'signature not verified' : 'not verified yet'}
          </>
        ) : (
          <span className="text-danger-text">Unsigned: this receipt carries no signature</span>
        )}
        {r.repo ? <span className="font-mono"> · {r.repo}</span> : null}
        {r.branch ? <span className="font-mono"> · {r.branch}</span> : null}
        <span>
          {' · '}
          <RelTime value={r.created_at} />
        </span>
      </p>
      {checks.length ? (
        <table className="w-full border-separate border-spacing-0 text-sm" aria-label="Checks">
          <thead>
            <tr>
              <th scope="col" className="h-8 border-b border-border pr-3 text-left text-xs font-medium text-muted-foreground">
                Check
              </th>
              <th scope="col" className="h-8 border-b border-border pr-3 text-left text-xs font-medium text-muted-foreground">
                Result
              </th>
              <th scope="col" className="h-8 border-b border-border text-right text-xs font-medium text-muted-foreground">
                Duration
              </th>
            </tr>
          </thead>
          <tbody>
            {checks.map((c) => (
              <React.Fragment key={c.name}>
                <tr>
                  <td className="h-8 border-b border-border pr-3 font-mono text-xs">{c.name}</td>
                  <td className="border-b border-border pr-3">
                    <StatusPill machine="check" value={c.status} variant="pill" />
                  </td>
                  <td className="border-b border-border text-right text-xs tabular-nums">{duration(c.duration_ms) ?? <span className="text-muted-foreground">Unknown</span>}</td>
                </tr>
                {c.output_tail && c.status !== 'pass' ? (
                  <tr>
                    <td colSpan={3} className="border-b border-border py-2">
                      <MonoBlock value={c.output_tail} label={`${c.name} output`} maxHeight="max-h-48" />
                    </td>
                  </tr>
                ) : null}
              </React.Fragment>
            ))}
          </tbody>
        </table>
      ) : (
        <p className="text-sm text-warn-text">This receipt lists no checks, so it shows nothing was tested.</p>
      )}
      <p className="text-xs text-muted-foreground">
        {checks.length} checks · {failed} failed · receipt <span className="font-mono">{r.id}</span>
      </p>
      {mission.merge_decision ? (
        <div className="flex flex-wrap items-center gap-2 border-t border-border pt-3 text-sm">
          <span className="text-xs text-muted-foreground">Merge decision</span>
          <StatusPill machine="merge_decision" value={mission.merge_decision.decision} variant="pill" />
          {mission.merge_decision.tier ? <span className="font-mono text-xs text-muted-foreground">{mission.merge_decision.tier}</span> : null}
          {mission.merge_decision.reason ? <span>{mission.merge_decision.reason}</span> : null}
        </div>
      ) : null}
    </section>
  );
}

function AlertLine({ m, approvals, onDecide, onRetry, retrying }: { m: Mission; approvals: Approval[]; onDecide: (a: Approval) => void; onRetry: () => void; retrying: boolean }) {
  const pending = approvals.find((a) => a.status === 'pending');
  const failedStage = sortedStages(m).find((s) => ['failed', 'fail', 'blocked'].includes(s.status));
  if (pending) {
    return (
      <div role="status" className="flex min-h-9 items-center gap-2 border-b border-border bg-warn-subtle px-page py-1.5">
        <StatusIcon glyph="hand" tone="warn" />
        <span className="text-sm">Waiting on a person: {approvalSubject(pending, m)}.</span>
        <Button size="xs" variant="outline" className="ml-auto" onClick={() => onDecide(pending)}>
          Decide
        </Button>
      </div>
    );
  }
  if (m.status === 'failed' || m.status === 'blocked') {
    return (
      <div role="status" className="flex min-h-9 items-center gap-2 border-b border-border bg-danger-subtle px-page py-1.5">
        <StatusIcon glyph="x" tone="danger" />
        <span className="min-w-0 truncate text-sm">
          {failedStage ? `Failed at ${failedStage.name}${failedStage.error ? `: ${failedStage.error}` : '.'}` : 'This mission failed.'}
        </span>
        <Button size="xs" variant="outline" className="ml-auto" loading={retrying} onClick={onRetry}>
          Retry
        </Button>
      </div>
    );
  }
  if (m.merge_decision?.decision === 'blocked') {
    return (
      <div role="status" className="flex min-h-9 items-center gap-2 border-b border-border bg-danger-subtle px-page py-1.5">
        <StatusIcon glyph="slash" tone="danger" />
        <span className="text-sm">Not merging: {m.merge_decision.reason ?? 'the merge decision blocked it'}.</span>
      </div>
    );
  }
  return null;
}

function MissionView({ m }: { m: Mission }) {
  const wo = useWorkOrder(m.work_order_id);
  const approvals = useApprovals();
  const actions = useMissionActions();
  const pmap = useProjectMap();
  const now = useNow(isTerminal(m.status) ? 60_000 : 1000).getTime();
  const [confirmCancel, setConfirmCancel] = React.useState(false);
  const [deciding, setDeciding] = React.useState<{ a: Approval; d: 'approve' | 'reject' } | null>(null);
  const project = pmap.get(m.project_id);
  const mine = (approvals.data ?? []).filter((a) => a.mission_id === m.id).sort((a, b) => Date.parse(b.requested_at) - Date.parse(a.requested_at));
  const title = wo.data?.title ?? `Mission ${m.key}`;
  const span = missionSpan(m);
  const stages = sortedStages(m);
  const passed = stages.filter((s) => statusOf('stage', s.status).tone === 'success').length;
  useCrumbs([{ label: 'Factory' }, { label: 'Missions', to: '/factory/missions' }, { label: m.key, mono: true }]);
  React.useEffect(() => pushRecent({ kind: 'mission', id: m.key, label: title, to: `/factory/missions/${encodeURIComponent(m.id)}` }), [m.id, m.key, title]);
  const retry = () =>
    actions.retry.mutate(m.id, {
      onSuccess: () => toast.success(`Retrying ${m.key}`),
      onError: (e) => toast.error(`Couldn't retry ${m.key}`, { description: errorMessage(e) }),
    });

  return (
    <Page>
      <PageHeader
        title={title}
        keyText={m.key}
        subtitle={
          <>
            Mission on {project?.key ?? 'its project'}. Started <RelTime value={new Date(span.start).toISOString()} />, {duration((span.end ?? now) - span.start)}
            {span.end ? '' : ' so far'}. {passed} of {stages.length} stages passed.
          </>
        }
        meta={
          <>
            <StatusPill machine="mission" value={m.status} variant="pill" />
            <ProjectChip project={project} />
            {wo.data ? <KeyChip value={wo.data.key} to={`/factory/projects/${encodeURIComponent(m.project_id)}?wo=${encodeURIComponent(m.work_order_id)}`} /> : null}
            {m.branch ? (
              <span className="inline-flex items-center">
                <Chip className="font-mono">
                  <GitBranch strokeWidth={1.5} aria-hidden /> {m.branch}
                </Chip>
                <CopyButton value={m.branch} label="Copy branch name" />
              </span>
            ) : null}
            {m.head_sha ? (
              <Tooltip content={m.head_sha}>
                <Chip className="font-mono">{shortSha(m.head_sha)}</Chip>
              </Tooltip>
            ) : null}
            {wo.data?.risk_tier ? <RiskPill tier={wo.data.risk_tier} /> : null}
            <ExecutionModePill mode={m.execution_mode} />
            <DeliveryModePill mode={m.delivery_mode} />
            {m.diff_stats ? (
              <Chip className="font-mono">
                {m.diff_stats.files_changed}f +{m.diff_stats.lines_added}/-{m.diff_stats.lines_deleted}
              </Chip>
            ) : null}
            {m.merge_decision ? <StatusPill machine="merge_decision" value={m.merge_decision.decision} variant="pill" /> : null}
            {m.usage ? (
              <Tooltip content={`${m.usage.tokens_in ?? 0} in, ${m.usage.tokens_out ?? 0} out`}>
                <span className="text-xs text-muted-foreground tabular-nums">
                  {tokens(m.usage.tokens_in ?? 0)} in · {tokens(m.usage.tokens_out ?? 0)} out
                </span>
              </Tooltip>
            ) : null}
          </>
        }
        actions={
          <>
            {m.trace_id ? (
              <Button variant="outline" size="sm" asChild>
                <Link to={traceLink(m.trace_id)}>
                  <ChartGantt /> Open trace
                </Link>
              </Button>
            ) : (
              <Tooltip content="This mission recorded no trace id.">
                <Button variant="outline" size="sm" aria-disabled className="text-muted-foreground" onClick={(e) => e.preventDefault()}>
                  <ChartGantt /> No trace
                </Button>
              </Tooltip>
            )}
            {m.pr ? (
              <Button variant="outline" size="sm" asChild>
                <a href={m.pr.url} target="_blank" rel="noopener noreferrer">
                  <GitPullRequest /> Open PR #{m.pr.number} on GitHub
                </a>
              </Button>
            ) : null}
            {['failed', 'blocked', 'cancelled'].includes(m.status) ? (
              <Button size="sm" loading={actions.retry.isPending} onClick={retry}>
                <RotateCcw /> Retry mission
              </Button>
            ) : null}
            {!isTerminal(m.status) ? (
              <Button size="sm" variant="outline" className="text-danger-text" onClick={() => setConfirmCancel(true)}>
                <CircleStop /> Cancel mission
              </Button>
            ) : null}
          </>
        }
      />
      <AlertLine m={m} approvals={mine} onDecide={(a) => setDeciding({ a, d: 'approve' })} onRetry={retry} retrying={actions.retry.isPending} />
      <PageBody className="flex flex-col gap-6">
        <StageStrip m={m} />
        <div className="grid gap-6 2xl:grid-cols-2">
          <Section title="Stages">
            {stages.length ? (
              <ol className="flex flex-col gap-2" aria-label="Stage lanes">
                {stages.map((s) => (
                  <StageLane key={s.name} s={s} now={now} />
                ))}
              </ol>
            ) : (
              <p className="text-sm text-muted-foreground">No stages recorded yet.</p>
            )}
          </Section>
          <Section title="Receipt">
            <ReceiptPanel receiptId={m.receipt_id} mission={m} />
          </Section>
        </div>
        <Section title="Trace">
          <RecordTrace kind="mission" id={m.id} traceId={m.trace_id || undefined} live={!isTerminal(m.status)} />
        </Section>
        {m.harness_report ? (
          <Section title="Agent harness report">
            <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <TonePill tone={m.harness_report.passed ? 'success' : 'danger'}>{m.harness_report.passed ? 'Passed' : 'Halted'}</TonePill>
                <ExecutionModePill mode={m.harness_report.mode} showDefault />
                <Chip className="font-mono">stop: {m.harness_report.stop_reason}</Chip>
                <span className="text-xs text-muted-foreground tabular-nums">
                  {m.harness_report.iterations} iterations · {tokens(m.harness_report.tokens_used) ?? 0} tokens · {duration(m.harness_report.duration_ms) ?? '—'}
                </span>
              </div>
              {m.harness_report.policy_errors?.length ? (
                <Alert tone="danger" title="Harness policy violations">
                  {m.harness_report.policy_errors.join('; ')}
                </Alert>
              ) : null}
              {m.harness_report.history?.length ? (
                <ol className="flex flex-col gap-1.5">
                  {m.harness_report.history.map((it) => (
                    <li key={it.number} className="flex flex-wrap items-center gap-2 rounded border border-border px-3 py-1.5 text-xs">
                      <span className="font-mono font-medium">#{it.number}</span>
                      <TonePill tone={it.passed ? 'success' : 'warn'}>{it.passed ? 'pass' : 'retry'}</TonePill>
                      {it.summary ? <span className="min-w-0 flex-1 truncate">{it.summary}</span> : null}
                      {it.duration_ms ? <span className="text-muted-foreground tabular-nums">{duration(it.duration_ms)}</span> : null}
                    </li>
                  ))}
                </ol>
              ) : null}
            </div>
          </Section>
        ) : null}
        {m.swarm_summary ? (
          <Section title="Agent swarm collaboration">
            <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <TonePill tone={m.swarm_summary.converged ? 'success' : 'warn'}>{m.swarm_summary.converged ? 'Converged' : 'Did not converge'}</TonePill>
                <Chip className="font-mono">{m.swarm_summary.rounds} rounds</Chip>
                <Chip className="font-mono">{m.swarm_summary.peers.length} peers</Chip>
                {m.swarm_summary.winning_proposal ? <Chip className="font-mono">winner: {m.swarm_summary.winning_proposal}</Chip> : null}
              </div>
              <div className="flex flex-wrap gap-1.5">
                {m.swarm_summary.peers.map((peer) => (
                  <span key={peer.id} className="inline-flex items-center gap-1 rounded border border-border px-2 py-0.5 font-mono text-xs">
                    {peer.id} ({peer.role}){peer.write ? ' ✎' : ''}
                  </span>
                ))}
              </div>
              {m.swarm_summary.messages?.length ? (
                <ul className="flex max-h-64 flex-col gap-1.5 overflow-y-auto">
                  {m.swarm_summary.messages.map((msg) => (
                    <li key={msg.seq} className="rounded border border-border px-3 py-1.5 text-xs">
                      <span className="font-mono font-medium">R{msg.round} {msg.from}</span>{' '}
                      <span className="text-muted-foreground">[{msg.kind}]</span>: {msg.content}
                    </li>
                  ))}
                </ul>
              ) : null}
            </div>
          </Section>
        ) : null}
        {m.foreman_summary ? (
          <Section title="Foreman orchestration">
            <div className="flex flex-col gap-3 rounded-lg border border-border bg-card p-4 text-sm">
              <div className="flex flex-wrap items-center gap-2">
                <TonePill tone={m.foreman_summary.passed ? 'success' : 'danger'}>{m.foreman_summary.passed ? 'Passed' : 'Failed'}</TonePill>
                <Chip className="font-mono">{m.foreman_summary.handoffs.length} handoffs</Chip>
                <Chip className="font-mono">{m.foreman_summary.reassignments} reassignments</Chip>
              </div>
              {m.foreman_summary.plan?.summary ? <p className="text-sm text-muted-foreground">{m.foreman_summary.plan.summary}</p> : null}
              <ol className="flex flex-col gap-1.5">
                {m.foreman_summary.handoffs.map((h) => (
                  <li key={`${h.subtask_id}-${h.completed_at}`} className="flex flex-col gap-1 rounded border border-border px-3 py-2 text-xs">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-mono font-medium">{h.subtask_id}</span>
                      <Chip className="font-mono">{h.role}</Chip>
                      <TonePill tone={h.passed ? 'success' : 'danger'}>{h.passed ? 'pass' : 'blocked'}</TonePill>
                      <span className="font-medium">{h.title}</span>
                    </div>
                    {h.summary ? <p className="text-muted-foreground">{h.summary}</p> : null}
                    {h.blocking_issues?.length ? <p className="text-danger-text">Blocking: {h.blocking_issues.join('; ')}</p> : null}
                  </li>
                ))}
              </ol>
            </div>
          </Section>
        ) : null}
        <Section title="Approvals">
          {approvals.isError && isUnavailable(approvals.error) ? (
            <p className="text-sm text-muted-foreground">The approvals API isn't available on this server.</p>
          ) : mine.length ? (
            <div className="flex max-w-[960px] flex-col gap-2">
              {mine.map((a) => (
                <ApprovalCard key={a.id} approval={a} mission={m} project={project} onDecide={(x, d) => setDeciding({ a: x, d })} />
              ))}
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">No approvals for this mission. {m.merge_decision?.decision === 'auto_merge' ? 'It merges on its receipt.' : ''}</p>
          )}
        </Section>
        {wo.data?.acceptance_criteria?.length ? (
          <Section title="Acceptance criteria">
            <ol className="flex max-w-[72ch] list-decimal flex-col gap-1 pl-5 text-sm">
              {wo.data.acceptance_criteria.map((c, i) => (
                <li key={i}>{c}</li>
              ))}
            </ol>
          </Section>
        ) : null}
        {m.pr ? (
          <p className="text-sm">
            Pull request: <ExternalAnchor href={m.pr.url}>#{m.pr.number} on GitHub</ExternalAnchor>
          </p>
        ) : null}
      </PageBody>
      <ConfirmDialog
        open={confirmCancel}
        onOpenChange={setConfirmCancel}
        title={`Cancel ${m.key}?`}
        description="Its running stage stops and the mission ends as cancelled. You can retry it later."
        confirmLabel="Cancel mission"
        cancelLabel="Keep running"
        destructive
        loading={actions.cancel.isPending}
        onConfirm={() =>
          actions.cancel.mutate(m.id, {
            onSuccess: () => {
              toast.success(`Cancelled ${m.key}`);
              setConfirmCancel(false);
            },
            onError: (e) => toast.error(`Couldn't cancel ${m.key}`, { description: errorMessage(e) }),
          })
        }
      />
      <DecisionDialog approval={deciding?.a ?? null} decision={deciding?.d ?? 'approve'} onOpenChange={(o) => !o && setDeciding(null)} subject={deciding ? approvalSubject(deciding.a, m) : ''} />
    </Page>
  );
}

export function MissionDetailPage() {
  const { missionId = '' } = useParams();
  const query = useMission(missionId);
  useCrumbs(query.data ? null : [{ label: 'Factory' }, { label: 'Missions', to: '/factory/missions' }, { label: missionId, mono: true }]);
  return (
    <QueryState query={query} what="this mission" unavailable={factoryUnavailable} notFound={<>Mission {missionId} doesn't exist.</>}>
      {(m) => (m ? <MissionView m={m} /> : <EmptyState icon={ChartGantt}>No mission.</EmptyState>)}
    </QueryState>
  );
}

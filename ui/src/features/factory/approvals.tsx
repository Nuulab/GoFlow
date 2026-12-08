// Approval cards and the decision dialog. Decisions are never
// optimistic: the buttons wait for the server.
import { CircleCheckBig, GitMerge, ShieldCheck, type LucideIcon } from 'lucide-react';
import * as React from 'react';
import { Link } from 'react-router';
import { toast } from 'sonner';
import { RelTime } from '@/components/console/primitives';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input, Textarea } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { useDecideApproval } from '@/data/factory';
import { errorMessage } from '@/lib/api';
import { humanize } from '@/status/status-map';
import { setPrefs, usePrefs } from '@/lib/prefs';
import type { Approval, Mission, Project } from '@/types/api';
import { ProjectChip } from './common';

const kindIcon: Record<string, LucideIcon> = { merge: GitMerge, merge_approval: GitMerge, receipt: ShieldCheck };

export function DecisionDialog({ approval, decision, onOpenChange, subject }: { approval: Approval | null; decision: 'approve' | 'reject'; onOpenChange: (o: boolean) => void; subject: string }) {
  const decide = useDecideApproval();
  const prefs = usePrefs();
  const [comment, setComment] = React.useState('');
  const [name, setName] = React.useState(prefs.displayName);
  React.useEffect(() => {
    if (approval) {
      setComment('');
      setName(prefs.displayName);
      decide.reset();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [approval?.id, decision]);
  const minLen = decision === 'reject' ? 10 : 0;
  const tooShort = comment.trim().replace(/\s/g, '').length < minLen;
  const submit = () => {
    if (!approval || tooShort || !name.trim()) return;
    if (name.trim() !== prefs.displayName) setPrefs({ displayName: name.trim() });
    decide.mutate(
      { id: approval.id, decision, comment: comment.trim(), decided_by: name.trim() },
      {
        onSuccess: () => {
          toast.success(`${decision === 'approve' ? 'Approved' : 'Rejected'} ${subject}`);
          onOpenChange(false);
        },
      },
    );
  };
  return (
    <Dialog open={!!approval} onOpenChange={(o) => !decide.isPending && onOpenChange(o)}>
      <DialogContent size="md">
        <DialogHeader>
          <DialogTitle>{decision === 'approve' ? `Approve ${subject}?` : `Reject ${subject}?`}</DialogTitle>
          <DialogDescription>
            {decision === 'approve' ? 'The mission continues to its next stage. This decision is recorded with your name.' : 'The mission stops at this approval. This decision is recorded with your name and reason.'}
          </DialogDescription>
        </DialogHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') submit();
          }}
        >
          <DialogBody>
            <Field label={decision === 'reject' ? 'Reason' : 'Comment'} htmlFor="decision-comment" optional={decision === 'approve'} help={decision === 'reject' ? `At least ${minLen} characters. ${comment.trim().length} so far.` : undefined}>
              <Textarea id="decision-comment" rows={4} value={comment} onChange={(e) => setComment(e.target.value)} autoFocus />
            </Field>
            <Field label="Decided by" htmlFor="decision-name" help="Saved in this browser for your next decision.">
              <Input id="decision-name" value={name} onChange={(e) => setName(e.target.value)} maxLength={80} />
            </Field>
            {decide.isError ? <p className="text-sm text-danger-text">{errorMessage(decide.error)}</p> : null}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={decide.isPending}>
              Cancel
            </Button>
            <Button type="submit" variant={decision === 'reject' ? 'destructive' : 'default'} loading={decide.isPending} disabled={tooShort || !name.trim()}>
              {decision === 'approve' ? 'Approve' : 'Reject'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function approvalSubject(a: Approval, m?: Mission): string {
  return `${humanize(a.kind).toLowerCase()} for ${m?.key ?? a.mission_id}`;
}

export function ApprovalCard({ approval, mission, project, onDecide }: { approval: Approval; mission?: Mission; project?: Project; onDecide: (a: Approval, d: 'approve' | 'reject') => void }) {
  const Icon = kindIcon[approval.kind] ?? CircleCheckBig;
  const pending = approval.status === 'pending';
  return (
    <article data-gf="approval-card" className="flex flex-col gap-2 rounded-lg border border-border bg-card p-4">
      <div className="flex flex-wrap items-center gap-2">
        <Icon className="size-4 shrink-0 text-muted-foreground" strokeWidth={1.5} aria-hidden />
        <h3 className="min-w-0 flex-1 truncate text-sm font-medium">
          {humanize(approval.kind)} for <span className="font-mono text-xs">{mission?.key ?? approval.mission_id}</span>
        </h3>
        <StatusPill machine="approval" value={approval.status} variant="pill" />
        <Button size="sm" variant="secondary" asChild>
          <Link to={`/factory/missions/${encodeURIComponent(approval.mission_id)}`}>Open mission</Link>
        </Button>
      </div>
      <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
        <span>{humanize(approval.kind)}</span>
        <span aria-hidden>·</span>
        {project ? <ProjectChip project={project} /> : null}
        {project ? <span aria-hidden>·</span> : null}
        <span>
          requested <RelTime value={approval.requested_at} />
        </span>
        {mission?.merge_decision?.reason ? (
          <>
            <span aria-hidden>·</span>
            <span className="truncate">{mission.merge_decision.reason}</span>
          </>
        ) : null}
      </p>
      {pending ? (
        <div className="flex gap-2">
          <Button size="sm" onClick={() => onDecide(approval, 'approve')}>
            Approve
          </Button>
          <Button size="sm" variant="secondary" onClick={() => onDecide(approval, 'reject')}>
            Reject
          </Button>
        </div>
      ) : (
        <p className="text-xs text-muted-foreground">
          {humanize(approval.status)} by {approval.decided_by ?? 'someone'} <RelTime value={approval.decided_at} />
          {approval.comment ? <span className="mt-1 block text-sm text-foreground">“{approval.comment}”</span> : null}
        </p>
      )}
    </article>
  );
}

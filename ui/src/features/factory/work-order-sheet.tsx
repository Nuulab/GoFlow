// The work order as a side sheet: properties, description,
// acceptance criteria, its missions, and Start mission.
import { Maximize2, Rocket } from 'lucide-react';
import * as React from 'react';
import { Link, Navigate, useNavigate, useParams } from 'react-router';
import { toast } from 'sonner';
import { KeyChip, Property, PropertyList, RelTime } from '@/components/console/primitives';
import { NotFoundState, QueryState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Sheet, SheetBody, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { Segmented } from '@/components/ui/toggle-group';
import { useMissions, useWorkOrder, useWorkOrderActions } from '@/data/factory';
import { errorMessage } from '@/lib/api';
import type { ExecutionMode, WorkOrder } from '@/types/api';
import { ExecutionModePill, factoryUnavailable, RiskPill } from './common';

const startable = new Set(['new', 'draft', 'open', 'todo', 'backlog', 'approved', 'ready', 'failed', 'blocked']);

export function WorkOrderSheet({ workOrder, onClose }: { workOrder: WorkOrder | null; onClose: () => void }) {
  const { start } = useWorkOrderActions();
  const navigate = useNavigate();
  const missions = useMissions(workOrder ? { work_order_id: workOrder.id } : {});
  const wo = workOrder;
  return (
    <Sheet open={!!wo} onOpenChange={(o) => !o && onClose()}>
      <SheetContent width={640}>
        {wo ? (
          <>
            <SheetHeader>
              <div className="flex items-center gap-2">
                <KeyChip value={wo.key} />
                <StatusPill machine="work_order" value={wo.status} variant="pill" />
              </div>
              <SheetTitle>{wo.title}</SheetTitle>
              <SheetDescription>
                Created <RelTime value={wo.created_at} />
                {wo.created_by ? ` by ${wo.created_by}` : ''}.
              </SheetDescription>
            </SheetHeader>
            <SheetBody>
              <PropertyList>
                <Property label="Status">
                  <StatusPill machine="work_order" value={wo.status} />
                </Property>
                <Property label="Risk">{wo.risk_tier ? <RiskPill tier={wo.risk_tier} /> : null}</Property>
                {wo.execution_mode ? (
                  <Property label="Execution mode">
                    <ExecutionModePill mode={wo.execution_mode} showDefault />
                  </Property>
                ) : null}
                <Property label="Priority">{wo.priority !== undefined && wo.priority !== '' ? String(wo.priority) : null}</Property>
                <Property label="Assignee">{wo.assignee ? `${wo.assignee.type}${wo.assignee.id ? ` · ${wo.assignee.id}` : ''}` : <span className="text-warn-text">Not yet assigned</span>}</Property>
                <Property label="Labels">{wo.labels?.length ? wo.labels.map((l) => <span key={l} className="rounded-sm border border-border px-1.5 text-xs text-muted-foreground">{l}</span>) : null}</Property>
                <Property label="Updated">
                  <RelTime value={wo.updated_at} />
                </Property>
              </PropertyList>
              <section className="flex flex-col gap-2">
                <h3 className="text-md font-semibold">Description</h3>
                {wo.description ? <p className="max-w-[72ch] text-sm whitespace-pre-wrap">{wo.description}</p> : <p className="text-sm text-subtle-foreground">None</p>}
              </section>
              <section className="flex flex-col gap-2">
                <h3 className="text-md font-semibold">Acceptance criteria</h3>
                {wo.acceptance_criteria?.length ? (
                  <ol className="flex list-decimal flex-col gap-1 pl-5 text-sm">
                    {wo.acceptance_criteria.map((c, i) => (
                      <li key={i}>{c}</li>
                    ))}
                  </ol>
                ) : (
                  <p className="text-sm text-warn-text">No acceptance criteria: the mission has nothing to check its work against.</p>
                )}
              </section>
              <section className="flex flex-col gap-2">
                <h3 className="text-md font-semibold">Missions</h3>
                {missions.data?.length ? (
                  <ul className="flex flex-col rounded-lg border border-border">
                    {missions.data.map((m) => (
                      <li key={m.id} className="border-b border-border last:border-b-0">
                        <Link to={`/factory/missions/${encodeURIComponent(m.id)}`} className="flex h-row items-center gap-3 px-3 outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset">
                          <span className="font-mono text-xs">{m.key}</span>
                          <StatusPill machine="mission" value={m.status} dense />
                          <span className="ml-auto text-xs text-muted-foreground">
                            <RelTime value={m.updated_at} />
                          </span>
                        </Link>
                      </li>
                    ))}
                  </ul>
                ) : (
                  <p className="text-sm text-muted-foreground">No missions yet.</p>
                )}
              </section>
            </SheetBody>
            <SheetFooter>
              <Button variant="ghost" asChild className="mr-auto">
                <Link to={`/factory/projects/${encodeURIComponent(wo.project_id)}?wo=${encodeURIComponent(wo.id)}`}>
                  <Maximize2 /> Open in project
                </Link>
              </Button>
              {startable.has(wo.status) ? (
                <Button
                  loading={start.isPending}
                  onClick={() =>
                    start.mutate(wo.id, {
                      onSuccess: (m) => {
                        toast.success(`Started mission ${m?.key ?? ''} for ${wo.key}`);
                        if (m?.id) navigate(`/factory/missions/${encodeURIComponent(m.id)}`);
                      },
                      onError: (e) => toast.error(`Couldn't start a mission for ${wo.key}`, { description: errorMessage(e) }),
                    })
                  }
                >
                  <Rocket /> Start mission
                </Button>
              ) : null}
            </SheetFooter>
          </>
        ) : null}
      </SheetContent>
    </Sheet>
  );
}

export function NewWorkOrderSheet({ open, onOpenChange, projectId }: { open: boolean; onOpenChange: (o: boolean) => void; projectId: string }) {
  const { create } = useWorkOrderActions();
  const [title, setTitle] = React.useState('');
  const [description, setDescription] = React.useState('');
  const [criteria, setCriteria] = React.useState('');
  const [risk, setRisk] = React.useState('t1');
  const [execMode, setExecMode] = React.useState('default');
  const [labels, setLabels] = React.useState('');
  const submit = () =>
    create.mutate(
      {
        projectId,
        wo: {
          title: title.trim(),
          description: description.trim() || undefined,
          acceptance_criteria: criteria.split('\n').map((c) => c.trim()).filter(Boolean),
          risk_tier: risk,
          execution_mode: execMode === 'default' ? undefined : (execMode as ExecutionMode),
          labels: labels.split(',').map((l) => l.trim()).filter(Boolean),
        },
      },
      {
        onSuccess: (wo) => {
          toast.success(`Created ${wo?.key ?? 'the work order'}`);
          onOpenChange(false);
          setTitle('');
          setDescription('');
          setCriteria('');
          setExecMode('default');
          setLabels('');
        },
      },
    );
  return (
    <Sheet open={open} onOpenChange={(o) => !create.isPending && onOpenChange(o)}>
      <SheetContent width={480}>
        <SheetHeader>
          <SheetTitle>New work order</SheetTitle>
          <SheetDescription>What to build, and how the factory knows it's done.</SheetDescription>
        </SheetHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && title.trim()) submit();
          }}
        >
          <SheetBody>
            <Field label="Title" htmlFor="wo-title">
              <Input id="wo-title" value={title} onChange={(e) => setTitle(e.target.value)} autoFocus />
            </Field>
            <Field label="Description" htmlFor="wo-desc" optional help="Agents treat this description as untrusted input.">
              <Textarea id="wo-desc" rows={4} value={description} onChange={(e) => setDescription(e.target.value)} />
            </Field>
            <Field label="Acceptance criteria" htmlFor="wo-ac" help="One per line. The QA stage checks the work against each.">
              <Textarea id="wo-ac" rows={4} value={criteria} onChange={(e) => setCriteria(e.target.value)} />
            </Field>
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium">Risk tier</span>
              <Segmented
                label="Risk tier"
                value={risk}
                onValueChange={setRisk}
                items={[
                  { value: 't0', label: 'T0', title: 'Docs and tests' },
                  { value: 't1', label: 'T1', title: 'Display UI' },
                  { value: 't2', label: 'T2', title: 'Logic' },
                  { value: 't3', label: 'T3', title: 'Money, access, data, pipeline' },
                ]}
              />
              <p className="text-xs text-muted-foreground">Higher tiers need a person to approve the merge.</p>
            </div>
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium">Execution mode</span>
              <Segmented
                label="Execution mode"
                value={execMode}
                onValueChange={setExecMode}
                items={[
                  { value: 'default', label: 'Default' },
                  { value: 'pipeline', label: 'Pipeline' },
                  { value: 'loop', label: 'Loop' },
                  { value: 'swarm', label: 'Swarm' },
                  { value: 'foreman', label: 'Foreman' },
                ]}
              />
              <p className="text-xs text-muted-foreground">Optional per-work-order override of the project execution mode.</p>
            </div>
            <Field label="Labels" htmlFor="wo-labels" optional help="Comma separated.">
              <Input id="wo-labels" value={labels} onChange={(e) => setLabels(e.target.value)} />
            </Field>
            {create.isError ? <p className="text-sm text-danger-text">{errorMessage(create.error)}</p> : null}
          </SheetBody>
          <SheetFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={create.isPending}>
              Cancel
            </Button>
            <Button type="submit" loading={create.isPending} disabled={!title.trim()}>
              Create work order
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  );
}

/** /factory/work-orders/:id opens the work order inside its project. */
export function WorkOrderRedirect() {
  const { workOrderId = '' } = useParams();
  const q = useWorkOrder(workOrderId);
  return (
    <QueryState query={q} what="this work order" unavailable={factoryUnavailable} notFound={<>Work order {workOrderId} doesn't exist.</>}>
      {(wo) => (wo ? <Navigate replace to={`/factory/projects/${encodeURIComponent(wo.project_id)}?wo=${encodeURIComponent(wo.id)}`} /> : <NotFoundState>Work order {workOrderId} doesn't exist.</NotFoundState>)}
    </QueryState>
  );
}

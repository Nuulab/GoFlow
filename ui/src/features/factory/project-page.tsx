// A project: its work orders as a board by status or as a list, with the
// new work order sheet and the work order sheet.
import { List, Package, Plus, Rocket, Sparkles, SquareKanban, Trash2, Zap } from 'lucide-react';
import * as React from 'react';
import { useNavigate, useParams, useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { useKeys } from '@/app/shortcuts';
import { Board, BoardCard } from '@/components/console/board';
import { Page, PageHeader } from '@/components/console/page';
import { KeyChip, RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusIcon, StatusPill, TonePill } from '@/components/console/status';
import { ConfirmDialog } from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Segmented } from '@/components/ui/toggle-group';
import { Tooltip } from '@/components/ui/tooltip';
import { useProject, useProjectActions, useWorkOrders } from '@/data/factory';
import { errorMessage } from '@/lib/api';
import { cn } from '@/lib/cn';
import { count } from '@/lib/format';
import { pushRecent } from '@/lib/recents';
import { statusOf, statusOrder } from '@/status/status-map';
import type { Project, WorkOrder } from '@/types/api';
import { DeliveryModePill, ExecutionModePill, factoryUnavailable, ProjectTile, RiskPill } from './common';
import { ReleasesPanel, TelemetryAndOptimizePanel, TriggersPanel } from './project-ops-panels';
import { NewWorkOrderSheet, WorkOrderSheet } from './work-order-sheet';

function WorkOrderCard({ wo, onOpen }: { wo: WorkOrder; onOpen: () => void }) {
  return (
    <BoardCard>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <KeyChip value={wo.key} />
        {wo.risk_tier && wo.risk_tier !== 't0' && wo.risk_tier !== 't1' ? <RiskPill tier={wo.risk_tier} /> : null}
      </div>
      <button type="button" onClick={onOpen} className="line-clamp-2 text-left text-sm font-medium outline-none hover:underline focus-visible:underline">
        {wo.title}
      </button>
      <div className="flex flex-wrap items-center gap-1.5">
        {(wo.labels ?? []).slice(0, 3).map((l) => (
          <span key={l} className="inline-flex h-5 items-center rounded-sm border border-border px-1.5 text-xs text-muted-foreground">
            {l}
          </span>
        ))}
        {!wo.acceptance_criteria?.length ? (
          <Tooltip content="No acceptance criteria">
            <span className="inline-flex items-center gap-1 text-xs text-warn-text">
              <StatusIcon glyph="alert" tone="warn" size={12} /> No criteria
            </span>
          </Tooltip>
        ) : null}
        {wo.mission_ids?.length ? (
          <span className="ml-auto inline-flex items-center gap-1 text-xs text-muted-foreground">
            <Rocket className="size-3" strokeWidth={1.5} aria-hidden /> {wo.mission_ids.length}
          </span>
        ) : null}
      </div>
    </BoardCard>
  );
}

function WorkOrderList({ items, onOpen }: { items: WorkOrder[]; onOpen: (wo: WorkOrder) => void }) {
  const groups = new Map<string, WorkOrder[]>();
  for (const w of items) groups.set(w.status, [...(groups.get(w.status) ?? []), w]);
  const order = statusOrder('work_order');
  const keys = [...groups.keys()].sort((a, b) => ((order.indexOf(a) + 1 || 99) - (order.indexOf(b) + 1 || 99)));
  const [closed, setClosed] = React.useState<Set<string>>(new Set());
  return (
    <div role="list" aria-label="Work orders" className="flex flex-col">
      {keys.map((k) => {
        const s = statusOf('work_order', k);
        const open = !closed.has(k);
        const list = groups.get(k)!;
        return (
          <div key={k} role="group" aria-label={`${s.label}, ${list.length}`}>
            <button
              type="button"
              aria-expanded={open}
              onClick={() => setClosed((p) => (open ? new Set(p).add(k) : new Set([...p].filter((x) => x !== k))))}
              className="sticky top-0 z-10 flex h-8 w-full items-center gap-2 bg-muted px-page text-left outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
            >
              <StatusIcon glyph={s.glyph} tone={s.tone} />
              <span className="text-sm font-medium">{s.label}</span>
              <span className="text-xs text-muted-foreground tabular-nums">{list.length}</span>
            </button>
            {open
              ? list.map((wo) => (
                  <div role="listitem" key={wo.id}>
                    <button
                      type="button"
                      onClick={() => onOpen(wo)}
                      className="flex h-row w-full items-center gap-3 border-b border-border px-page text-left outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                    >
                      <span className="w-24 shrink-0 font-mono text-xs text-muted-foreground">{wo.key}</span>
                      <span className="min-w-0 flex-1 truncate font-medium">{wo.title}</span>
                      <span className="hidden w-[180px] shrink-0 md:block">{wo.risk_tier ? <RiskPill tier={wo.risk_tier} /> : null}</span>
                      <span className="hidden w-[120px] shrink-0 sm:block">
                        <StatusPill machine="work_order" value={wo.status} dense />
                      </span>
                      <span className="w-[72px] shrink-0 text-right text-xs text-muted-foreground">
                        <RelTime value={wo.updated_at} />
                      </span>
                    </button>
                  </div>
                ))
              : null}
          </div>
        );
      })}
    </div>
  );
}

function ProjectView({ project }: { project: Project }) {
  const [params, setParams] = useSearchParams();
  const rawView = params.get('view');
  const view = rawView === 'list' || rawView === 'triggers' || rawView === 'releases' || rawView === 'optimize' ? rawView : 'board';
  const openWo = params.get('wo');
  const [q, setQ] = React.useState('');
  const [newOpen, setNewOpen] = React.useState(false);
  const [confirmDelete, setConfirmDelete] = React.useState(false);
  const wos = useWorkOrders(project.id, {});
  const { remove } = useProjectActions();
  const navigate = useNavigate();
  useCrumbs([{ label: 'Factory' }, { label: 'Projects', to: '/factory/projects' }, { label: project.key, mono: true }]);
  React.useEffect(() => pushRecent({ kind: 'project', id: project.key, label: project.name, to: `/factory/projects/${encodeURIComponent(project.id)}` }), [project]);
  useKeys({ v: () => document.querySelector<HTMLElement>('[aria-label="View"] [data-state="on"]')?.focus() });
  const setParam = (k: string, v: string | null) =>
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        if (v) n.set(k, v);
        else n.delete(k);
        return n;
      },
      { replace: true },
    );
  const all = wos.data ?? [];
  const shown = q ? all.filter((w) => `${w.key} ${w.title}`.toLowerCase().includes(q.toLowerCase())) : all;
  const selected = openWo ? (all.find((w) => w.id === openWo || w.key === openWo) ?? null) : null;

  return (
    <Page>
      <PageHeader
        title={project.name}
        keyText={project.key}
        subtitle={project.description || (project.repo ? `${project.repo.owner}/${project.repo.name} on ${project.repo.default_branch ?? 'main'}.` : 'No repository set.')}
        meta={
          <>
            <ProjectTile project={project} />
            {project.repo ? <span className="font-mono text-xs text-muted-foreground">{`${project.repo.provider}:${project.repo.owner}/${project.repo.name}`}</span> : null}
            <ExecutionModePill mode={project.settings?.execution_mode} showDefault />
            <DeliveryModePill mode={project.settings?.delivery_mode} showDefault />
            {project.settings?.simulated ? <TonePill tone="neutral">Simulated</TonePill> : null}
            {project.settings?.checks?.length ? <span className="text-xs text-muted-foreground">{project.settings.checks.length} checks</span> : <span className="text-xs text-warn-text">No checks configured</span>}
          </>
        }
        actions={
          <>
            <Button variant="outline" size="sm" onClick={() => navigate(`/factory/missions?project=${encodeURIComponent(project.id)}`)}>
              <Rocket /> Missions
            </Button>
            <Button size="sm" onClick={() => setNewOpen(true)}>
              <Plus /> Work order
            </Button>
            <Tooltip content="Delete project">
              <Button variant="ghost" size="icon-sm" aria-label="Delete project" className="text-danger-text" onClick={() => setConfirmDelete(true)}>
                <Trash2 />
              </Button>
            </Tooltip>
          </>
        }
        toolbar={
          <>
            <Segmented
              label="View"
              value={view}
              onValueChange={(v) => setParam('view', v === 'board' ? null : v)}
              items={[
                { value: 'board', label: 'Board', icon: <SquareKanban /> },
                { value: 'list', label: 'List', icon: <List /> },
                { value: 'triggers', label: 'Triggers', icon: <Zap /> },
                { value: 'releases', label: 'Releases', icon: <Package /> },
                { value: 'optimize', label: 'Optimize', icon: <Sparkles /> },
              ]}
            />
            {view === 'board' || view === 'list' ? (
              <>
                <Input data-page-search aria-label="Search work orders by key or title" placeholder="Search" value={q} onChange={(e) => setQ(e.target.value)} className="h-7 w-48" />
                {wos.data ? <span className="text-xs text-muted-foreground">{count(all.length)} work orders</span> : null}
              </>
            ) : null}
          </>
        }
      />
      <div className={cn('flex min-h-0 flex-1 flex-col', view !== 'board' && 'overflow-auto')}>
        {view === 'triggers' ? (
          <TriggersPanel project={project} />
        ) : view === 'releases' ? (
          <ReleasesPanel project={project} workOrders={all} />
        ) : view === 'optimize' ? (
          <TelemetryAndOptimizePanel project={project} />
        ) : (
          <QueryState query={wos} what="work orders" unavailable={factoryUnavailable}>
            {() =>
              all.length === 0 ? (
                <EmptyState
                  icon={SquareKanban}
                  action={
                    <Button onClick={() => setNewOpen(true)}>
                      <Plus /> New work order
                    </Button>
                  }
                >
                  No work orders in {project.key}. Write one, then start a mission on it.
                </EmptyState>
              ) : view === 'board' ? (
                <Board
                  machine="work_order"
                  columns={['new', 'approved', 'ready', 'in_mission', 'in_review', 'done', 'blocked']}
                  items={shown}
                  label={`${project.key} work orders by status`}
                  statusOf={(w) => w.status}
                  keyOf={(w) => w.id}
                  emptyHint={(l) => `No work orders in ${l}`}
                  renderCard={(w) => <WorkOrderCard wo={w} onOpen={() => setParam('wo', w.id)} />}
                />
              ) : (
                <WorkOrderList items={shown} onOpen={(w) => setParam('wo', w.id)} />
              )
            }
          </QueryState>
        )}
      </div>
      <WorkOrderSheet workOrder={selected} onClose={() => setParam('wo', null)} />
      <NewWorkOrderSheet open={newOpen} onOpenChange={setNewOpen} projectId={project.id} />
      <ConfirmDialog
        open={confirmDelete}
        onOpenChange={setConfirmDelete}
        title={`Delete ${project.key}?`}
        description="The project, its work orders and its mission records are removed from the factory. The repository is not touched. This can't be undone."
        confirmLabel="Delete project"
        cancelLabel="Keep project"
        destructive
        loading={remove.isPending}
        onConfirm={() =>
          remove.mutate(project.id, {
            onSuccess: () => {
              toast.success(`Deleted ${project.key}`);
              navigate('/factory/projects');
            },
            onError: (e) => toast.error(`Couldn't delete ${project.key}`, { description: errorMessage(e) }),
          })
        }
      />
    </Page>
  );
}

export function ProjectPage() {
  const { projectId = '' } = useParams();
  const query = useProject(projectId);
  useCrumbs(query.data ? null : [{ label: 'Factory' }, { label: 'Projects', to: '/factory/projects' }, { label: projectId, mono: true }]);
  return (
    <QueryState query={query} what="this project" unavailable={factoryUnavailable} notFound={<>Project {projectId} doesn't exist.</>}>
      {(p) => <ProjectView project={p} />}
    </QueryState>
  );
}

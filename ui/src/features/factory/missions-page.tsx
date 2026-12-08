// Missions across projects: a list, a read-only board by status, and a
// timeline (Gantt) with stages as child rows.
import { ChartGantt, ChevronDown, List, Rocket, SquareKanban } from 'lucide-react';
import * as React from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { useCrumbs } from '@/app/breadcrumbs';
import { useKeys } from '@/app/shortcuts';
import { Board, BoardCard } from '@/components/console/board';
import { Page, PageHeader } from '@/components/console/page';
import { KeyChip, RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { Timeline, TimelineTable, timelineZooms, type TimelineGroup, type TimelineZoom } from '@/components/console/timeline';
import { Button } from '@/components/ui/button';
import { DropdownMenu, DropdownMenuContent, DropdownMenuRadioGroup, DropdownMenuRadioItem, DropdownMenuTrigger } from '@/components/ui/dropdown-menu';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { useMissions, useProjects } from '@/data/factory';
import { count, duration, tokens } from '@/lib/format';
import { useNow } from '@/lib/hooks';
import type { Mission, Project, WorkOrder } from '@/types/api';
import { currentStage, DotTrack, factoryUnavailable, isTerminal, missionSpan, ProjectChip, ProjectTile, sortedStages, stageSpan, useProjectMap, useWorkOrderIndex } from './common';

const filters = {
  active: (m: Mission) => !isTerminal(m.status),
  waiting: (m: Mission) => /approval|review|waiting/.test(m.status) || m.merge_decision?.decision === 'needs_approval',
  failed: (m: Mission) => ['failed', 'blocked'].includes(m.status),
  done: (m: Mission) => isTerminal(m.status) && !['failed', 'blocked'].includes(m.status),
  all: () => true,
} as const;
type Filter = keyof typeof filters;

function missionTitle(m: Mission, wo?: WorkOrder) {
  return wo?.title ?? `Mission for ${wo?.key ?? m.work_order_id}`;
}

function MissionCard({ m, wo, project }: { m: Mission; wo?: WorkOrder; project?: Project }) {
  const stage = currentStage(m);
  return (
    <BoardCard>
      <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
        <KeyChip value={m.key} to={`/factory/missions/${encodeURIComponent(m.id)}`} />
        {project ? <ProjectChip project={project} /> : null}
      </div>
      <Link to={`/factory/missions/${encodeURIComponent(m.id)}`} className="line-clamp-2 text-sm font-medium outline-none hover:underline">
        {missionTitle(m, wo)}
      </Link>
      <div className="flex flex-wrap items-center gap-2">
        <DotTrack mission={m} />
        {stage ? <span className="font-mono text-xs text-muted-foreground">{stage.name}{stage.attempts && stage.attempts > 1 ? ` · attempt ${stage.attempts}` : ''}</span> : null}
        {m.pr ? <span className="ml-auto font-mono text-xs text-muted-foreground">#{m.pr.number}</span> : null}
      </div>
    </BoardCard>
  );
}

function ProjectMenu({ projects, value, onChange }: { projects: Project[]; value: string; onChange: (v: string) => void }) {
  const cur = projects.find((p) => p.id === value);
  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" aria-label={`Project: ${cur?.key ?? 'All projects'}`}>
          {cur ? <ProjectTile project={cur} /> : null}
          <span className="text-muted-foreground">Project</span>
          <span>{cur?.key ?? 'All'}</span>
          <ChevronDown className="text-muted-foreground" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuRadioGroup value={value} onValueChange={onChange}>
          <DropdownMenuRadioItem value="">All projects</DropdownMenuRadioItem>
          {projects.map((p) => (
            <DropdownMenuRadioItem key={p.id} value={p.id}>
              <ProjectTile project={p} /> <span className="font-mono text-xs">{p.key}</span> {p.name}
            </DropdownMenuRadioItem>
          ))}
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

export function MissionsPage() {
  useCrumbs([{ label: 'Factory' }, { label: 'Missions' }]);
  const [params, setParams] = useSearchParams();
  const view = (params.get('view') ?? 'list') as 'list' | 'board' | 'timeline';
  const filter = (params.get('filter') ?? 'active') as Filter;
  const projectId = params.get('project') ?? '';
  const [zoom, setZoom] = React.useState<TimelineZoom>('hour');
  const [nowSignal, setNowSignal] = React.useState(0);
  const [asTable, setAsTable] = React.useState(false);
  const navigate = useNavigate();
  const projects = useProjects();
  const pmap = useProjectMap();
  const query = useMissions(projectId ? { project_id: projectId } : {});
  const missions = query.data ?? [];
  const woIndex = useWorkOrderIndex(missions.map((m) => m.project_id));
  const now = useNow(view === 'timeline' ? 5_000 : 30_000).getTime();
  const set = (k: string, v: string | null) =>
    setParams(
      (p) => {
        const n = new URLSearchParams(p);
        if (v) n.set(k, v);
        else n.delete(k);
        return n;
      },
      { replace: true },
    );
  const zoomKeys = timelineZooms.map((z) => z.value);
  useKeys(
    {
      '+': () => setZoom((z) => zoomKeys[Math.max(0, zoomKeys.indexOf(z) - 1)]!),
      '=': () => setZoom((z) => zoomKeys[Math.max(0, zoomKeys.indexOf(z) - 1)]!),
      '-': () => setZoom((z) => zoomKeys[Math.min(zoomKeys.length - 1, zoomKeys.indexOf(z) + 1)]!),
      '0': () => setNowSignal((n) => n + 1),
      v: () => document.querySelector<HTMLElement>('[aria-label="View"] [data-state="on"]')?.focus(),
    },
    true,
  );
  const shown = missions.filter(filters[filter] ?? filters.all).sort((a, b) => Date.parse(b.updated_at) - Date.parse(a.updated_at));
  const counts = Object.fromEntries(Object.entries(filters).map(([k, f]) => [k, missions.filter(f).length]));

  const groups: TimelineGroup[] = React.useMemo(() => {
    const byProject = new Map<string, Mission[]>();
    for (const m of shown) byProject.set(m.project_id, [...(byProject.get(m.project_id) ?? []), m]);
    return [...byProject.entries()].map(([pid, list]) => {
      const p = pmap.get(pid);
      return {
        id: pid,
        text: p ? `${p.key} ${p.name}` : pid,
        label: p ? (
          <span className="flex items-center gap-1.5">
            <ProjectTile project={p} />
            <span className="font-mono text-xs">{p.key}</span> {p.name}
          </span>
        ) : (
          <span className="font-mono text-xs">{pid}</span>
        ),
        rows: list
          .sort((a, b) => missionSpan(a).start - missionSpan(b).start)
          .map((m) => {
            const span = missionSpan(m);
            const wo = woIndex.get(m.work_order_id);
            return {
              id: m.id,
              text: `${m.key} ${missionTitle(m, wo)}`,
              label: (
                <>
                  <span className="shrink-0 font-mono text-xs text-muted-foreground">{m.key}</span>
                  <span className="truncate">{missionTitle(m, wo)}</span>
                </>
              ),
              bar: { start: span.start, end: span.end, status: m.status, machine: 'mission' as const },
              onOpen: () => navigate(`/factory/missions/${encodeURIComponent(m.id)}`),
              children: sortedStages(m).flatMap((s) => {
                const ss = stageSpan(s);
                return ss
                  ? [{ id: s.name, text: `${s.name} stage`, label: <span className="font-mono text-xs">{s.name}</span>, bar: { start: ss.start, end: ss.end, status: s.status, machine: 'stage' as const } }]
                  : [];
              }),
            };
          }),
      };
    });
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [shown.map((m) => `${m.id}:${m.updated_at}`).join(','), pmap, woIndex]);

  return (
    <Page>
      <PageHeader
        title="Missions"
        subtitle="Every mission: its stages, receipt, merge decision and trace."
        toolbar={
          <>
            <Segmented
              label="View"
              value={view}
              onValueChange={(v) => set('view', v === 'list' ? null : v)}
              items={[
                { value: 'list', label: 'List', icon: <List /> },
                { value: 'board', label: 'Board', icon: <SquareKanban /> },
                { value: 'timeline', label: 'Timeline', icon: <ChartGantt /> },
              ]}
            />
            <Segmented
              label="Filter"
              value={filter}
              onValueChange={(v) => set('filter', v === 'active' ? null : v)}
              items={[
                { value: 'active', label: 'Active', count: counts.active },
                { value: 'waiting', label: 'Waiting on a person', count: counts.waiting },
                { value: 'failed', label: 'Failed', count: counts.failed },
                { value: 'done', label: 'Done' },
                { value: 'all', label: 'All' },
              ]}
            />
            <ProjectMenu projects={projects.data ?? []} value={projectId} onChange={(v) => set('project', v || null)} />
            {view === 'timeline' ? (
              <>
                <Segmented label="Zoom" value={zoom} onValueChange={setZoom} items={timelineZooms} />
                <Button variant="outline" size="sm" onClick={() => setNowSignal((n) => n + 1)}>
                  Now
                </Button>
                <Button variant="ghost" size="sm" aria-pressed={asTable} onClick={() => setAsTable((v) => !v)}>
                  {asTable ? 'Show as timeline' : 'Show as table'}
                </Button>
              </>
            ) : null}
          </>
        }
      />
      <div className="flex min-h-0 flex-1 flex-col overflow-auto">
        <QueryState query={query} what="missions" unavailable={factoryUnavailable}>
          {() =>
            missions.length === 0 ? (
              <EmptyState icon={Rocket}>No missions yet. Start one from a work order on a project's board.</EmptyState>
            ) : shown.length === 0 ? (
              <EmptyState
                icon={Rocket}
                action={
                  <Button variant="ghost" onClick={() => setParams({ view }, { replace: true })}>
                    Clear filters
                  </Button>
                }
              >
                No missions match these filters.
              </EmptyState>
            ) : view === 'board' ? (
              <Board
                machine="mission"
                items={shown}
                label="Missions by status"
                statusOf={(m) => m.status}
                keyOf={(m) => m.id}
                renderCard={(m) => <MissionCard m={m} wo={woIndex.get(m.work_order_id)} project={pmap.get(m.project_id)} />}
              />
            ) : view === 'timeline' ? (
              asTable ? (
                <TimelineTable groups={groups} now={now} />
              ) : (
                <Timeline groups={groups} zoom={zoom} now={now} label="Missions timeline" scrollToNowSignal={nowSignal} />
              )
            ) : (
              <>
                <Table aria-label="Missions">
                  <TableHeader>
                    <TableRow>
                      <TableHead>Mission</TableHead>
                      <TableHead className="hidden md:table-cell">Project</TableHead>
                      <TableHead className="w-[150px]">Status</TableHead>
                      <TableHead className="hidden lg:table-cell">Stages</TableHead>
                      <TableHead className="hidden xl:table-cell">Merge</TableHead>
                      <TableHead className="hidden w-[90px] text-right lg:table-cell">Tokens</TableHead>
                      <TableHead className="hidden w-[90px] text-right sm:table-cell">Duration</TableHead>
                      <TableHead className="hidden w-[100px] sm:table-cell">Updated</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {shown.map((m) => {
                      const wo = woIndex.get(m.work_order_id);
                      const span = missionSpan(m);
                      const stage = currentStage(m);
                      const toks = (m.usage?.tokens_in ?? 0) + (m.usage?.tokens_out ?? 0);
                      return (
                        <TableRow
                          key={m.id}
                          tabIndex={0}
                          onClick={() => navigate(`/factory/missions/${encodeURIComponent(m.id)}`)}
                          onKeyDown={(e) => e.key === 'Enter' && navigate(`/factory/missions/${encodeURIComponent(m.id)}`)}
                          className="cursor-pointer outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                        >
                          <TableCell className="max-w-0">
                            <div className="flex min-w-0 items-center gap-2">
                              <span className="shrink-0 font-mono text-xs text-muted-foreground">{m.key}</span>
                              <span className="truncate font-medium">{missionTitle(m, wo)}</span>
                            </div>
                          </TableCell>
                          <TableCell className="hidden md:table-cell">
                            <ProjectChip project={pmap.get(m.project_id)} />
                          </TableCell>
                          <TableCell>
                            <StatusPill machine="mission" value={m.status} dense />
                          </TableCell>
                          <TableCell className="hidden lg:table-cell">
                            <div className="flex items-center gap-2">
                              <DotTrack mission={m} />
                              {stage && !isTerminal(m.status) ? <span className="font-mono text-xs text-muted-foreground">{stage.name}</span> : null}
                            </div>
                          </TableCell>
                          <TableCell className="hidden xl:table-cell">{m.merge_decision ? <StatusPill machine="merge_decision" value={m.merge_decision.decision} dense /> : <span className="text-xs text-muted-foreground">Not decided</span>}</TableCell>
                          <TableCell className="hidden text-right tabular-nums lg:table-cell">{m.usage ? tokens(toks) : <span className="text-muted-foreground">Unknown</span>}</TableCell>
                          <TableCell className="hidden text-right tabular-nums sm:table-cell">{duration((span.end ?? now) - span.start)}</TableCell>
                          <TableCell className="hidden text-muted-foreground sm:table-cell">
                            <RelTime value={m.updated_at} />
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
                <p className="px-page py-3 text-xs text-muted-foreground">
                  {count(shown.length)} missions · {count(counts.active)} active · {count(counts.failed)} failed
                </p>
              </>
            )
          }
        </QueryState>
      </div>
    </Page>
  );
}

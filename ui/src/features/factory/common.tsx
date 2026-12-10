// Pieces shared by the factory screens.
import { useQueries } from '@tanstack/react-query';
import { useMemo } from 'react';
import { Link } from 'react-router';
import { StatusPill, TonePill } from '@/components/console/status';
import { Tooltip } from '@/components/ui/tooltip';
import { FACTORY, useProjects } from '@/data/factory';
import { qk } from '@/data/keys';
import { api, listOf } from '@/lib/api';
import { cn } from '@/lib/cn';
import { parseTime } from '@/lib/format';
import type { Mission, Project, Stage, WorkOrder } from '@/types/api';

export const factoryUnavailable = {
  what: 'The factory',
  enable: (
    <>
      Mount the factory API at <code className="font-mono">/api/factory/v1</code> (pkg/factory) to plan work orders, run missions and decide approvals here.
    </>
  ),
};

const cats = ['bg-cat-1', 'bg-cat-2', 'bg-cat-3', 'bg-cat-4', 'bg-cat-5', 'bg-cat-6', 'bg-cat-7', 'bg-cat-8'];

export function projectColour(key: string): string {
  let h = 0;
  for (const c of key) h = (h * 31 + c.charCodeAt(0)) >>> 0;
  return cats[h % cats.length]!;
}

/** The 16px project tile: the key's first letter in white on its categorical colour. */
export function ProjectTile({ project, className }: { project: Pick<Project, 'key' | 'name'>; className?: string }) {
  return (
    <span aria-hidden className={cn('inline-flex size-4 shrink-0 items-center justify-center rounded-sm text-2xs font-semibold text-white', projectColour(project.key), className)}>
      {project.key.charAt(0).toUpperCase()}
    </span>
  );
}

export function ProjectChip({ project }: { project: Project | undefined }) {
  if (!project) return <span className="text-xs text-muted-foreground">Unknown project</span>;
  return (
    <Tooltip content={project.name}>
      <Link to={`/factory/projects/${encodeURIComponent(project.id)}`} className="inline-flex items-center gap-1.5 rounded-sm outline-none hover:underline focus-visible:ring-2 focus-visible:ring-ring" onClick={(e) => e.stopPropagation()}>
        <ProjectTile project={project} />
        <span className="font-mono text-xs">{project.key}</span>
      </Link>
    </Tooltip>
  );
}

export function useProjectMap() {
  const projects = useProjects();
  return useMemo(() => new Map((projects.data ?? []).map((p) => [p.id, p])), [projects.data]);
}

export function RiskPill({ tier }: { tier?: string }) {
  if (!tier) return null;
  return <StatusPill machine="risk" value={tier} variant="pill" />;
}

const execLabels: Record<string, string> = {
  pipeline: 'Pipeline',
  loop: 'Loop',
  swarm: 'Swarm',
  foreman: 'Foreman',
};

const deliveryLabels: Record<string, string> = {
  '': 'Tiered',
  tiered: 'Tiered',
  pr: 'PR Factory',
  release: 'Release Factory',
  fleet: 'Fleet Factory',
  dark: 'Dark Factory',
};

export function ExecutionModePill({ mode, showDefault = false }: { mode?: string; showDefault?: boolean }) {
  const m = (mode || 'pipeline').toLowerCase();
  if (!showDefault && m === 'pipeline') return null;
  const tone = m === 'swarm' ? 'info' : m === 'foreman' ? 'warn' : m === 'loop' ? 'success' : 'neutral';
  return <TonePill tone={tone}>{execLabels[m] ?? m}</TonePill>;
}

export function DeliveryModePill({ mode, showDefault = false }: { mode?: string; showDefault?: boolean }) {
  const d = (mode || '').toLowerCase();
  if (!showDefault && (!d || d === 'tiered')) return null;
  const tone = d === 'dark' ? 'danger' : d === 'fleet' ? 'warn' : d === 'release' ? 'info' : 'neutral';
  return <TonePill tone={tone}>{deliveryLabels[d] ?? d}</TonePill>;
}

const terminal = new Set(['merged', 'succeeded', 'completed', 'done', 'released', 'failed', 'cancelled', 'blocked']);

export function isTerminal(status: string): boolean {
  return terminal.has(status.toLowerCase());
}

export const stageOrder = ['plan', 'implement', 'validate', 'critic', 'qa', 'merge'];

export function sortedStages(m: Mission): Stage[] {
  const stages = [...(m.stages ?? [])];
  return stages.sort((a, b) => {
    const ia = stageOrder.indexOf(a.name);
    const ib = stageOrder.indexOf(b.name);
    return (ia < 0 ? 99 : ia) - (ib < 0 ? 99 : ib);
  });
}

/** The stage a mission is on: the running or failed one, else the first not finished, else the last. */
export function currentStage(m: Mission): Stage | undefined {
  const st = sortedStages(m);
  return (
    st.find((s) => ['running', 'in_progress', 'waiting', 'awaiting_approval'].includes(s.status)) ??
    st.find((s) => ['failed', 'fail', 'error', 'blocked'].includes(s.status)) ??
    st.find((s) => ['pending', 'queued'].includes(s.status)) ??
    st[st.length - 1]
  );
}

export function missionSpan(m: Mission): { start: number; end: number | null } {
  const st = sortedStages(m);
  const starts = st.map((s) => parseTime(s.started_at)?.getTime()).filter((x): x is number => !!x);
  const start = starts.length ? Math.min(...starts) : (parseTime(m.created_at)?.getTime() ?? Date.now());
  if (!isTerminal(m.status)) return { start, end: null };
  const ends = st.map((s) => parseTime(s.finished_at)?.getTime()).filter((x): x is number => !!x);
  return { start, end: ends.length ? Math.max(...ends) : (parseTime(m.updated_at)?.getTime() ?? start) };
}

export function stageSpan(s: Stage): { start: number; end: number | null } | null {
  const start = parseTime(s.started_at)?.getTime();
  if (!start) return null;
  const end = parseTime(s.finished_at)?.getTime() ?? null;
  return { start, end };
}

/** "3 of 6" dot track. */
export function DotTrack({ mission }: { mission: Mission }) {
  const st = sortedStages(mission);
  const passed = st.filter((s) => ['passed', 'pass', 'ok', 'succeeded', 'completed', 'done', 'skipped'].includes(s.status)).length;
  if (!st.length) return null;
  return (
    <span role="img" aria-label={`${passed} of ${st.length} stages passed`} className="inline-flex items-center gap-1">
      {st.map((s) => {
        const ok = ['passed', 'pass', 'ok', 'succeeded', 'completed', 'done'].includes(s.status);
        const bad = ['failed', 'fail', 'blocked'].includes(s.status);
        const active = ['running', 'in_progress'].includes(s.status);
        return (
          <span
            key={s.name}
            className={cn(
              'size-1.5 rounded-full',
              ok && 'bg-success',
              bad && 'bg-danger',
              active && 'ring-1 ring-info',
              s.status === 'skipped' && 'bg-border',
              !ok && !bad && !active && s.status !== 'skipped' && 'ring-1 ring-border',
            )}
          />
        );
      })}
      <span className="ml-1 text-xs text-muted-foreground tabular-nums">
        {passed} of {st.length}
      </span>
    </span>
  );
}

/** Work orders of the given projects, indexed by id, to give missions a title. */
export function useWorkOrderIndex(projectIds: string[]) {
  const ids = [...new Set(projectIds)].sort();
  const results = useQueries({
    queries: ids.map((id) => ({
      queryKey: qk.workOrders(id, {}),
      queryFn: async () => listOf<WorkOrder>(await api.get(`${FACTORY}/projects/${encodeURIComponent(id)}/work-orders`), 'work_orders'),
      retry: 0,
      staleTime: 30_000,
    })),
  });
  const stamp = results.map((r) => r.dataUpdatedAt).join(',');
  return useMemo(() => {
    const m = new Map<string, WorkOrder>();
    for (const r of results) for (const w of r.data ?? []) m.set(w.id, w);
    return m;
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [stamp]);
}

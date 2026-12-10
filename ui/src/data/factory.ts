// The factory API (/api/factory/v1). Writes are never optimistic for
// decisions (approvals, cancel, retry): buttons wait for the response.
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { api, listOf } from '@/lib/api';
import { useEventSource } from '@/lib/sse';
import type {
  Approval,
  ComprehensionDebt,
  FactoryEvent,
  FactoryStats,
  Mission,
  OptimizationProposal,
  Project,
  Receipt,
  Release,
  SystemEvent,
  TelemetryReport,
  TriggerResult,
  TriggerRule,
  VerifyResult,
  WorkOrder,
} from '@/types/api';
import { qk } from './keys';
import { streamUrls } from './ops';

export const FACTORY = '/api/factory/v1';
const enc = encodeURIComponent;
const SLOW = 15_000;

export function useProjects() {
  return useQuery({ queryKey: qk.projects, queryFn: async () => listOf<Project>(await api.get(`${FACTORY}/projects`), 'projects'), retry: 0, refetchInterval: SLOW });
}

export function useProject(id: string) {
  return useQuery({ queryKey: qk.project(id), queryFn: () => api.get<Project>(`${FACTORY}/projects/${enc(id)}`), retry: 0 });
}

export function useProjectActions() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: qk.projects });
  return {
    create: useMutation({ mutationFn: (p: Partial<Project>) => api.post<Project>(`${FACTORY}/projects`, p), onSettled: done }),
    update: useMutation({ mutationFn: (v: { id: string; patch: Partial<Project> }) => api.patch<Project>(`${FACTORY}/projects/${enc(v.id)}`, v.patch), onSettled: done }),
    remove: useMutation({ mutationFn: (id: string) => api.del(`${FACTORY}/projects/${enc(id)}`), onSettled: done }),
  };
}

export function useWorkOrders(projectId: string | undefined, params: { status?: string; q?: string } = {}) {
  return useQuery({
    queryKey: qk.workOrders(projectId ?? '', params),
    queryFn: async () => listOf<WorkOrder>(await api.get(`${FACTORY}/projects/${enc(projectId ?? '')}/work-orders`, params), 'work_orders'),
    enabled: !!projectId,
    retry: 0,
    placeholderData: keepPreviousData,
    refetchInterval: SLOW,
  });
}

export function useWorkOrder(id: string | undefined) {
  return useQuery({ queryKey: qk.workOrder(id ?? ''), queryFn: () => api.get<WorkOrder>(`${FACTORY}/work-orders/${enc(id ?? '')}`), enabled: !!id, retry: 0 });
}

export function useWorkOrderActions() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: qk.factory });
  return {
    create: useMutation({
      mutationFn: (v: { projectId: string; wo: Partial<WorkOrder> }) => api.post<WorkOrder>(`${FACTORY}/projects/${enc(v.projectId)}/work-orders`, v.wo),
      onSettled: done,
    }),
    update: useMutation({ mutationFn: (v: { id: string; patch: Partial<WorkOrder> }) => api.patch<WorkOrder>(`${FACTORY}/work-orders/${enc(v.id)}`, v.patch), onSettled: done }),
    start: useMutation({
      mutationFn: async (id: string) => {
        const res = await api.post<{ mission?: Mission } | Mission>(`${FACTORY}/work-orders/${enc(id)}/start`);
        return (res && 'mission' in res && res.mission ? res.mission : res) as Mission;
      },
      onSettled: done,
    }),
  };
}

export interface MissionFilters {
  project_id?: string;
  status?: string;
  work_order_id?: string;
}

export function useMissions(f: MissionFilters = {}) {
  return useQuery({
    queryKey: qk.missions(f),
    queryFn: async () => listOf<Mission>(await api.get(`${FACTORY}/missions`, { ...f }), 'missions'),
    retry: 0,
    placeholderData: keepPreviousData,
    refetchInterval: SLOW,
  });
}

export function useMission(id: string) {
  return useQuery({ queryKey: qk.mission(id), queryFn: () => api.get<Mission>(`${FACTORY}/missions/${enc(id)}`), retry: 0, refetchInterval: 10_000 });
}

export function useMissionActions() {
  const qc = useQueryClient();
  const done = () => qc.invalidateQueries({ queryKey: qk.factory });
  return {
    cancel: useMutation({ mutationFn: (id: string) => api.post<Mission>(`${FACTORY}/missions/${enc(id)}/cancel`), onSettled: done }),
    retry: useMutation({ mutationFn: (id: string) => api.post<Mission>(`${FACTORY}/missions/${enc(id)}/retry`), onSettled: done }),
  };
}

export function useReceipt(id: string | undefined) {
  return useQuery({ queryKey: qk.receipt(id ?? ''), queryFn: () => api.get<Receipt>(`${FACTORY}/receipts/${enc(id ?? '')}`), enabled: !!id, retry: 0 });
}

export function useVerifyReceipt() {
  return useMutation({ mutationFn: (receipt: Receipt) => api.post<VerifyResult>(`${FACTORY}/receipts/verify`, { receipt }) });
}

export function useApprovals(status?: 'pending' | 'approved' | 'rejected') {
  return useQuery({
    queryKey: qk.approvals(status),
    queryFn: async () => listOf<Approval>(await api.get(`${FACTORY}/approvals`, { status }), 'approvals'),
    retry: 0,
    refetchInterval: SLOW,
  });
}

export function useDecideApproval() {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (v: { id: string; decision: 'approve' | 'reject'; comment: string; decided_by: string }) =>
      api.post<Approval>(`${FACTORY}/approvals/${enc(v.id)}/${v.decision}`, { comment: v.comment, decided_by: v.decided_by }),
    onSettled: () => qc.invalidateQueries({ queryKey: qk.factory }),
  });
}

export function useFactoryStats() {
  return useQuery({ queryKey: qk.factoryStats, queryFn: () => api.get<FactoryStats>(`${FACTORY}/stats`), retry: 0, refetchInterval: SLOW });
}

export function useFactoryTriggers(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.factoryTriggers(projectId ?? ''),
    queryFn: async () => listOf<TriggerRule>(await api.get(`${FACTORY}/projects/${enc(projectId ?? '')}/triggers`), 'triggers'),
    enabled: !!projectId,
    retry: 0,
    refetchInterval: SLOW,
  });
}

export function useTriggerActions(projectId: string) {
  const qc = useQueryClient();
  const done = () => {
    void qc.invalidateQueries({ queryKey: qk.factoryTriggers(projectId) });
    void qc.invalidateQueries({ queryKey: qk.factory });
  };
  return {
    create: useMutation({
      mutationFn: (input: Partial<TriggerRule>) => api.post<TriggerRule>(`${FACTORY}/projects/${enc(projectId)}/triggers`, input),
      onSettled: done,
    }),
    remove: useMutation({
      mutationFn: (id: string) => api.del(`${FACTORY}/triggers/${enc(id)}`),
      onSettled: done,
    }),
    ingest: useMutation({
      mutationFn: (event: SystemEvent) => api.post<TriggerResult>(`${FACTORY}/projects/${enc(projectId)}/events/ingest`, event),
      onSettled: done,
    }),
  };
}

export function useFactoryReleases(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.factoryReleases(projectId ?? ''),
    queryFn: async () => listOf<Release>(await api.get(`${FACTORY}/projects/${enc(projectId ?? '')}/releases`), 'releases'),
    enabled: !!projectId,
    retry: 0,
    refetchInterval: SLOW,
  });
}

export function useReleaseActions(projectId: string) {
  const qc = useQueryClient();
  const done = () => {
    void qc.invalidateQueries({ queryKey: qk.factoryReleases(projectId) });
    void qc.invalidateQueries({ queryKey: qk.factory });
  };
  return {
    create: useMutation({
      mutationFn: (input: { name: string; description?: string; staging_url?: string; work_order_ids: string[] }) =>
        api.post<Release>(`${FACTORY}/projects/${enc(projectId)}/releases`, input),
      onSettled: done,
    }),
    start: useMutation({
      mutationFn: (id: string) => api.post<Release>(`${FACTORY}/releases/${enc(id)}/start`),
      onSettled: done,
    }),
    assemble: useMutation({
      mutationFn: (id: string) => api.post<Release>(`${FACTORY}/releases/${enc(id)}/assemble`),
      onSettled: done,
    }),
    approve: useMutation({
      mutationFn: (v: { id: string; decided_by: string; comment?: string }) =>
        api.post<Release>(`${FACTORY}/releases/${enc(v.id)}/approve`, { decided_by: v.decided_by, comment: v.comment }),
      onSettled: done,
    }),
    reject: useMutation({
      mutationFn: (v: { id: string; decided_by: string; comment?: string }) =>
        api.post<Release>(`${FACTORY}/releases/${enc(v.id)}/reject`, { decided_by: v.decided_by, comment: v.comment }),
      onSettled: done,
    }),
  };
}

export function useFactoryTelemetry(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.factoryTelemetry(projectId ?? ''),
    queryFn: () => api.get<TelemetryReport>(`${FACTORY}/projects/${enc(projectId ?? '')}/telemetry`),
    enabled: !!projectId,
    retry: 0,
    refetchInterval: SLOW,
  });
}

export function useFactoryOptimizations(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.factoryOptimizations(projectId ?? ''),
    queryFn: async () => listOf<OptimizationProposal>(await api.get(`${FACTORY}/projects/${enc(projectId ?? '')}/optimizations`), 'optimizations'),
    enabled: !!projectId,
    retry: 0,
    refetchInterval: SLOW,
  });
}

export function useOptimizationActions(projectId: string) {
  const qc = useQueryClient();
  const done = () => {
    void qc.invalidateQueries({ queryKey: qk.factoryOptimizations(projectId) });
    void qc.invalidateQueries({ queryKey: qk.factoryTelemetry(projectId) });
    void qc.invalidateQueries({ queryKey: qk.project(projectId) });
  };
  return {
    propose: useMutation({
      mutationFn: () => api.post<{ optimizations: OptimizationProposal[]; telemetry: TelemetryReport }>(`${FACTORY}/projects/${enc(projectId)}/optimizations`),
      onSettled: done,
    }),
    apply: useMutation({
      mutationFn: (id: string) => api.post<OptimizationProposal>(`${FACTORY}/optimizations/${enc(id)}/apply`),
      onSettled: done,
    }),
    rollback: useMutation({
      mutationFn: (id: string) => api.post<OptimizationProposal>(`${FACTORY}/optimizations/${enc(id)}/rollback`),
      onSettled: done,
    }),
  };
}

export function useComprehensionDebt(projectId: string | undefined) {
  return useQuery({
    queryKey: qk.factoryComprehensionDebt(projectId ?? ''),
    queryFn: () => api.get<ComprehensionDebt>(`${FACTORY}/projects/${enc(projectId ?? '')}/comprehension-debt`),
    enabled: !!projectId,
    retry: 0,
    refetchInterval: SLOW,
  });
}

export function useAcknowledgeComprehensionDebt(projectId: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: () => api.post<ComprehensionDebt>(`${FACTORY}/projects/${enc(projectId)}/comprehension-debt/acknowledge`),
    onSettled: () => {
      void qc.invalidateQueries({ queryKey: qk.factoryComprehensionDebt(projectId) });
      void qc.invalidateQueries({ queryKey: qk.factoryTelemetry(projectId) });
    },
  });
}

/** Factory events invalidate the reads they touch, so boards and lists stay live without polling hard. */
export function useFactoryEvents(enabled = true) {
  const qc = useQueryClient();
  const onMessage = useCallback(
    (ev: FactoryEvent) => {
      if (ev.mission_id) void qc.invalidateQueries({ queryKey: qk.mission(ev.mission_id) });
      if (ev.work_order_id) void qc.invalidateQueries({ queryKey: qk.workOrder(ev.work_order_id) });
      void qc.invalidateQueries({ queryKey: ['factory', 'missions'] });
      void qc.invalidateQueries({ queryKey: ['factory', 'work-orders'] });
      if (ev.type.startsWith('approval')) void qc.invalidateQueries({ queryKey: ['factory', 'approvals'] });
      if (ev.type.startsWith('project')) void qc.invalidateQueries({ queryKey: qk.projects });
      if (ev.type.startsWith('trigger') && ev.project_id) void qc.invalidateQueries({ queryKey: qk.factoryTriggers(ev.project_id) });
      if (ev.type.startsWith('release') && ev.project_id) void qc.invalidateQueries({ queryKey: qk.factoryReleases(ev.project_id) });
      if (ev.type.startsWith('self_improve') && ev.project_id) {
        void qc.invalidateQueries({ queryKey: qk.factoryOptimizations(ev.project_id) });
        void qc.invalidateQueries({ queryKey: qk.factoryTelemetry(ev.project_id) });
      }
      if (ev.type.startsWith('dark') && ev.project_id) void qc.invalidateQueries({ queryKey: qk.factoryComprehensionDebt(ev.project_id) });
    },
    [qc],
  );
  return useEventSource<FactoryEvent>({ url: streamUrls.factory, onMessage, enabled });
}

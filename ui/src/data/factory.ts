// The factory API (/api/factory/v1). Writes are never optimistic for
// decisions (approvals, cancel, retry): buttons wait for the response.
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useCallback } from 'react';
import { api, listOf } from '@/lib/api';
import { useEventSource } from '@/lib/sse';
import type { Approval, FactoryEvent, FactoryStats, Mission, Project, Receipt, VerifyResult, WorkOrder } from '@/types/api';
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
    },
    [qc],
  );
  return useEventSource<FactoryEvent>({ url: streamUrls.factory, onMessage, enabled });
}

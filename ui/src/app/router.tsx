import * as React from 'react';
import { createBrowserRouter, Navigate, Outlet, type RouteObject } from 'react-router';
import { Spinner } from '@/components/ui/spinner';
import { AgentDetailPage, AgentsPage } from '@/features/agents/agents-page';
import { AutomationsPage } from '@/features/automations/automations-page';
import { ApprovalsPage } from '@/features/factory/approvals-page';
import { MissionDetailPage } from '@/features/factory/mission-detail-page';
import { MissionsPage } from '@/features/factory/missions-page';
import { ProjectPage } from '@/features/factory/project-page';
import { ProjectsPage } from '@/features/factory/projects-page';
import { WorkOrderRedirect } from '@/features/factory/work-order-sheet';
import { NotFoundPage } from '@/features/not-found';
import { OverviewPage } from '@/features/overview/overview-page';
import { JobDetailPage } from '@/features/queues/job-detail-page';
import { QueuesPage } from '@/features/queues/queues-page';
import { SettingsPage } from '@/features/settings/settings-page';
import { ToolsPage } from '@/features/tools/tools-page';
import { TraceDetailPage } from '@/features/traces/trace-detail-page';
import { TracesPage } from '@/features/traces/traces-page';
import { WorkflowDetailPage } from '@/features/workflows/workflow-detail-page';
import { WorkflowsPage } from '@/features/workflows/workflows-page';
import { AuthGate } from './auth-gate';
import { Shell } from './shell';

const GatewayPage = React.lazy(() => import('@/features/gateway/gateway-page'));

function Lazy({ children }: { children: React.ReactNode }) {
  return (
    <React.Suspense
      fallback={
        <div className="flex h-full items-center justify-center">
          <Spinner className="size-4 text-muted-foreground" />
        </div>
      }
    >
      {children}
    </React.Suspense>
  );
}

export const routes: RouteObject[] = [
  {
    element: (
      <AuthGate>
        <Outlet />
      </AuthGate>
    ),
    children: [
      {
        element: <Shell />,
        children: [
          { index: true, element: <OverviewPage /> },
          { path: 'traces', element: <TracesPage /> },
          { path: 'traces/:traceId', element: <TraceDetailPage /> },
          { path: 'workflows', element: <WorkflowsPage /> },
          { path: 'workflows/:runId', element: <WorkflowDetailPage /> },
          { path: 'queues', element: <QueuesPage /> },
          { path: 'queues/jobs/:jobId', element: <JobDetailPage /> },
          { path: 'automations', element: <AutomationsPage /> },
          { path: 'agents', element: <AgentsPage /> },
          { path: 'agents/:agentId', element: <AgentDetailPage /> },
          { path: 'tools', element: <ToolsPage /> },
          { path: 'harness', lazy: () => import('@/features/runtime/pages').then((m) => ({ Component: m.HarnessPage })) },
          { path: 'memory', lazy: () => import('@/features/runtime/pages').then((m) => ({ Component: m.MemoryPage })) },
          { path: 'workspace', lazy: () => import('@/features/runtime/pages').then((m) => ({ Component: m.WorkspacePage })) },
          { path: 'connect', lazy: () => import('@/features/runtime/pages').then((m) => ({ Component: m.ConnectPage })) },
          { path: 'workflow-kit', lazy: () => import('@/features/workflow-kit/workflow-kit-page').then((m) => ({ Component: m.default })) },
          {
            path: 'gateway',
            element: (
              <Lazy>
                <GatewayPage />
              </Lazy>
            ),
          },
          { path: 'factory', element: <Navigate to="/factory/projects" replace /> },
          { path: 'factory/projects', element: <ProjectsPage /> },
          { path: 'factory/projects/:projectId', element: <ProjectPage /> },
          { path: 'factory/work-orders/:workOrderId', element: <WorkOrderRedirect /> },
          { path: 'factory/missions', element: <MissionsPage /> },
          { path: 'factory/missions/:missionId', element: <MissionDetailPage /> },
          { path: 'factory/approvals', element: <ApprovalsPage /> },
          { path: 'settings', element: <SettingsPage /> },
          { path: '*', element: <NotFoundPage /> },
        ],
      },
    ],
  },
];

export function createRouter() {
  return createBrowserRouter(routes, { basename: '/console' });
}

// Operator view of the Workflow Kit: end-user workflows and their runs across
// every tenant (GET /api/workflow-kit/tenants, /workflows, /runs).
import { useQuery } from '@tanstack/react-query';
import { ChartGantt, Users, Waypoints } from 'lucide-react';
import * as React from 'react';
import { Link, useSearchParams } from 'react-router';
import { Page, PageHeader } from '@/components/console/page';
import { RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { api, listOf } from '@/lib/api';
import { cn } from '@/lib/cn';

interface KitTenant {
  tenant_id: string;
  workflows: number;
  enabled: number;
  updated_at: string;
}

interface KitWorkflow {
  id: string;
  tenant_id: string;
  name: string;
  version: number;
  enabled: boolean;
  trigger: { type: string; event?: string; cron?: string };
  nodes: unknown[];
  updated_at: string;
}

interface KitRun {
  id: string;
  tenant_id: string;
  workflow_id: string;
  workflow_name: string;
  workflow_version: number;
  status: string;
  trigger: string;
  event_name?: string;
  error?: string;
  test?: boolean;
  trace_id?: string;
  started_at: string;
  duration_ms?: number;
}

const Editor = React.lazy(() => import('../../../../sdk/workflow-kit/dist/react.js').then(m => ({default:m.WorkflowEditor})));
const BASE = '/api/workflow-kit';
const unavailable = {
  what: 'The Workflow Kit',
  enable: 'The server runs without the Workflow Kit. Unset GOFLOW_WORKFLOW_KIT=off and restart to let your users build workflows.',
};

function triggerText(t: KitWorkflow['trigger']): string {
  if (t.type === 'event') return t.event || 'event';
  if (t.type === 'cron') return t.cron || 'schedule';
  return t.type;
}

function duration(ms?: number): string {
  if (ms === undefined) return '';
  if (ms < 1000) return `${ms}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  return `${Math.round(ms / 60_000)}m`;
}

export default function WorkflowKitPage() {
  const [editing,edit]=React.useState<{id?:string;tenant:string}>();
  const [params, setParams] = useSearchParams();
  const tenant = params.get('tenant') ?? '';
  const view = params.get('view') === 'workflows' ? 'workflows' : 'runs';
  const set = (k: string, v: string) => {
    const next = new URLSearchParams(params);
    if (v) next.set(k, v);
    else next.delete(k);
    setParams(next, { replace: true });
  };

  const tenants = useQuery({ queryKey: ['workflow-kit', 'tenants'], queryFn: async () => listOf<KitTenant>(await api.get(`${BASE}/tenants`), 'tenants'), refetchInterval: 15_000 });
  const workflows = useQuery({
    queryKey: ['workflow-kit', 'workflows', tenant],
    queryFn: async () => listOf<KitWorkflow>(await api.get(`${BASE}/workflows`, tenant ? { tenant_id: tenant } : undefined), 'workflows'),
    refetchInterval: 15_000,
  });
  const runs = useQuery({
    queryKey: ['workflow-kit', 'runs', tenant],
    queryFn: async () => listOf<KitRun>(await api.get(`${BASE}/runs`, { limit: 100, ...(tenant ? { tenant_id: tenant } : {}) }), 'runs'),
    refetchInterval: 5_000,
  });
  const names = React.useMemo(() => new Map((workflows.data ?? []).map((w) => [w.id, w.name])), [workflows.data]);

  if(editing) return <Page>
    <PageHeader title="Workflow editor" subtitle={editing.tenant} actions={<Button variant="outline" onClick={()=>edit(undefined)}>Back to workflows</Button>} />
    <React.Suspense fallback={<p className="p-4">Loading editor…</p>}>
      <Editor baseUrl={window.location.origin} tenantId={editing.tenant} workflowId={editing.id} autosave={false} style={{flex:1,minHeight:0}}
        onSave={()=>{void workflows.refetch();void tenants.refetch();}} />
    </React.Suspense>
  </Page>;
  return (
    <Page>
      <PageHeader
        title="Workflow Kit"
        actions={tenant ? <Button onClick={()=>edit({tenant})}>New workflow</Button> : undefined}
        subtitle="Workflows your users build in their accounts, and every run."
        toolbar={
          <Segmented
            label="Show"
            value={view}
            onValueChange={(v) => set('view', v === 'runs' ? '' : v)}
            items={[
              { value: 'runs', label: 'Runs' },
              { value: 'workflows', label: 'Workflows' },
            ]}
          />
        }
      />
      <div className="grid min-h-0 flex-1 gap-0 md:grid-cols-[16rem_1fr]">
        <aside aria-label="Tenants" className="border-b border-border md:border-r md:border-b-0">
          <div className="px-page pt-3 pb-1 text-xs font-medium tracking-wide text-subtle-foreground uppercase">Tenants</div>
          <QueryState query={tenants} what="tenants" unavailable={unavailable}>
            {(list) =>
              list.length === 0 ? (
                <p className="px-page py-2 text-sm text-muted-foreground">No tenant has built a workflow yet.</p>
              ) : (
                <ul className="flex flex-col gap-0.5 p-2">
                  <li>
                    <button className={cn('flex w-full items-center justify-between rounded-md px-2 py-1.5 text-left text-sm hover:bg-accent', !tenant && 'bg-accent font-medium')} onClick={() => set('tenant', '')}>
                      All tenants <span className="font-mono text-xs text-subtle-foreground">{list.reduce((n, t) => n + t.workflows, 0)}</span>
                    </button>
                  </li>
                  {list.map((t) => (
                    <li key={t.tenant_id}>
                      <button
                        className={cn('flex w-full items-center justify-between gap-2 rounded-md px-2 py-1.5 text-left text-sm hover:bg-accent', tenant === t.tenant_id && 'bg-accent font-medium')}
                        onClick={() => set('tenant', t.tenant_id)}
                        aria-current={tenant === t.tenant_id ? 'true' : undefined}
                      >
                        <span className="truncate font-mono text-xs">{t.tenant_id}</span>
                        <span className="shrink-0 text-xs text-subtle-foreground">
                          {t.enabled}/{t.workflows} live
                        </span>
                      </button>
                    </li>
                  ))}
                </ul>
              )
            }
          </QueryState>
        </aside>
        <section className="min-w-0">
          {view === 'workflows' ? (
            <QueryState query={workflows} what="workflows" unavailable={unavailable}>
              {(list) =>
                list.length === 0 ? (
                  <EmptyState icon={Waypoints}>No workflows{tenant ? ` for ${tenant}` : ''}. Embed the editor in your app and your users' workflows appear here.</EmptyState>
                ) : (
                  <Table aria-label="Workflows">
                    <TableHeader>
                      <TableRow>
                        <TableHead>Workflow</TableHead>
                        {!tenant && <TableHead>Tenant</TableHead>}
                        <TableHead className="hidden md:table-cell">Trigger</TableHead>
                        <TableHead>State</TableHead>
                        <TableHead className="hidden md:table-cell">Steps</TableHead>
                        <TableHead>Updated</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {list.map((w) => (
                        <TableRow key={w.id}>
                          <TableCell>
                            <button className="font-medium hover:underline" onClick={()=>edit({id:w.id,tenant:w.tenant_id})}>{w.name}</button>
                            <div className="font-mono text-xs text-subtle-foreground">
                              {w.id} · v{w.version}
                            </div>
                          </TableCell>
                          {!tenant && <TableCell className="font-mono text-xs">{w.tenant_id}</TableCell>}
                          <TableCell className="hidden font-mono text-xs md:table-cell">{triggerText(w.trigger)}</TableCell>
                          <TableCell>{w.enabled ? <StatusPill machine="workflow" value="running" dense /> : <span className="text-sm text-muted-foreground">Off</span>}</TableCell>
                          <TableCell className="hidden md:table-cell">{w.nodes?.length ?? 0}</TableCell>
                          <TableCell>
                            <RelTime value={w.updated_at} />
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                )
              }
            </QueryState>
          ) : (
            <QueryState query={runs} what="runs" unavailable={unavailable}>
              {(list) =>
                list.length === 0 ? (
                  <EmptyState icon={Users}>No runs{tenant ? ` for ${tenant}` : ''} yet. Runs start when your app sends events for a tenant.</EmptyState>
                ) : (
                  <Table aria-label="Runs">
                    <TableHeader>
                      <TableRow>
                        <TableHead>Status</TableHead>
                        <TableHead>Workflow</TableHead>
                        {!tenant && <TableHead>Tenant</TableHead>}
                        <TableHead className="hidden md:table-cell">Trigger</TableHead>
                        <TableHead>Started</TableHead>
                        <TableHead className="hidden md:table-cell">Duration</TableHead>
                        <TableHead className="text-right">Trace</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {list.map((r) => (
                        <TableRow key={r.id}>
                          <TableCell>
                            <StatusPill machine="workflow" value={r.status} dense />
                          </TableCell>
                          <TableCell>
                            <div className="font-medium">{names.get(r.workflow_id) ?? r.workflow_name}</div>
                            <div className="max-w-[28rem] truncate font-mono text-xs text-subtle-foreground" title={r.error}>
                              {r.error ? r.error : `${r.id} · v${r.workflow_version}${r.test ? ' · test' : ''}`}
                            </div>
                          </TableCell>
                          {!tenant && <TableCell className="font-mono text-xs">{r.tenant_id}</TableCell>}
                          <TableCell className="hidden font-mono text-xs md:table-cell">{r.event_name && r.event_name !== r.trigger ? `${r.trigger} · ${r.event_name}` : r.trigger}</TableCell>
                          <TableCell>
                            <RelTime value={r.started_at} />
                          </TableCell>
                          <TableCell className="hidden font-mono text-xs md:table-cell">{duration(r.duration_ms)}</TableCell>
                          <TableCell className="text-right">
                            {r.trace_id ? (
                              <Button variant="ghost" size="sm" asChild>
                                <Link to={`/traces/${encodeURIComponent(r.trace_id)}`} aria-label={`Open the trace of run ${r.id}`}>
                                  <ChartGantt /> Trace
                                </Link>
                              </Button>
                            ) : null}
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                )
              }
            </QueryState>
          )}
        </section>
      </div>
    </Page>
  );
}

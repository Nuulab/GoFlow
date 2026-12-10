import { FolderKanban, Plus } from 'lucide-react';
import * as React from 'react';
import { useNavigate } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { Page, PageHeader } from '@/components/console/page';
import { RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { TonePill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { Field, Label } from '@/components/ui/label';
import { Sheet, SheetBody, SheetContent, SheetDescription, SheetFooter, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { useMissions, useProjectActions, useProjects } from '@/data/factory';
import { errorMessage } from '@/lib/api';
import type { DeliveryMode, ExecutionMode, Project } from '@/types/api';
import { DeliveryModePill, ExecutionModePill, factoryUnavailable, isTerminal, ProjectTile } from './common';

function NewProjectSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const { create } = useProjectActions();
  const navigate = useNavigate();
  const [f, setF] = React.useState({
    key: '',
    name: '',
    description: '',
    provider: 'github',
    owner: '',
    repo: '',
    branch: 'main',
    simulated: false,
    executionMode: 'pipeline' as ExecutionMode,
    deliveryMode: '' as DeliveryMode,
    darkAck: false,
    selfImproving: false,
  });
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) => setF((p) => ({ ...p, [k]: e.target.value }));
  const keyErr = f.key && !/^[A-Z][A-Z0-9]{1,9}$/.test(f.key) ? 'Two to ten capital letters or digits, starting with a letter.' : null;
  const darkBlocked = f.deliveryMode === 'dark' && !f.darkAck;
  return (
    <Sheet open={open} onOpenChange={(o) => !create.isPending && onOpenChange(o)}>
      <SheetContent width={640}>
        <SheetHeader>
          <SheetTitle>New project</SheetTitle>
          <SheetDescription>A repository the factory plans and builds work for.</SheetDescription>
        </SheetHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            if (keyErr || darkBlocked) return;
            create.mutate(
              {
                key: f.key,
                name: f.name.trim(),
                description: f.description.trim() || undefined,
                repo: f.owner || f.repo ? { provider: f.provider, owner: f.owner.trim(), name: f.repo.trim(), default_branch: f.branch.trim() || 'main' } : undefined,
                settings: {
                  simulated: f.simulated,
                  execution_mode: f.executionMode,
                  delivery_mode: f.deliveryMode || undefined,
                  dark: f.deliveryMode === 'dark' ? { acknowledge_risk: f.darkAck, max_debt_lines: 2000 } : undefined,
                  self_improvement: f.selfImproving ? { enabled: true } : undefined,
                },
              },
              {
                onSuccess: (p) => {
                  toast.success(`Created ${p?.key ?? f.key}`);
                  onOpenChange(false);
                  if (p?.id) navigate(`/factory/projects/${encodeURIComponent(p.id)}`);
                },
              },
            );
          }}
        >
          <SheetBody>
            <div className="grid gap-4 sm:grid-cols-[120px_1fr]">
              <Field label="Key" htmlFor="np-key" error={keyErr}>
                <Input id="np-key" value={f.key} onChange={(e) => setF((p) => ({ ...p, key: e.target.value.toUpperCase() }))} className="font-mono text-xs" autoFocus placeholder="GF" />
              </Field>
              <Field label="Name" htmlFor="np-name">
                <Input id="np-name" value={f.name} onChange={set('name')} />
              </Field>
            </div>
            <Field label="Description" htmlFor="np-desc" optional>
              <Textarea id="np-desc" rows={3} value={f.description} onChange={set('description')} />
            </Field>
            <fieldset className="flex flex-col gap-3">
              <legend className="mb-1 text-sm font-medium">Repository</legend>
              <div className="grid gap-3 sm:grid-cols-2">
                <Field label="Owner" htmlFor="np-owner">
                  <Input id="np-owner" value={f.owner} onChange={set('owner')} className="font-mono text-xs" />
                </Field>
                <Field label="Name" htmlFor="np-repo">
                  <Input id="np-repo" value={f.repo} onChange={set('repo')} className="font-mono text-xs" />
                </Field>
                <Field label="Provider" htmlFor="np-prov">
                  <Input id="np-prov" value={f.provider} onChange={set('provider')} className="font-mono text-xs" />
                </Field>
                <Field label="Default branch" htmlFor="np-branch">
                  <Input id="np-branch" value={f.branch} onChange={set('branch')} className="font-mono text-xs" />
                </Field>
              </div>
            </fieldset>
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium">Execution mode</span>
              <Segmented
                label="Execution mode"
                value={f.executionMode}
                onValueChange={(v) => setF((p) => ({ ...p, executionMode: v as ExecutionMode }))}
                items={[
                  { value: 'pipeline', label: 'Pipeline', title: 'Plan → implement → validate → critic → QA' },
                  { value: 'loop', label: 'Loop', title: 'Single-thread agentic Ralph/dark loop in a harness' },
                  { value: 'swarm', label: 'Swarm', title: 'Dynamic peer-to-peer SwarmBoard' },
                  { value: 'foreman', label: 'Foreman', title: 'Hierarchical DAG orchestrator with specialists' },
                ]}
              />
            </div>
            <div className="flex flex-col gap-1">
              <span className="text-sm font-medium">Delivery mode</span>
              <Segmented
                label="Delivery mode"
                value={f.deliveryMode || 'tiered'}
                onValueChange={(v) => setF((p) => ({ ...p, deliveryMode: (v === 'tiered' ? '' : v) as DeliveryMode }))}
                items={[
                  { value: 'tiered', label: 'Tiered', title: 'Auto-merge t0–t2, review t3' },
                  { value: 'pr', label: 'PR', title: 'Always open a PR and require review' },
                  { value: 'release', label: 'Release', title: 'Batch onto release/<key> staging branch' },
                  { value: 'fleet', label: 'Fleet', title: 'Bounded blast-radius zero-human auto-merge' },
                  { value: 'dark', label: 'Dark', title: 'Autonomous spec-to-main + comprehension debt' },
                ]}
              />
            </div>
            {f.deliveryMode === 'dark' ? (
              <div className="flex items-center gap-3 rounded-md border border-danger-border bg-danger-subtle px-3 py-2">
                <Switch id="np-dark-ack" checked={f.darkAck} onCheckedChange={(v) => setF((p) => ({ ...p, darkAck: v }))} />
                <Label htmlFor="np-dark-ack" className="text-xs font-normal">
                  Acknowledge Dark Factory risk: verified passing receipts merge without human review (tracked in comprehension debt)
                </Label>
              </div>
            ) : null}
            <div className="flex items-center gap-3">
              <Switch id="np-self-imp" checked={f.selfImproving} onCheckedChange={(v) => setF((p) => ({ ...p, selfImproving: v }))} />
              <Label htmlFor="np-self-imp" className="font-normal">
                Self-improving: enable telemetry analysis &amp; meta-agent proposals
              </Label>
            </div>
            <div className="flex items-center gap-3">
              <Switch id="np-sim" checked={f.simulated} onCheckedChange={(v) => setF((p) => ({ ...p, simulated: v }))} />
              <Label htmlFor="np-sim" className="font-normal">
                Simulated: run missions without touching the repository
              </Label>
            </div>
            {create.isError ? <p className="text-sm text-danger-text">{errorMessage(create.error)}</p> : null}
          </SheetBody>
          <SheetFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={create.isPending}>
              Cancel
            </Button>
            <Button type="submit" loading={create.isPending} disabled={!f.key || !f.name.trim() || !!keyErr || darkBlocked}>
              Create project
            </Button>
          </SheetFooter>
        </form>
      </SheetContent>
    </Sheet>
  );
}

export function ProjectsPage() {
  useCrumbs([{ label: 'Factory' }, { label: 'Projects' }]);
  const query = useProjects();
  const missions = useMissions();
  const navigate = useNavigate();
  const [open, setOpen] = React.useState(false);
  const activeBy = new Map<string, number>();
  for (const m of missions.data ?? []) if (!isTerminal(m.status)) activeBy.set(m.project_id, (activeBy.get(m.project_id) ?? 0) + 1);
  return (
    <Page>
      <PageHeader
        title="Projects"
        subtitle="Repositories the factory plans and builds work for."
        actions={
          <Button size="sm" onClick={() => setOpen(true)}>
            <Plus /> New project
          </Button>
        }
      />
      <div className="min-h-0 flex-1 overflow-auto">
        <QueryState query={query} what="projects" unavailable={factoryUnavailable}>
          {(projects: Project[]) =>
            projects.length === 0 ? (
              <EmptyState
                icon={FolderKanban}
                action={
                  <Button onClick={() => setOpen(true)}>
                    <Plus /> New project
                  </Button>
                }
              >
                No projects yet. Add a repository, then write work orders for the factory to build.
              </EmptyState>
            ) : (
              <Table aria-label="Projects">
                <TableHeader>
                  <TableRow>
                    <TableHead>Project</TableHead>
                    <TableHead className="hidden md:table-cell">Repository</TableHead>
                    <TableHead className="hidden lg:table-cell">Model</TableHead>
                    <TableHead className="w-[110px] text-right">Active missions</TableHead>
                    <TableHead className="hidden w-[120px] sm:table-cell">Updated</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {projects.map((p) => (
                    <TableRow
                      key={p.id}
                      tabIndex={0}
                      onClick={() => navigate(`/factory/projects/${encodeURIComponent(p.id)}`)}
                      onKeyDown={(e) => e.key === 'Enter' && navigate(`/factory/projects/${encodeURIComponent(p.id)}`)}
                      className="cursor-pointer outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                    >
                      <TableCell>
                        <div className="flex items-center gap-2">
                          <ProjectTile project={p} />
                          <span className="font-mono text-xs text-muted-foreground">{p.key}</span>
                          <span className="font-medium">{p.name}</span>
                          <ExecutionModePill mode={p.settings?.execution_mode} />
                          <DeliveryModePill mode={p.settings?.delivery_mode} />
                          {p.settings?.simulated ? <TonePill tone="neutral">Simulated</TonePill> : null}
                        </div>
                      </TableCell>
                      <TableCell className="hidden font-mono text-xs md:table-cell">{p.repo ? `${p.repo.owner}/${p.repo.name}` : <span className="text-muted-foreground">None</span>}</TableCell>
                      <TableCell className="hidden font-mono text-xs lg:table-cell">{p.settings?.model ?? <span className="text-muted-foreground">Default</span>}</TableCell>
                      <TableCell className="text-right tabular-nums">{missions.data ? (activeBy.get(p.id) ?? 0) : <span className="text-muted-foreground">Unknown</span>}</TableCell>
                      <TableCell className="hidden text-muted-foreground sm:table-cell">
                        <RelTime value={p.updated_at} />
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )
          }
        </QueryState>
      </div>
      <NewProjectSheet open={open} onOpenChange={setOpen} />
    </Page>
  );
}

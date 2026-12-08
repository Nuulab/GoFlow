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
import { useMissions, useProjectActions, useProjects } from '@/data/factory';
import { errorMessage } from '@/lib/api';
import type { Project } from '@/types/api';
import { factoryUnavailable, isTerminal, ProjectTile } from './common';

function NewProjectSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const { create } = useProjectActions();
  const navigate = useNavigate();
  const [f, setF] = React.useState({ key: '', name: '', description: '', provider: 'github', owner: '', repo: '', branch: 'main', simulated: false });
  const set = (k: keyof typeof f) => (e: React.ChangeEvent<HTMLInputElement | HTMLTextAreaElement>) => setF((p) => ({ ...p, [k]: e.target.value }));
  const keyErr = f.key && !/^[A-Z][A-Z0-9]{1,9}$/.test(f.key) ? 'Two to ten capital letters or digits, starting with a letter.' : null;
  return (
    <Sheet open={open} onOpenChange={(o) => !create.isPending && onOpenChange(o)}>
      <SheetContent width={480}>
        <SheetHeader>
          <SheetTitle>New project</SheetTitle>
          <SheetDescription>A repository the factory plans and builds work for.</SheetDescription>
        </SheetHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            if (keyErr) return;
            create.mutate(
              {
                key: f.key,
                name: f.name.trim(),
                description: f.description.trim() || undefined,
                repo: f.owner || f.repo ? { provider: f.provider, owner: f.owner.trim(), name: f.repo.trim(), default_branch: f.branch.trim() || 'main' } : undefined,
                settings: { simulated: f.simulated },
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
            <Button type="submit" loading={create.isPending} disabled={!f.key || !f.name.trim() || !!keyErr}>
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

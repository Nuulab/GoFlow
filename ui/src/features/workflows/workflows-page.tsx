import { Play, Workflow as WorkflowIcon } from 'lucide-react';
import * as React from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { useKeys } from '@/app/shortcuts';
import { JsonField, parseJsonInput } from '@/components/console/json-field';
import { Page, PageHeader } from '@/components/console/page';
import { RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { Tooltip } from '@/components/ui/tooltip';
import { useStartWorkflow, useWorkflows } from '@/data/ops';
import { errorMessage } from '@/lib/api';
import { count, duration, elapsed, shortId } from '@/lib/format';
import { useNow } from '@/lib/hooks';
import type { Workflow } from '@/types/api';

export const workflowsUnavailable = {
  what: 'Workflows',
  enable: 'Start the server with a workflow engine (pkg/workflow) so runs are recorded at /api/workflows.',
};

export function StartWorkflowDialog({ open, onOpenChange, initialName = '', initialInput = '' }: { open: boolean; onOpenChange: (o: boolean) => void; initialName?: string; initialInput?: string }) {
  const start = useStartWorkflow();
  const navigate = useNavigate();
  const [name, setName] = React.useState(initialName);
  const [input, setInput] = React.useState(initialInput);
  const [err, setErr] = React.useState<string | null>(null);
  React.useEffect(() => {
    if (open) {
      setName(initialName);
      setInput(initialInput);
      setErr(null);
      start.reset();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  const submit = () => {
    const parsed = parseJsonInput(input);
    if (!parsed.ok) return setErr(parsed.error);
    if (!name.trim()) return;
    start.mutate(
      { name: name.trim(), input: parsed.value },
      {
        onSuccess: (wf) => {
          toast.success(`Started ${name.trim()}`, { description: wf?.id });
          onOpenChange(false);
          if (wf?.id) navigate(`/workflows/${encodeURIComponent(wf.id)}`);
        },
      },
    );
  };
  return (
    <Dialog open={open} onOpenChange={(o) => !start.isPending && onOpenChange(o)}>
      <DialogContent size="md">
        <DialogHeader>
          <DialogTitle>Start a workflow</DialogTitle>
          <DialogDescription>Runs a workflow registered on the server's engine.</DialogDescription>
        </DialogHeader>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
          className="contents"
          onKeyDown={(e) => {
            if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') submit();
          }}
        >
          <DialogBody>
            <Field label="Workflow name" htmlFor="wf-name" help="The name the workflow was registered under.">
              <Input id="wf-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus className="font-mono text-xs" />
            </Field>
            <JsonField id="wf-input" label="Input" value={input} onChange={setInput} error={err} optional help="JSON passed to the workflow. Leave empty for {}." />
            {start.isError ? <p className="text-sm text-danger-text">{errorMessage(start.error)}</p> : null}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={start.isPending}>
              Cancel
            </Button>
            <Button type="submit" loading={start.isPending} disabled={!name.trim()}>
              <Play /> Start workflow
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

const filters = ['all', 'running', 'paused', 'failed', 'completed'] as const;

function RunsTable({ runs }: { runs: Workflow[] }) {
  const navigate = useNavigate();
  const now = useNow(1000);
  const [focus, setFocus] = React.useState(0);
  const refs = React.useRef<(HTMLTableRowElement | null)[]>([]);
  const move = (d: number) => {
    const i = Math.max(0, Math.min(runs.length - 1, focus + d));
    setFocus(i);
    refs.current[i]?.focus();
  };
  useKeys({ j: () => move(1), k: () => move(-1) });
  return (
    <Table aria-label="Workflow runs">
      <TableHeader>
        <TableRow>
          <TableHead className="w-[130px]">Status</TableHead>
          <TableHead>Workflow</TableHead>
          <TableHead className="hidden md:table-cell">Run</TableHead>
          <TableHead className="hidden lg:table-cell">Current state</TableHead>
          <TableHead className="w-[100px] text-right">Duration</TableHead>
          <TableHead className="hidden w-[120px] sm:table-cell">Started</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {runs.map((w, i) => {
          const to = `/workflows/${encodeURIComponent(w.id)}`;
          const ms = elapsed(w.started_at ?? w.created_at, w.completed_at, now.getTime());
          return (
            <TableRow
              key={w.id}
              ref={(el) => {
                refs.current[i] = el;
              }}
              tabIndex={i === focus ? 0 : -1}
              onFocus={() => setFocus(i)}
              onClick={() => navigate(to)}
              onKeyDown={(e) => e.key === 'Enter' && navigate(to)}
              className="cursor-pointer outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
            >
              <TableCell>
                <StatusPill machine="workflow" value={w.status} dense />
              </TableCell>
              <TableCell className="font-medium">{w.name ?? 'Unnamed'}</TableCell>
              <TableCell className="hidden md:table-cell">
                <Tooltip content={w.id}>
                  <span className="font-mono text-xs text-muted-foreground">{shortId(w.id, 14)}</span>
                </Tooltip>
              </TableCell>
              <TableCell className="hidden font-mono text-xs lg:table-cell">{w.current_state ?? <span className="text-muted-foreground">Unknown</span>}</TableCell>
              <TableCell className="text-right tabular-nums">{duration(ms) ?? <span className="text-muted-foreground">Unknown</span>}</TableCell>
              <TableCell className="hidden text-muted-foreground sm:table-cell">
                <RelTime value={w.started_at ?? w.created_at} />
              </TableCell>
            </TableRow>
          );
        })}
      </TableBody>
    </Table>
  );
}

export function WorkflowsPage() {
  useCrumbs([{ label: 'Workflows' }]);
  const [params, setParams] = useSearchParams();
  const status = (params.get('status') ?? 'all') as (typeof filters)[number];
  const [q, setQ] = React.useState('');
  const [startOpen, setStartOpen] = React.useState(false);
  const query = useWorkflows();
  const all = query.data ?? [];
  const counts = Object.fromEntries(filters.map((f) => [f, f === 'all' ? all.length : all.filter((w) => w.status === f).length]));
  return (
    <Page>
      <PageHeader
        title="Workflows"
        subtitle="Workflow runs started on this server, their states, signals and output."
        actions={
          <Button size="sm" onClick={() => setStartOpen(true)}>
            <Play /> Start workflow
          </Button>
        }
        toolbar={
          <>
            <Segmented
              label="Status"
              value={status}
              onValueChange={(v) => setParams(v === 'all' ? {} : { status: v }, { replace: true })}
              items={filters.map((f) => ({ value: f, label: f === 'all' ? 'All' : f.charAt(0).toUpperCase() + f.slice(1), count: f === 'all' ? undefined : counts[f] }))}
            />
            <Input data-page-search aria-label="Search runs by name or id" placeholder="Search" value={q} onChange={(e) => setQ(e.target.value)} className="h-7 w-48" />
          </>
        }
      />
      <div className="min-h-0 flex-1 overflow-auto">
        <QueryState query={query} what="workflow runs" unavailable={workflowsUnavailable}>
          {(runs) => {
            const shown = runs.filter((w) => (status === 'all' || w.status === status) && (!q || `${w.name} ${w.id}`.toLowerCase().includes(q.toLowerCase())));
            if (!runs.length)
              return (
                <EmptyState
                  icon={WorkflowIcon}
                  action={
                    <Button onClick={() => setStartOpen(true)}>
                      <Play /> Start workflow
                    </Button>
                  }
                >
                  No workflow runs yet. Start one here or with the SDK, and it appears with its steps and trace.
                </EmptyState>
              );
            if (!shown.length) return <EmptyState icon={WorkflowIcon}>No runs match these filters.</EmptyState>;
            return (
              <>
                <RunsTable runs={shown} />
                <p className="px-page py-3 text-xs text-muted-foreground">
                  {count(shown.length)} runs · {count(counts.running)} running · {count(counts.failed)} failed
                </p>
              </>
            );
          }}
        </QueryState>
      </div>
      <StartWorkflowDialog open={startOpen} onOpenChange={setStartOpen} />
    </Page>
  );
}

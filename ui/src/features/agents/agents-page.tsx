// Agents: managed agents and a live run with the event stream (feed).
import { Bot, Brain, CircleStop, Eraser, MessageSquare, Play, Plus, Terminal, Trash2, Wrench } from 'lucide-react';
import * as React from 'react';
import { useNavigate, useParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { Page, PageBody, PageHeader, Section } from '@/components/console/page';
import { CopyButton, MonoBlock, Property, PropertyList, RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusIcon, StatusPill } from '@/components/console/status';
import { TraceLinkButton } from '@/components/console/trace-link';
import { AgentRuns } from './agent-runs';
import { ConfirmDialog } from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input, Textarea } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { useAgent, useAgentActions, useAgents, streamUrls } from '@/data/ops';
import { errorMessage } from '@/lib/api';
import { cn } from '@/lib/cn';
import { clockTime, count } from '@/lib/format';
import { pushRecent } from '@/lib/recents';
import { postStream } from '@/lib/sse';

const agentsUnavailable = { what: 'Managed agents', enable: 'Configure an LLM on the server so agents can be created at /api/agents.' };

function CreateAgentDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const { create } = useAgentActions();
  const navigate = useNavigate();
  const [id, setId] = React.useState('');
  const [max, setMax] = React.useState('');
  return (
    <Dialog open={open} onOpenChange={(o) => !create.isPending && onOpenChange(o)}>
      <DialogContent size="sm">
        <DialogHeader>
          <DialogTitle>New agent</DialogTitle>
          <DialogDescription>A managed ReAct agent with the server's tools.</DialogDescription>
        </DialogHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            create.mutate(
              { id: id.trim(), max_iterations: max ? Number(max) : undefined },
              {
                onSuccess: (a) => {
                  toast.success(`Created agent ${a?.id ?? id}`);
                  onOpenChange(false);
                  navigate(`/agents/${encodeURIComponent(a?.id ?? id)}`);
                },
              },
            );
          }}
        >
          <DialogBody>
            <Field label="Agent id" htmlFor="agent-id" help="Leave empty for a generated id." optional>
              <Input id="agent-id" value={id} onChange={(e) => setId(e.target.value)} className="font-mono text-xs" autoFocus />
            </Field>
            <Field label="Max iterations" htmlFor="agent-max" optional help="Defaults to the server setting.">
              <Input id="agent-max" inputMode="numeric" value={max} onChange={(e) => setMax(e.target.value.replace(/\D/g, ''))} className="w-32 tabular-nums" />
            </Field>
            {create.isError ? <p className="text-sm text-danger-text">{errorMessage(create.error)}</p> : null}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button type="submit" loading={create.isPending}>
              Create agent
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

export function AgentsPage() {
  useCrumbs([{ label: 'Agents' }]);
  const query = useAgents();
  const navigate = useNavigate();
  const [open, setOpen] = React.useState(false);
  return (
    <Page>
      <PageHeader
        title="Agents"
        subtitle="Managed agents on this server. Run a task and watch each thought, tool call and answer."
        actions={
          <Button size="sm" onClick={() => setOpen(true)}>
            <Plus /> New agent
          </Button>
        }
      />
      <div className="min-h-0 flex-1 overflow-auto">
        <QueryState query={query} what="agents" unavailable={agentsUnavailable}>
          {(agents) =>
            agents.length === 0 ? (
              <EmptyState
                icon={Bot}
                action={
                  <Button onClick={() => setOpen(true)}>
                    <Plus /> New agent
                  </Button>
                }
              >
                No agents yet. Create one, or run a task on any id and it is created for you.
              </EmptyState>
            ) : (
              <Table aria-label="Agents">
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-[120px]">Status</TableHead>
                    <TableHead>Agent</TableHead>
                    <TableHead className="hidden sm:table-cell">Created</TableHead>
                    <TableHead>Last run</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {agents.map((a) => (
                    <TableRow
                      key={a.id}
                      tabIndex={0}
                      onClick={() => navigate(`/agents/${encodeURIComponent(a.id)}`)}
                      onKeyDown={(e) => e.key === 'Enter' && navigate(`/agents/${encodeURIComponent(a.id)}`)}
                      className="cursor-pointer outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                    >
                      <TableCell>
                        <StatusPill machine="agent" value={a.status} dense />
                      </TableCell>
                      <TableCell className="font-mono text-xs">{a.id}</TableCell>
                      <TableCell className="hidden text-muted-foreground sm:table-cell">
                        <RelTime value={a.created_at} />
                      </TableCell>
                      <TableCell className="text-muted-foreground">{a.last_run_at ? <RelTime value={a.last_run_at} /> : 'Never'}</TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            )
          }
        </QueryState>
      </div>
      <CreateAgentDialog open={open} onOpenChange={setOpen} />
    </Page>
  );
}

interface RunEvent {
  type: 'start' | 'token' | 'thought' | 'tool_call' | 'tool_result' | 'step' | 'done' | 'error' | string;
  iteration?: number;
  content?: string;
  tool?: string;
  input?: string;
  output?: string;
  error?: string;
  time?: string;
  iterations?: number;
}

const feedIcon: Record<string, { icon: React.ElementType; className?: string; verb: string }> = {
  start: { icon: Play, verb: 'Started' },
  thought: { icon: Brain, verb: 'Thought' },
  tool_call: { icon: Wrench, verb: 'Called' },
  tool_result: { icon: Terminal, verb: 'Result from' },
  step: { icon: MessageSquare, verb: 'Step' },
  done: { icon: Play, verb: 'Answered' },
  error: { icon: CircleStop, className: 'text-danger-text', verb: 'Failed' },
};

function Feed({ events }: { events: RunEvent[] }) {
  const ref = React.useRef<HTMLOListElement>(null);
  const atBottom = React.useRef(true);
  React.useEffect(() => {
    const el = ref.current;
    if (el && atBottom.current) el.scrollTop = el.scrollHeight;
  }, [events.length]);
  const shown = events.filter((e) => e.type !== 'token');
  if (!shown.length) return <p className="text-sm text-muted-foreground">Waiting for the first event…</p>;
  return (
    <ol
      ref={ref}
      role="log"
      aria-live="off"
      aria-label="Run events"
      onScroll={(e) => {
        const el = e.currentTarget;
        atBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 24;
      }}
      className="flex max-h-[480px] flex-col overflow-auto rounded-lg border border-border"
    >
      {shown.map((e, i) => {
        const m = feedIcon[e.type] ?? { icon: MessageSquare, verb: e.type };
        const Icon = m.icon;
        const detail = e.error ?? e.output ?? e.input ?? e.content;
        return (
          <li key={i} className="flex gap-3 border-b border-border px-3 py-2 last:border-b-0">
            <span className="w-16 shrink-0 font-mono text-xs text-muted-foreground tabular-nums">{clockTime(e.time) ?? ''}</span>
            <Icon className={cn('mt-0.5 size-3.5 shrink-0 text-muted-foreground', m.className)} strokeWidth={1.5} aria-hidden />
            <div className="flex min-w-0 flex-1 flex-col gap-0.5">
              <span className="text-sm">
                {m.verb} {e.tool ? <span className="font-mono text-xs">{e.tool}</span> : null}
                {e.iteration ? <span className="text-xs text-muted-foreground"> · iteration {e.iteration}</span> : null}
              </span>
              {detail ? <span className={cn('line-clamp-3 font-mono text-xs break-all whitespace-pre-wrap text-muted-foreground', e.type === 'error' && 'text-danger-text')}>{detail}</span> : null}
            </div>
          </li>
        );
      })}
    </ol>
  );
}

function RunPanel({ agentId }: { agentId: string }) {
  const [task, setTask] = React.useState('');
  const [events, setEvents] = React.useState<RunEvent[]>([]);
  const [output, setOutput] = React.useState('');
  const [running, setRunning] = React.useState(false);
  const [error, setError] = React.useState<string | null>(null);
  const abort = React.useRef<AbortController | null>(null);
  const { stop } = useAgentActions();

  const run = async () => {
    if (!task.trim() || running) return;
    setEvents([]);
    setOutput('');
    setError(null);
    setRunning(true);
    const ctrl = new AbortController();
    abort.current = ctrl;
    try {
      for await (const ev of postStream<RunEvent>(streamUrls.agent(agentId), { task }, ctrl.signal)) {
        if (ev.type === 'token' && ev.content) setOutput((o) => o + ev.content);
        if (ev.type === 'done') setOutput(ev.output ?? ev.content ?? '');
        if (ev.type === 'error') setError(ev.error ?? 'The run failed.');
        setEvents((prev) => [...prev.slice(-999), { ...ev, time: ev.time ?? new Date().toISOString() }]);
      }
    } catch (e) {
      if ((e as Error).name !== 'AbortError') setError((e as Error).message);
    } finally {
      setRunning(false);
      abort.current = null;
    }
  };

  return (
    <div className="flex flex-col gap-4">
      <form
        className="flex flex-col gap-2"
        onSubmit={(e) => {
          e.preventDefault();
          void run();
        }}
      >
        <Field label="Task" htmlFor="agent-task" help="⌘ Enter runs the task. The run streams its thoughts, tool calls and answer.">
          <Textarea
            id="agent-task"
            rows={3}
            value={task}
            onChange={(e) => setTask(e.target.value)}
            onKeyDown={(e) => {
              if ((e.metaKey || e.ctrlKey) && e.key === 'Enter') void run();
            }}
            placeholder="Summarise the failed jobs from the last hour"
          />
        </Field>
        <div className="flex gap-2">
          <Button type="submit" loading={running} disabled={!task.trim()}>
            <Play /> Run task
          </Button>
          {running ? (
            <Button
              type="button"
              variant="outline"
              onClick={() => {
                abort.current?.abort();
                stop.mutate(agentId);
              }}
            >
              <CircleStop /> Stop
            </Button>
          ) : null}
        </div>
      </form>
      {events.length || running ? (
        <>
          <Section title="Events" actions={running ? <span className="flex items-center gap-1.5 text-xs text-muted-foreground"><StatusIcon glyph="live" tone="info" size={12} /> Running</span> : undefined}>
            <Feed events={events} />
          </Section>
          <Section title="Answer">
            {error ? <MonoBlock value={error} wrap label="Error" /> : <MonoBlock value={output} wrap label="Answer" emptyText={running ? 'Waiting for the answer…' : 'No answer'} />}
          </Section>
        </>
      ) : null}
    </div>
  );
}

export function AgentDetailPage() {
  const { agentId = '' } = useParams();
  const query = useAgent(agentId);
  const actions = useAgentActions();
  const navigate = useNavigate();
  const [confirmDelete, setConfirmDelete] = React.useState(false);
  useCrumbs([{ label: 'Agents', to: '/agents' }, { label: agentId, mono: true }]);
  React.useEffect(() => pushRecent({ kind: 'agent', id: agentId, label: agentId, to: `/agents/${encodeURIComponent(agentId)}` }), [agentId]);
  const a = query.data;
  return (
    <Page>
      <PageHeader
        title={agentId}
        subtitle={a ? <>Created <RelTime value={a.created_at} />{a.last_run_at ? <>, last run <RelTime value={a.last_run_at} /></> : ', never run'}.</> : 'Running a task creates this agent if it does not exist.'}
        meta={a ? <StatusPill machine="agent" value={a.status} variant="pill" /> : null}
        actions={
          <>
            <TraceLinkButton kind="agent" id={agentId} />
            {a ? (
              <>
                <Button variant="outline" size="sm" loading={actions.reset.isPending} onClick={() => actions.reset.mutate(agentId, { onSuccess: () => toast.success('Cleared the agent memory'), onError: (e) => toast.error("Couldn't reset", { description: errorMessage(e) }) })}>
                  <Eraser /> Reset memory
                </Button>
                <Button variant="outline" size="sm" className="text-danger-text" onClick={() => setConfirmDelete(true)}>
                  <Trash2 /> Delete
                </Button>
              </>
            ) : null}
          </>
        }
      />
      <PageBody>
        <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_280px]">
          <div className="flex min-w-0 flex-col gap-6">
            <RunPanel agentId={agentId} />
            <Section title="Recent runs">
              <AgentRuns agentId={agentId} />
            </Section>
          </div>
          <aside aria-label="Agent properties" className="xl:border-l xl:border-border xl:pl-6">
            {a ? (
              <PropertyList>
                <Property label="Agent id">
                  <span className="font-mono text-xs">{a.id}</span>
                  <CopyButton value={a.id} label="Copy agent id" />
                </Property>
                <Property label="Status">
                  <StatusPill machine="agent" value={a.status} />
                </Property>
                <Property label="Iterations">{'max_iterations' in a && a.max_iterations ? <span className="tabular-nums">{count(a.max_iterations)} at most</span> : null}</Property>
              </PropertyList>
            ) : query.isError ? (
              <p className="text-sm text-muted-foreground">{errorMessage(query.error)}</p>
            ) : null}
          </aside>
        </div>
      </PageBody>
      <ConfirmDialog
        open={confirmDelete}
        onOpenChange={setConfirmDelete}
        title={`Delete agent ${agentId}?`}
        description="Its memory is dropped and a running task is stopped. This can't be undone."
        confirmLabel="Delete agent"
        destructive
        loading={actions.remove.isPending}
        onConfirm={() =>
          actions.remove.mutate(agentId, {
            onSuccess: () => {
              toast.success(`Deleted agent ${agentId}`);
              navigate('/agents');
            },
            onError: (e) => toast.error("Couldn't delete the agent", { description: errorMessage(e) }),
          })
        }
      />
    </Page>
  );
}

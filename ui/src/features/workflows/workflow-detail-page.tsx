// A workflow run: its steps (from the run's trace), state strip, live step
// output, events, the trace link, and signal, pause, resume and run-again actions.
import { Pause, Play, RotateCcw, Send } from 'lucide-react';
import * as React from 'react';
import { useParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { EventTimeline } from '@/components/console/event-timeline';
import { JsonField, parseJsonInput } from '@/components/console/json-field';
import { Page, PageBody, PageHeader, Section } from '@/components/console/page';
import { CopyButton, MonoBlock, Property, PropertyList, RelTime } from '@/components/console/primitives';
import { QueryState } from '@/components/console/states';
import { StatusIcon, StatusPill } from '@/components/console/status';
import { TraceLinkButton } from '@/components/console/trace-link';
import { Button } from '@/components/ui/button';
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { useEvents, useWorkflow, useWorkflowActions, streamUrls } from '@/data/ops';
import { errorMessage } from '@/lib/api';
import { cn } from '@/lib/cn';
import { clockTime, duration, elapsed, prettyJson, shortId } from '@/lib/format';
import { useNow } from '@/lib/hooks';
import { pushRecent } from '@/lib/recents';
import { useEventSource } from '@/lib/sse';
import type { Workflow, WorkflowStreamChunk } from '@/types/api';
import { StepTimeline } from './step-timeline';
import { StartWorkflowDialog, workflowsUnavailable } from './workflows-page';

/** The run's states as an ordered strip: done, current, still to come (stage strip). */
function StateStrip({ wf }: { wf: Workflow }) {
  const states = wf.states ?? [];
  if (!states.length) return <p className="text-sm text-muted-foreground">This workflow doesn't report its states.</p>;
  const cur = wf.current_state ? states.indexOf(wf.current_state) : -1;
  const finished = wf.status === 'completed';
  const failed = wf.status === 'failed';
  return (
    <ol className="flex flex-wrap items-center gap-1" aria-label="Workflow states">
      {states.map((s, i) => {
        const done = finished || (cur >= 0 && i < cur);
        const current = !finished && i === cur;
        return (
          <li key={s} className="flex items-center gap-1">
            {i > 0 ? (
              <span aria-hidden className="text-subtle-foreground">
                ›
              </span>
            ) : null}
            <span
              aria-current={current ? 'step' : undefined}
              className={cn(
                'inline-flex h-7 items-center gap-1.5 rounded-lg px-2 font-mono text-xs',
                current && !failed && 'bg-accent font-medium text-foreground',
                current && failed && 'bg-danger-subtle text-danger-text',
                !current && !done && 'text-muted-foreground',
              )}
            >
              {done ? <StatusIcon glyph="check" tone="success" size={12} /> : current ? <StatusIcon glyph={failed ? 'x' : wf.status === 'paused' ? 'pause' : 'pie-2'} tone={failed ? 'danger' : wf.status === 'paused' ? 'warn' : 'info'} size={12} /> : null}
              {s}
              <span className="sr-only">{done ? ': done' : current ? ': current' : ': not reached'}</span>
            </span>
          </li>
        );
      })}
    </ol>
  );
}

function StepOutput({ wf }: { wf: Workflow }) {
  const [chunks, setChunks] = React.useState<WorkflowStreamChunk[]>([]);
  const state = useEventSource<WorkflowStreamChunk>({
    url: streamUrls.workflow(wf.id),
    enabled: wf.status === 'running' || wf.status === 'paused',
    onMessage: (c) => setChunks((prev) => [...prev.slice(-500), c]),
  });
  if (!chunks.length) {
    return (
      <p className="text-sm text-muted-foreground">
        {wf.status === 'running'
          ? state === 'open'
            ? 'Waiting for output…'
            : 'Steps that write output with workflow.GetWritable appear here while the run is live.'
          : 'No live output. Output streams only while the run is running.'}
      </p>
    );
  }
  return (
    <ol role="log" aria-live="off" className="max-h-80 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs leading-[18px]">
      {chunks.map((c, i) => (
        <li key={i} className="flex gap-3">
          <span className="shrink-0 text-muted-foreground tabular-nums">{clockTime(c.timestamp)}</span>
          <span className="shrink-0 text-info-text">{c.step_name ?? 'step'}</span>
          <span className="min-w-0 break-all whitespace-pre-wrap">{typeof c.data === 'string' ? c.data : prettyJson(c.data)}</span>
        </li>
      ))}
    </ol>
  );
}

function SignalDialog({ open, onOpenChange, runId }: { open: boolean; onOpenChange: (o: boolean) => void; runId: string }) {
  const { signal } = useWorkflowActions(runId);
  const [name, setName] = React.useState('');
  const [data, setData] = React.useState('');
  const [err, setErr] = React.useState<string | null>(null);
  const submit = () => {
    const parsed = parseJsonInput(data);
    if (!parsed.ok) return setErr(parsed.error);
    signal.mutate(
      { signal: name.trim(), data: parsed.value },
      {
        onSuccess: () => {
          toast.success(`Sent signal ${name.trim()}`);
          onOpenChange(false);
          setName('');
          setData('');
        },
      },
    );
  };
  return (
    <Dialog open={open} onOpenChange={(o) => !signal.isPending && onOpenChange(o)}>
      <DialogContent size="md">
        <DialogHeader>
          <DialogTitle>Send a signal</DialogTitle>
          <DialogDescription>Signals are delivered by name to the run waiting on them.</DialogDescription>
        </DialogHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <DialogBody>
            <Field label="Signal" htmlFor="sig-name">
              <Input id="sig-name" value={name} onChange={(e) => setName(e.target.value)} autoFocus className="font-mono text-xs" placeholder="approved" />
            </Field>
            <JsonField id="sig-data" label="Data" value={data} onChange={setData} error={err} optional rows={5} />
            {signal.isError ? <p className="text-sm text-danger-text">{errorMessage(signal.error)}</p> : null}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={signal.isPending}>
              Cancel
            </Button>
            <Button type="submit" loading={signal.isPending} disabled={!name.trim()}>
              <Send /> Send signal
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function RunView({ wf }: { wf: Workflow }) {
  const actions = useWorkflowActions(wf.id);
  const events = useEvents(wf.id, 200);
  const now = useNow(1000);
  const [signalOpen, setSignalOpen] = React.useState(false);
  const [againOpen, setAgainOpen] = React.useState(false);
  const ms = elapsed(wf.started_at ?? wf.created_at, wf.completed_at, now.getTime());
  useCrumbs([{ label: 'Workflows', to: '/workflows' }, { label: wf.name ?? shortId(wf.id) ?? wf.id }]);
  React.useEffect(() => pushRecent({ kind: 'workflow', id: wf.id, label: wf.name ?? wf.id, to: `/workflows/${encodeURIComponent(wf.id)}` }), [wf.id, wf.name]);
  const act = (m: typeof actions.pause, verb: string) =>
    m.mutate(undefined, { onSuccess: () => toast.success(`${verb} ${wf.name ?? 'run'}`), onError: (e) => toast.error(`Couldn't ${verb.toLowerCase()} the run`, { description: errorMessage(e) }) });

  return (
    <Page>
      <PageHeader
        title={wf.name ?? 'Workflow run'}
        keyText={
          <span className="inline-flex items-center">
            {shortId(wf.id, 14)}
            <CopyButton value={wf.id} label="Copy run id" />
          </span>
        }
        subtitle={
          <>
            Started <RelTime value={wf.started_at ?? wf.created_at} />
            {ms !== null ? `, ${duration(ms)}${wf.completed_at ? '' : ' so far'}` : ''}.
          </>
        }
        meta={
          <>
            <StatusPill machine="workflow" value={wf.status} variant="pill" />
            {wf.current_state ? <span className="font-mono text-xs text-muted-foreground">at {wf.current_state}</span> : null}
          </>
        }
        actions={
          <>
            <TraceLinkButton kind="workflow" id={wf.id} />
            {wf.status === 'running' ? (
              <Button variant="outline" size="sm" loading={actions.pause.isPending} onClick={() => act(actions.pause, 'Paused')}>
                <Pause /> Pause
              </Button>
            ) : null}
            {wf.status === 'paused' || wf.status === 'failed' ? (
              <Button variant="outline" size="sm" loading={actions.resume.isPending} onClick={() => act(actions.resume, 'Resumed')}>
                <Play /> Resume
              </Button>
            ) : null}
            <Button variant="outline" size="sm" onClick={() => setSignalOpen(true)}>
              <Send /> Signal
            </Button>
            <Button size="sm" variant={wf.status === 'failed' ? 'default' : 'secondary'} onClick={() => setAgainOpen(true)}>
              <RotateCcw /> Run again
            </Button>
          </>
        }
      />
      <PageBody>
        <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_280px]">
          <div className="flex min-w-0 flex-col gap-6">
            {wf.error ? (
              <Section title="Error">
                <MonoBlock value={wf.error} wrap label="Error" />
              </Section>
            ) : null}
            <Section title="Steps">
              <StepTimeline runId={wf.id} live={wf.status === 'running'} />
            </Section>
            <Section title="States">
              <StateStrip wf={wf} />
            </Section>
            <Section title="Step output">
              <StepOutput wf={wf} />
            </Section>
            <Section title="Events">{events.data ? <EventTimeline events={events.data} /> : events.isError ? <p className="text-sm text-muted-foreground">Couldn't read events. {errorMessage(events.error)}</p> : null}</Section>
          </div>
          <aside aria-label="Run properties" className="flex flex-col gap-4 xl:border-l xl:border-border xl:pl-6">
            <PropertyList>
              <Property label="Status">
                <StatusPill machine="workflow" value={wf.status} />
              </Property>
              <Property label="Workflow">
                <span className="font-mono text-xs">{wf.name ?? 'Unknown'}</span>
              </Property>
              <Property label="Started">
                <RelTime value={wf.started_at ?? wf.created_at} mode="date" />
              </Property>
              <Property label="Completed">{wf.completed_at ? <RelTime value={wf.completed_at} mode="date" /> : <span className="text-muted-foreground">Not yet</span>}</Property>
              <Property label="Duration">
                <span className="tabular-nums">{duration(ms) ?? 'Unknown'}</span>
              </Property>
            </PropertyList>
            <div className="flex flex-col gap-2">
              <h3 className="text-xs font-medium text-muted-foreground">Input</h3>
              <MonoBlock value={wf.input} json label="Input" />
            </div>
            <div className="flex flex-col gap-2">
              <h3 className="text-xs font-medium text-muted-foreground">Result</h3>
              <MonoBlock value={wf.result} json label="Result" emptyText={wf.status === 'completed' ? 'No result recorded' : 'No result yet'} />
            </div>
          </aside>
        </div>
      </PageBody>
      <SignalDialog open={signalOpen} onOpenChange={setSignalOpen} runId={wf.id} />
      <StartWorkflowDialog open={againOpen} onOpenChange={setAgainOpen} initialName={wf.name ?? ''} initialInput={wf.input ? prettyJson(wf.input) : ''} />
    </Page>
  );
}

export function WorkflowDetailPage() {
  const { runId = '' } = useParams();
  const query = useWorkflow(runId);
  useCrumbs(query.data ? null : [{ label: 'Workflows', to: '/workflows' }, { label: shortId(runId) ?? 'Run', mono: true }]);
  return (
    <QueryState query={query} what="this workflow run" unavailable={workflowsUnavailable} notFound={<>No workflow run {runId} on this server.</>}>
      {(wf) => <RunView wf={wf} />}
    </QueryState>
  );
}

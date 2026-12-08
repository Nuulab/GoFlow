import { RotateCcw } from 'lucide-react';
import * as React from 'react';
import { useParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { EventTimeline } from '@/components/console/event-timeline';
import { Page, PageBody, PageHeader, Section } from '@/components/console/page';
import { CopyButton, MonoBlock, Property, PropertyList, RelTime } from '@/components/console/primitives';
import { QueryState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { RecordTrace } from '@/components/console/record-trace';
import { TraceLinkButton } from '@/components/console/trace-link';
import { Button } from '@/components/ui/button';
import { useEvents, useJob, useRetryJob } from '@/data/ops';
import { errorMessage } from '@/lib/api';
import { shortId } from '@/lib/format';
import { pushRecent } from '@/lib/recents';
import type { Job } from '@/types/api';

type JobRecord = Job & { metadata?: Record<string, string>; duration?: number; started_at?: string; completed_at?: string };

function JobView({ job }: { job: JobRecord }) {
  const retry = useRetryJob();
  const events = useEvents(job.id, 200);
  const type = job.type ?? job.name ?? 'Job';
  useCrumbs([{ label: 'Queues', to: '/queues' }, { label: type }, { label: shortId(job.id) ?? job.id, mono: true }]);
  React.useEffect(() => pushRecent({ kind: 'job', id: job.id, label: type, to: `/queues/jobs/${encodeURIComponent(job.id)}` }), [job.id, type]);
  const attempts = (events.data ?? []).filter((e) => /start|lease|process|attempt|retr/i.test(e.type)).length;
  return (
    <Page>
      <PageHeader
        title={type}
        keyText={
          <span className="inline-flex items-center">
            {shortId(job.id, 10)}
            <CopyButton value={job.id} label="Copy job id" />
          </span>
        }
        subtitle={
          <>
            Created <RelTime value={job.created_at} />. Attempt {job.attempts ?? 0} of {job.max_retries ?? 'unknown'}.
          </>
        }
        meta={<StatusPill machine="job" value={job.status} variant="pill" />}
        actions={
          <>
            <TraceLinkButton kind="job" id={job.id} />
            <Button
              size="sm"
              variant={job.status === 'failed' ? 'default' : 'secondary'}
              loading={retry.isPending}
              onClick={() =>
                retry.mutate(job.id, {
                  onSuccess: () => toast.success(`Retried ${type}`),
                  onError: (e) => toast.error("Couldn't retry the job", { description: errorMessage(e) }),
                })
              }
            >
              <RotateCcw /> Retry
            </Button>
          </>
        }
      />
      <PageBody>
        <div className="grid gap-6 xl:grid-cols-[minmax(0,1fr)_280px]">
          <div className="flex min-w-0 flex-col gap-6">
            {job.error ? (
              <Section title="Error">
                <MonoBlock value={job.error} wrap label="Error" />
              </Section>
            ) : null}
            <Section title="Trace">
              <RecordTrace kind="job" id={job.id} live={job.status === 'running'} />
            </Section>
            <Section title="Attempts and events">
              {events.data ? <EventTimeline events={events.data} /> : events.isError ? <p className="text-sm text-muted-foreground">Couldn't read events. {errorMessage(events.error)}</p> : null}
              {events.data && attempts ? <p className="text-xs text-muted-foreground">{attempts} attempt events recorded.</p> : null}
            </Section>
            <Section title="Payload">
              <MonoBlock value={job.payload} json label="Payload" />
            </Section>
            <Section title="Result">
              <MonoBlock value={job.result} json label="Result" emptyText={job.status === 'completed' ? 'No result recorded' : 'No result yet'} />
            </Section>
          </div>
          <aside aria-label="Job properties" className="xl:border-l xl:border-border xl:pl-6">
            <PropertyList>
              <Property label="Status">
                <StatusPill machine="job" value={job.status} />
              </Property>
              <Property label="Type">
                <span className="font-mono text-xs">{type}</span>
              </Property>
              <Property label="Attempts">
                <span className="tabular-nums">
                  {job.attempts ?? 0} of {job.max_retries ?? 'unknown'}
                </span>
              </Property>
              <Property label="Priority">{job.priority !== undefined ? <span className="tabular-nums">{job.priority}</span> : null}</Property>
              <Property label="Created">
                <RelTime value={job.created_at} mode="date" />
              </Property>
              {job.metadata
                ? Object.entries(job.metadata).map(([k, v]) => (
                    <Property key={k} label={k} mono>
                      {v}
                    </Property>
                  ))
                : null}
            </PropertyList>
          </aside>
        </div>
      </PageBody>
    </Page>
  );
}

export function JobDetailPage() {
  const { jobId = '' } = useParams();
  const query = useJob(jobId);
  useCrumbs(query.data ? null : [{ label: 'Queues', to: '/queues' }, { label: shortId(jobId) ?? 'Job', mono: true }]);
  return (
    <QueryState query={query} what="this job" notFound={<>No job {jobId} on this server. The server keeps recent jobs in memory.</>} unavailable={{ what: 'The queue', enable: 'Configure a queue on the server.' }}>
      {(job) => <JobView job={job as JobRecord} />}
    </QueryState>
  );
}

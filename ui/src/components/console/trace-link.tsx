// Finds the trace of a record (job, workflow run, agent, mission) and links to it.
import { ChartGantt } from 'lucide-react';
import { Link } from 'react-router';
import { Button } from '@/components/ui/button';
import { Spinner } from '@/components/ui/spinner';
import { Tooltip } from '@/components/ui/tooltip';
import { useTraceFor } from '@/data/traces';
import { isUnavailable } from '@/lib/api';
import { traceLink, tracesFor } from '@/lib/links';

export function TraceLinkButton({ kind, id, traceId, size = 'sm' }: { kind: 'job' | 'workflow' | 'agent' | 'mission'; id: string; traceId?: string; size?: 'sm' | 'xs' }) {
  const q = useTraceFor(kind, traceId ? undefined : id);
  if (traceId) {
    return (
      <Button variant="outline" size={size} asChild>
        <Link to={traceLink(traceId)}>
          <ChartGantt /> Open trace
        </Link>
      </Button>
    );
  }
  if (q.isPending) {
    return (
      <Button variant="outline" size={size} disabled>
        <Spinner /> Finding trace
      </Button>
    );
  }
  if (q.isError) {
    return (
      <Tooltip content={isUnavailable(q.error) ? 'Tracing is not enabled on this server.' : "Couldn't search traces."}>
        <Button variant="outline" size={size} aria-disabled className="text-muted-foreground" onClick={(e) => e.preventDefault()}>
          <ChartGantt /> No trace
        </Button>
      </Tooltip>
    );
  }
  const traces = q.data ?? [];
  if (!traces.length) {
    return (
      <Tooltip content="No trace mentions this record. Traces are kept in memory and may have been dropped.">
        <Button variant="outline" size={size} asChild>
          <Link to={tracesFor(kind, id)}>
            <ChartGantt /> Search traces
          </Link>
        </Button>
      </Tooltip>
    );
  }
  const newest = traces[0]!;
  return (
    <Button variant="outline" size={size} asChild>
      <Link to={traces.length === 1 ? traceLink(newest.trace_id) : tracesFor(kind, id)}>
        <ChartGantt /> {traces.length === 1 ? 'Open trace' : `${traces.length} traces`}
      </Link>
    </Button>
  );
}

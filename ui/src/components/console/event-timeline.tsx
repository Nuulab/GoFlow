// A record's execution events, oldest first, as a vertical timeline.
import { StatusIcon } from '@/components/console/status';
import { MonoBlock, RelTime } from '@/components/console/primitives';
import { cn } from '@/lib/cn';
import { duration } from '@/lib/format';
import type { EventRecord } from '@/types/api';

function toneFor(type: string, error?: string) {
  if (error || /fail|dead|error/i.test(type)) return { glyph: 'x' as const, tone: 'danger' as const };
  if (/retr/i.test(type)) return { glyph: 'back' as const, tone: 'warn' as const };
  if (/complet|succe|done|finish/i.test(type)) return { glyph: 'check' as const, tone: 'success' as const };
  if (/start|run|lease|process/i.test(type)) return { glyph: 'pie-2' as const, tone: 'info' as const };
  if (/pause|signal|wait/i.test(type)) return { glyph: 'pause' as const, tone: 'warn' as const };
  return { glyph: 'ring' as const, tone: 'neutral' as const };
}

export function EventTimeline({ events }: { events: EventRecord[] }) {
  const ordered = [...events].sort((a, b) => Date.parse(a.timestamp) - Date.parse(b.timestamp));
  if (!ordered.length) return <p className="text-sm text-muted-foreground">No events recorded for this record.</p>;
  return (
    <ol className="relative flex flex-col">
      {ordered.map((e, i) => {
        const t = toneFor(e.type, e.error);
        return (
          <li key={e.id ?? i} className="relative flex gap-3 pb-4 last:pb-0">
            {i < ordered.length - 1 ? <span aria-hidden className="absolute top-5 bottom-0 left-[6.5px] w-px bg-border" /> : null}
            <StatusIcon glyph={t.glyph} tone={t.tone} className="mt-0.5" />
            <div className="flex min-w-0 flex-1 flex-col gap-1">
              <div className="flex flex-wrap items-baseline gap-x-2">
                <span className={cn('font-mono text-xs font-medium', t.tone === 'danger' && 'text-danger-text')}>{e.type}</span>
                <span className="text-xs text-muted-foreground">
                  <RelTime value={e.timestamp} mode="date" />
                </span>
                {(e as EventRecord & { duration?: number }).duration ? <span className="text-xs text-muted-foreground tabular-nums">{duration(((e as EventRecord & { duration?: number }).duration ?? 0) / 1e6)}</span> : null}
                {e.worker_id ? <span className="font-mono text-2xs text-muted-foreground">{e.worker_id}</span> : null}
              </div>
              {e.error ? <p className="text-sm text-danger-text">{e.error}</p> : null}
              {e.data && Object.keys(e.data).length ? <MonoBlock value={e.data} json label={`${e.type} data`} maxHeight="max-h-40" /> : null}
            </div>
          </li>
        );
      })}
    </ol>
  );
}

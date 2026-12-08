'use client';

import { useEffect, useMemo, useState } from 'react';
import { AlertTriangle, CalendarClock, CircleCheck, CircleX } from 'lucide-react';
import { describe, nextRuns, parseCron, quirks } from '@/lib/playground/cron';
import { cn } from '@/lib/cn';
import { CodePanel, Field, PlaygroundFrame, TextInput } from './primitives';

const PRESETS = [
  { label: 'Every 5 min', value: '*/5 * * * *' },
  { label: 'Weekdays 09:30', value: '30 9 * * 1-5' },
  { label: '@hourly', value: '@hourly' },
  { label: '@daily', value: '@daily' },
  { label: '@every 15m', value: '@every 15m' },
  { label: '@every 90m', value: '@every 90m' },
  { label: '1st Monday?', value: '0 9 1-7 * 1' },
];

const FIELD_NAMES = ['minute', 'hour', 'day', 'month', 'weekday'];

export function CronPlayground() {
  const [input, setInput] = useState('30 9 * * 1-5');
  const [now, setNow] = useState<Date | null>(null);

  // Render "next runs" only on the client to avoid hydration mismatches.
  useEffect(() => {
    setNow(new Date());
    const id = setInterval(() => setNow(new Date()), 30_000);
    return () => clearInterval(id);
  }, []);

  const parsed = useMemo(() => parseCron(input), [input]);
  const runs = useMemo(() => (parsed.ok && now ? nextRuns(parsed.expr, now, 6) : []), [parsed, now]);
  const notes = parsed.ok ? quirks(input, parsed.expr) : [];
  const fields = !input.startsWith('@') ? input.trim().split(/\s+/) : [];

  const fmt = new Intl.DateTimeFormat(undefined, {
    weekday: 'short',
    month: 'short',
    day: 'numeric',
    hour: '2-digit',
    minute: '2-digit',
  });

  return (
    <PlaygroundFrame
      title="Cron Expression Lab"
      description="Runs GoFlow's own parser rules (pkg/workflow/cron.go) in your browser, quirks included."
    >
      <div className="grid @4xl:grid-cols-[1fr_minmax(0,22rem)]">
        <div className="flex min-w-0 flex-col gap-4 border-b p-4 @4xl:border-r @4xl:border-b-0">
          <Field label="Expression">
            <TextInput
              value={input}
              onChange={(e) => setInput(e.target.value)}
              spellCheck={false}
              className="py-2 font-mono text-base"
              aria-invalid={!parsed.ok}
            />
          </Field>

          {fields.length === 5 && (
            <div className="grid grid-cols-5 gap-1.5 text-center">
              {fields.map((f, i) => (
                <div key={i} className="rounded-lg border bg-fd-background px-1 py-1.5">
                  <div className="truncate font-mono text-sm">{f}</div>
                  <div className="text-[10px] uppercase tracking-wider text-fd-muted-foreground">{FIELD_NAMES[i]}</div>
                </div>
              ))}
            </div>
          )}

          <div className="flex flex-wrap gap-1.5">
            {PRESETS.map((p) => (
              <button
                key={p.value}
                type="button"
                onClick={() => setInput(p.value)}
                className={cn(
                  'rounded-full border px-2.5 py-0.5 font-mono text-[11px] transition',
                  input === p.value ? 'border-fd-primary bg-fd-primary/10 text-fd-primary' : 'hover:bg-fd-accent',
                )}
              >
                {p.label}
              </button>
            ))}
          </div>

          <div
            className={cn(
              'flex items-start gap-2 rounded-xl border p-3 text-sm',
              parsed.ok ? 'border-fd-success/30 bg-fd-success/5' : 'border-fd-error/30 bg-fd-error/5',
            )}
            role="status"
          >
            {parsed.ok ? (
              <CircleCheck className="mt-0.5 size-4 shrink-0 text-fd-success" />
            ) : (
              <CircleX className="mt-0.5 size-4 shrink-0 text-fd-error" />
            )}
            <div className="min-w-0">
              {parsed.ok ? (
                <p className="font-medium">{describe(parsed.expr)}</p>
              ) : (
                <>
                  <p className="font-medium text-fd-error">ParseCron returns an error</p>
                  <p className="mt-0.5 font-mono text-xs text-fd-muted-foreground">{parsed.error}</p>
                </>
              )}
            </div>
          </div>

          {notes.map((n) => (
            <div key={n} className="flex items-start gap-2 rounded-xl border border-fd-warning/30 bg-fd-warning/5 p-3 text-xs leading-relaxed">
              <AlertTriangle className="mt-0.5 size-3.5 shrink-0 text-fd-warning" />
              <span>{n}</span>
            </div>
          ))}

          <div className="overflow-hidden rounded-xl border">
            <CodePanel
              tabs={[
                {
                  label: 'Go',
                  lang: 'go',
                  code: `engine := workflow.NewEngine(nil)
engine.Register(reportWorkflow)

cron := workflow.NewCron(engine)
if err := cron.Add("nightly-report", "report", ${JSON.stringify(input)}, map[string]any{
\t"format": "pdf",
}); err != nil {
\tlog.Fatal(err) // ${parsed.ok ? 'expression is valid' : parsed.error}
}
cron.Start(ctx)
defer cron.Stop()`,
                },
              ]}
            />
          </div>
        </div>

        <div className="flex min-w-0 flex-col p-4">
          <p className="mb-3 flex items-center gap-1.5 text-xs font-medium text-fd-muted-foreground">
            <CalendarClock className="size-3.5" /> Next runs (your local time)
          </p>
          {!parsed.ok ? (
            <p className="text-sm text-fd-muted-foreground">Fix the expression to see upcoming runs.</p>
          ) : runs.length === 0 ? (
            <p className="text-sm text-fd-muted-foreground">{now ? 'No match within one year.' : 'Calculating…'}</p>
          ) : (
            <ol className="relative flex flex-col gap-3 border-l pl-4">
              {runs.map((r, i) => (
                <li key={r.toISOString()} className="animate-fade-up relative" style={{ animationDelay: `${i * 40}ms` }}>
                  <span
                    className={cn(
                      'absolute top-1.5 -left-[21px] size-2.5 rounded-full border-2 border-fd-card',
                      i === 0 ? 'bg-flow' : 'bg-fd-muted-foreground/40',
                    )}
                  />
                  <p className="font-mono text-sm">{fmt.format(r)}</p>
                  {i === 0 && now && (
                    <p className="text-[11px] text-fd-muted-foreground">
                      in {formatGap(r.getTime() - now.getTime())}
                    </p>
                  )}
                </li>
              ))}
            </ol>
          )}
        </div>
      </div>
    </PlaygroundFrame>
  );
}

function formatGap(ms: number) {
  const min = Math.round(ms / 60_000);
  if (min < 60) return `${min} min`;
  const h = Math.floor(min / 60);
  if (h < 48) return `${h}h ${min % 60}m`;
  return `${Math.floor(h / 24)} days`;
}

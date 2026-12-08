'use client';

import { useEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import {
  ArrowDown,
  ArrowUp,
  BellRing,
  Bookmark,
  Check,
  Clock,
  Loader2,
  Play,
  Plus,
  RotateCcw,
  Trash2,
  Undo2,
  UserCheck,
  X,
  Zap,
} from 'lucide-react';
import { cn } from '@/lib/cn';
import { parseGoDuration } from '@/lib/playground/cron';
import { Button, CodePanel, Field, Pill, PlaygroundFrame, Switch, TextInput, type CodeTab } from './primitives';
import { sleep } from './sse';

type Kind = 'action' | 'sleep' | 'signal' | 'approval' | 'checkpoint';

interface WfStep {
  id: number;
  kind: Kind;
  name: string;
  // action
  attempts: number;
  backoff: string;
  maxBackoff: string;
  timeout: string;
  compensate: boolean;
  failRate: number;
  // sleep
  duration: string;
  // await
  signal: string;
  approvers: string;
  onTimeout: string;
}

const KIND_META: Record<Kind, { label: string; icon: ReactNode; tint: string }> = {
  action: { label: 'Step', icon: <Zap className="size-3.5" />, tint: 'text-sky-500 bg-sky-500/10' },
  sleep: { label: 'Sleep', icon: <Clock className="size-3.5" />, tint: 'text-amber-500 bg-amber-500/10' },
  signal: { label: 'Await signal', icon: <BellRing className="size-3.5" />, tint: 'text-violet-500 bg-violet-500/10' },
  approval: { label: 'Await approval', icon: <UserCheck className="size-3.5" />, tint: 'text-emerald-500 bg-emerald-500/10' },
  checkpoint: { label: 'Checkpoint', icon: <Bookmark className="size-3.5" />, tint: 'text-fd-muted-foreground bg-fd-muted' },
};

let seq = 0;
function makeStep(kind: Kind, overrides: Partial<WfStep> = {}): WfStep {
  seq += 1;
  const names: Record<Kind, string> = {
    action: `step-${seq}`,
    sleep: 'cool-off',
    signal: 'wait-for-shipment',
    approval: 'manager-approval',
    checkpoint: `checkpoint-${seq}`,
  };
  return {
    id: seq,
    kind,
    name: names[kind],
    attempts: 3,
    backoff: '1s',
    maxBackoff: '30s',
    timeout: '',
    compensate: false,
    failRate: 0.2,
    duration: '5s',
    signal: 'shipment.created',
    approvers: 'ops@acme.dev',
    onTimeout: '',
    ...overrides,
  };
}

const INITIAL: WfStep[] = [
  makeStep('action', { name: 'reserve-inventory', compensate: true, failRate: 0.1 }),
  makeStep('action', { name: 'charge-card', compensate: true, failRate: 0.35, timeout: '30s' }),
  makeStep('checkpoint', { name: 'paid' }),
  makeStep('signal', { timeout: '24h', onTimeout: 'escalate' }),
  makeStep('approval', {}),
  makeStep('action', { name: 'send-receipt', attempts: 5, failRate: 0.2 }),
];

const camel = (s: string) =>
  s
    .replace(/[^a-zA-Z0-9]+(.)?/g, (_, c: string | undefined) => (c ? c.toUpperCase() : ''))
    .replace(/^[A-Z]/, (c) => c.toLowerCase()) || 'handler';

/** Go duration literal: "1h30m" → "time.Hour + 30*time.Minute". */
function goDur(d: string): string {
  try {
    const ms = parseGoDuration(d);
    const units: [number, string][] = [
      [3_600_000, 'time.Hour'],
      [60_000, 'time.Minute'],
      [1000, 'time.Second'],
      [1, 'time.Millisecond'],
    ];
    const parts: string[] = [];
    let rest = ms;
    for (const [size, name] of units) {
      const n = Math.floor(rest / size);
      if (n > 0) {
        parts.push(n === 1 ? name : `${n} * ${name}`);
        rest -= n * size;
      }
    }
    return parts.join(' + ') || '0';
  } catch {
    return `/* invalid duration ${JSON.stringify(d)} */ 0`;
  }
}

function goCode(name: string, steps: WfStep[], continueOnError: boolean): string {
  const chain: string[] = [`workflow.New(${JSON.stringify(name)}).`];
  const handlers: string[] = [];
  for (const s of steps) {
    if (s.kind === 'action') {
      const fn = camel(s.name);
      chain.push(`\tStep(${JSON.stringify(s.name)}, ${fn}).`);
      if (s.attempts > 1) {
        chain.push(
          `\t\tRetry(workflow.NewRetryPolicy().Attempts(${s.attempts}).Exponential(${goDur(s.backoff)}, ${goDur(s.maxBackoff)})).`,
        );
      }
      if (s.timeout) chain.push(`\t\tTimeout(${goDur(s.timeout)}).`);
      if (s.compensate) chain.push(`\t\tCompensate(undo${fn[0].toUpperCase()}${fn.slice(1)}).`);
      chain.push('\t\tThen().');
      handlers.push(
        `func ${fn}(ctx context.Context, s *workflow.State) (any, error) {\n\t// s.Input, s.Data and s.StepResults are available here.\n\treturn map[string]any{"ok": true}, nil\n}`,
      );
      if (s.compensate) {
        handlers.push(
          `func undo${fn[0].toUpperCase()}${fn.slice(1)}(ctx context.Context, s *workflow.State) error {\n\t// Runs in reverse order if a later step fails.\n\treturn nil\n}`,
        );
      }
    } else if (s.kind === 'sleep') {
      chain.push(`\tSleep(${JSON.stringify(s.name)}, ${goDur(s.duration)}).`);
    } else if (s.kind === 'checkpoint') {
      chain.push(`\tCheckpoint(${JSON.stringify(s.name)}).`);
    } else {
      chain.push(
        s.kind === 'signal'
          ? `\tAwaitSignal(${JSON.stringify(s.name)}, ${JSON.stringify(s.signal)}).`
          : `\tAwaitApproval(${JSON.stringify(s.name)}, []string{${s.approvers
              .split(',')
              .map((a) => JSON.stringify(a.trim()))
              .filter((a) => a !== '""')
              .join(', ')}}).`,
      );
      if (s.timeout) chain.push(`\t\tTimeout(${goDur(s.timeout)}).`);
      if (s.onTimeout) chain.push(`\t\tOnTimeout(${JSON.stringify(s.onTimeout)}).`);
      chain.push('\t\tThen().');
    }
  }
  if (continueOnError) {
    chain.push(
      '\tOnError(func(ctx context.Context, s *workflow.State, err error) error {\n\t\tlog.Printf("step failed, continuing: %v", err)\n\t\treturn nil // nil = handled, keep going\n\t}).',
    );
  }
  chain.push('\tBuild()');

  const signal = steps.find((s) => s.kind === 'signal');
  const approval = steps.find((s) => s.kind === 'approval');
  const usesTime = chain.some((l) => l.includes('time.'));
  return `package main

import (
\t"context"
\t"log"${usesTime ? '\n\t"time"' : ''}

\t"github.com/nuulab/goflow/pkg/workflow"
)

var ${camel(name)} = ${chain.join('\n')}

func main() {
\tctx := context.Background()
\tengine := workflow.NewEngine(nil) // pass workflow.NewPersistence(redisClient) for durability
\tengine.Register(${camel(name)})

\trunID, err := engine.Start(ctx, ${JSON.stringify(name)}, map[string]any{"order_id": "ord_42"})
\tif err != nil {
\t\tlog.Fatal(err)
\t}
\tlog.Printf("started run %s", runID)
${signal ? `\n\t// Elsewhere (webhook handler, queue consumer, …): deliver to this run only.\n\t// Signals sent before the step starts waiting are buffered.\n\tif err := engine.SendSignalTo(ctx, runID, ${JSON.stringify(signal.signal)}, map[string]any{"tracking": "1Z999"}); err != nil {\n\t\tlog.Fatal(err)\n\t}\n` : ''}${
    approval ? `\tif err := engine.Approve(ctx, runID, ${JSON.stringify(approval.approvers.split(',')[0]?.trim() ?? '')}); err != nil {\n\t\tlog.Fatal(err)\n\t}\n` : ''
  }}

${handlers.join('\n\n')}`;
}

function sdkCode(name: string, steps: WfStep[]): string {
  const signal = steps.find((s) => s.kind === 'signal');
  return `import { GoFlowClient } from '@nuulab/goflow';

const client = new GoFlowClient({ baseUrl: 'http://localhost:8080' });

const run = await client.workflow(${JSON.stringify(name)}).start({ order_id: 'ord_42' });

// Watch step results as they stream in (SSE).
for await (const part of client.workflow(run.id).stream()) {
  console.log(part);
}
${signal ? `\n// Deliver the signal the run is waiting on.\nawait client.workflow(run.id).signal(${JSON.stringify(signal.signal)}, { tracking: '1Z999' });` : ''}`;
}

/* ───────────────────────── Simulation ───────────────────────── */

type StepStatus = 'pending' | 'running' | 'retrying' | 'waiting' | 'done' | 'failed' | 'compensated' | 'skipped';
interface LogLine {
  t: number;
  text: string;
  tone?: 'success' | 'error' | 'info' | 'warning';
}
type WaitDecision = 'resolve' | 'reject' | 'timeout';

export function WorkflowBuilder() {
  const [name, setName] = useState('order-fulfillment');
  const [steps, setSteps] = useState<WfStep[]>(INITIAL);
  const [selected, setSelected] = useState<number>(INITIAL[1].id);
  const [continueOnError, setContinueOnError] = useState(false);
  const [status, setStatus] = useState<Record<number, StepStatus>>({});
  const [log, setLog] = useState<LogLine[]>([]);
  const [running, setRunning] = useState(false);
  const [waiting, setWaiting] = useState<WfStep | null>(null);
  const decide = useRef<((d: WaitDecision) => void) | null>(null);
  const cancelled = useRef(false);

  useEffect(
    () => () => {
      cancelled.current = true;
      decide.current?.('timeout');
    },
    [],
  );

  const current = steps.find((s) => s.id === selected);
  const update = (id: number, patch: Partial<WfStep>) => setSteps((ss) => ss.map((s) => (s.id === id ? { ...s, ...patch } : s)));
  const move = (id: number, dir: -1 | 1) =>
    setSteps((ss) => {
      const i = ss.findIndex((s) => s.id === id);
      const j = i + dir;
      if (j < 0 || j >= ss.length) return ss;
      const next = [...ss];
      [next[i], next[j]] = [next[j], next[i]];
      return next;
    });

  const tabs = useMemo<CodeTab[]>(
    () => [
      { label: 'workflow.go', lang: 'go', code: goCode(name, steps, continueOnError) },
      { label: 'TypeScript', lang: 'ts', code: sdkCode(name, steps) },
    ],
    [name, steps, continueOnError],
  );

  async function simulate() {
    cancelled.current = false;
    setRunning(true);
    setStatus({});
    setLog([]);
    let clock = 0;
    const say = (text: string, tone?: LogLine['tone']) => setLog((l) => [...l, { t: clock, text, tone }]);
    const mark = (id: number, s: StepStatus) => setStatus((m) => ({ ...m, [id]: s }));
    const pause = (ms = 380) => sleep(ms);
    const compensations: WfStep[] = [];
    let failed = false;

    say(`engine.Start("${name}") → run started`, 'info');
    for (const step of steps) {
      if (cancelled.current) return;
      mark(step.id, 'running');
      await pause();
      let error: string | null = null;

      if (step.kind === 'action') {
        const budget = step.timeout ? safeMs(step.timeout) : Infinity;
        let delay = safeMs(step.backoff);
        let spent = 0;
        let ok = false;
        for (let attempt = 1; attempt <= Math.max(1, step.attempts); attempt++) {
          const took = 150 + Math.round(Math.random() * 400);
          spent += took;
          clock += took;
          if (spent > budget) {
            error = 'context deadline exceeded';
            break;
          }
          if (Math.random() >= step.failRate) {
            ok = true;
            say(`${step.name}: attempt ${attempt} succeeded`, 'success');
            break;
          }
          say(`${step.name}: attempt ${attempt} failed (simulated error)`, 'warning');
          if (attempt < step.attempts) {
            mark(step.id, 'retrying');
            say(`  retrying in ${fmt(delay)}`);
            spent += delay;
            clock += delay;
            delay = Math.min(delay * 2, safeMs(step.maxBackoff));
            await pause(260);
          } else {
            error = `max retries exceeded`;
          }
        }
        if (ok && step.compensate) compensations.push(step);
        if (!ok && !error) error = 'failed';
      } else if (step.kind === 'sleep') {
        say(`${step.name}: sleeping ${step.duration}`);
        clock += safeMs(step.duration);
        await pause(500);
      } else if (step.kind === 'checkpoint') {
        say(`${step.name}: state saved (resume point)`, 'info');
      } else {
        mark(step.id, 'waiting');
        say(
          step.kind === 'signal'
            ? `${step.name}: waiting for signal "${step.signal}"${step.timeout ? ` (timeout ${step.timeout})` : ''}`
            : `${step.name}: awaiting approval from ${step.approvers}${step.timeout ? ` (timeout ${step.timeout})` : ''}`,
          'info',
        );
        setWaiting(step);
        const decision = await new Promise<WaitDecision>((resolve) => (decide.current = resolve));
        setWaiting(null);
        decide.current = null;
        if (cancelled.current) return;
        if (decision === 'resolve') {
          clock += 60_000;
          say(step.kind === 'signal' ? `signal "${step.signal}" received` : 'approved', 'success');
        } else if (decision === 'reject') {
          error = 'approval rejected (FatalError, never retried)';
        } else {
          clock += step.timeout ? safeMs(step.timeout) : 0;
          error = `context deadline exceeded${step.onTimeout ? `; Data["_timeout_action"] = "${step.onTimeout}"` : ''}`;
        }
      }

      if (error) {
        mark(step.id, 'failed');
        say(`step '${step.name}' failed: ${error}`, 'error');
        if (continueOnError) {
          say('OnError handled it, continuing', 'warning');
          continue;
        }
        failed = true;
        break;
      }
      mark(step.id, 'done');
    }

    if (failed) {
      for (const s of steps) setStatus((m) => (m[s.id] ? m : { ...m, [s.id]: 'skipped' }));
      for (const c of [...compensations].reverse()) {
        await pause(300);
        mark(c.id, 'compensated');
        say(`compensation '${c.name}' ran`, 'warning');
      }
      say('run failed', 'error');
    } else {
      say(`run completed in ${fmt(clock)} (simulated)`, 'success');
    }
    setRunning(false);
  }

  return (
    <PlaygroundFrame
      title="Workflow Builder"
      description="Compose steps, then simulate a run with retries, timeouts, signals, approvals and compensation."
      actions={
        running ? (
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              cancelled.current = true;
              decide.current?.('timeout');
              setRunning(false);
              setWaiting(null);
            }}
          >
            <X className="size-3.5" /> Cancel
          </Button>
        ) : (
          <Button size="sm" onClick={() => void simulate()} disabled={steps.length === 0}>
            <Play className="size-3.5" /> Simulate run
          </Button>
        )
      }
    >
      <div className="grid @5xl:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]">
        {/* Pipeline */}
        <div className="flex min-w-0 flex-col gap-3 border-b p-4 @5xl:border-r @5xl:border-b-0">
          <Field label="Workflow name">
            <TextInput value={name} onChange={(e) => setName(e.target.value)} spellCheck={false} disabled={running} />
          </Field>
          <ol className="flex flex-col">
            {steps.map((s, i) => {
              const st = status[s.id] ?? 'pending';
              return (
                <li key={s.id} className="flex flex-col items-stretch">
                  {i > 0 && <span aria-hidden className="mx-auto h-3 w-px bg-fd-border" />}
                  <div
                    role="button"
                    tabIndex={0}
                    onClick={() => setSelected(s.id)}
                    onKeyDown={(e) => (e.key === 'Enter' || e.key === ' ') && setSelected(s.id)}
                    className={cn(
                      'group flex cursor-pointer items-center gap-2 rounded-xl border bg-fd-background px-2.5 py-2 transition',
                      s.id === selected && 'border-fd-primary/60 ring-2 ring-fd-primary/15',
                      st === 'running' && 'border-sky-500/60',
                      st === 'waiting' && 'border-violet-500/60',
                      st === 'done' && 'border-fd-success/50',
                      st === 'failed' && 'border-fd-error/60',
                      st === 'compensated' && 'border-fd-warning/60',
                      st === 'skipped' && 'opacity-45',
                    )}
                  >
                    <span className={cn('grid size-7 shrink-0 place-items-center rounded-lg', KIND_META[s.kind].tint)}>
                      {KIND_META[s.kind].icon}
                    </span>
                    <span className="min-w-0 flex-1">
                      <span className="block truncate font-mono text-[13px]">{s.name}</span>
                      <span className="block truncate text-[11px] text-fd-muted-foreground">{summary(s)}</span>
                    </span>
                    <StatusIcon status={st} />
                    {!running && (
                      <span className="flex opacity-0 transition group-focus-within:opacity-100 group-hover:opacity-100">
                        <IconBtn label="Move up" onClick={() => move(s.id, -1)}>
                          <ArrowUp className="size-3" />
                        </IconBtn>
                        <IconBtn label="Move down" onClick={() => move(s.id, 1)}>
                          <ArrowDown className="size-3" />
                        </IconBtn>
                        <IconBtn label="Delete step" onClick={() => setSteps((ss) => ss.filter((x) => x.id !== s.id))}>
                          <Trash2 className="size-3" />
                        </IconBtn>
                      </span>
                    )}
                  </div>
                </li>
              );
            })}
          </ol>
          {!running && (
            <div className="flex flex-wrap gap-1.5">
              {(Object.keys(KIND_META) as Kind[]).map((k) => (
                <button
                  key={k}
                  type="button"
                  onClick={() => {
                    const step = makeStep(k);
                    setSteps((ss) => [...ss, step]);
                    setSelected(step.id);
                  }}
                  className="inline-flex items-center gap-1 rounded-full border px-2 py-0.5 text-[11px] transition hover:bg-fd-accent"
                >
                  <Plus className="size-3" /> {KIND_META[k].label}
                </button>
              ))}
            </div>
          )}
          <Switch
            checked={continueOnError}
            onChange={setContinueOnError}
            label="OnError: continue"
            description="Handle step errors instead of failing the run"
          />
        </div>

        {/* Inspector + output */}
        <div className="flex min-w-0 flex-col">
          {waiting && (
            <div className="flex flex-wrap items-center gap-2 border-b bg-violet-500/5 px-4 py-3">
              <span className="text-sm">
                <b className="font-mono">{waiting.name}</b> is waiting:
              </span>
              <Button size="sm" onClick={() => decide.current?.('resolve')}>
                {waiting.kind === 'signal' ? `Send "${waiting.signal}"` : 'Approve'}
              </Button>
              {waiting.kind === 'approval' && (
                <Button size="sm" variant="outline" onClick={() => decide.current?.('reject')}>
                  Reject
                </Button>
              )}
              <Button size="sm" variant="ghost" onClick={() => decide.current?.('timeout')}>
                Let it time out
              </Button>
            </div>
          )}

          {current && !running && <Inspector step={current} onChange={(patch) => update(current.id, patch)} />}

          {log.length > 0 && (
            <div className="border-b">
              <div className="flex items-center justify-between px-4 pt-3">
                <p className="text-xs font-medium text-fd-muted-foreground">Run timeline</p>
                {!running && (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => {
                      setLog([]);
                      setStatus({});
                    }}
                  >
                    <RotateCcw className="size-3" /> Clear
                  </Button>
                )}
              </div>
              <ol className="max-h-56 overflow-y-auto px-4 py-2 font-mono text-[12px] leading-relaxed">
                {log.map((l, i) => (
                  <li key={i} className="animate-fade-up flex gap-3">
                    <span className="w-14 shrink-0 text-right text-fd-muted-foreground/70 tabular-nums">+{fmt(l.t)}</span>
                    <span
                      className={cn(
                        l.tone === 'success' && 'text-fd-success',
                        l.tone === 'error' && 'text-fd-error',
                        l.tone === 'warning' && 'text-fd-warning',
                        l.tone === 'info' && 'text-fd-info',
                      )}
                    >
                      {l.text}
                    </span>
                  </li>
                ))}
              </ol>
            </div>
          )}

          <CodePanel tabs={tabs} className="flex-1" />
        </div>
      </div>
    </PlaygroundFrame>
  );
}

function Inspector({ step, onChange }: { step: WfStep; onChange: (patch: Partial<WfStep>) => void }) {
  const durHint = (v: string) => {
    if (!v) return undefined;
    try {
      parseGoDuration(v);
      return undefined;
    } catch {
      return <span className="text-fd-error">Go duration like 500ms, 30s, 1h30m</span>;
    }
  };
  return (
    <div className="grid gap-3 border-b p-4 @xl:grid-cols-2">
      <Field label={`${KIND_META[step.kind].label} name`}>
        <TextInput value={step.name} onChange={(e) => onChange({ name: e.target.value })} spellCheck={false} />
      </Field>
      {step.kind === 'action' && (
        <>
          <Field label={`Simulated failure rate: ${Math.round(step.failRate * 100)}%`}>
            <input
              type="range"
              min={0}
              max={1}
              step={0.05}
              value={step.failRate}
              onChange={(e) => onChange({ failRate: Number(e.target.value) })}
              className="mt-2 accent-fd-primary"
            />
          </Field>
          <Field label="Attempts (1 = no retry policy)">
            <TextInput
              type="number"
              min={1}
              max={10}
              value={step.attempts}
              onChange={(e) => onChange({ attempts: Math.max(1, Number(e.target.value) || 1) })}
            />
          </Field>
          <Field label="Timeout (whole step, all attempts)" hint={durHint(step.timeout)}>
            <TextInput value={step.timeout} onChange={(e) => onChange({ timeout: e.target.value })} placeholder="none" />
          </Field>
          <Field label="Initial backoff" hint={durHint(step.backoff)}>
            <TextInput value={step.backoff} onChange={(e) => onChange({ backoff: e.target.value })} />
          </Field>
          <Field label="Max backoff" hint={durHint(step.maxBackoff)}>
            <TextInput value={step.maxBackoff} onChange={(e) => onChange({ maxBackoff: e.target.value })} />
          </Field>
          <div className="@xl:col-span-2">
            <Switch
              checked={step.compensate}
              onChange={(compensate) => onChange({ compensate })}
              label={
                <span className="inline-flex items-center gap-1">
                  <Undo2 className="size-3.5" /> Compensate on later failure (saga)
                </span>
              }
            />
          </div>
        </>
      )}
      {step.kind === 'sleep' && (
        <Field label="Duration" hint={durHint(step.duration)}>
          <TextInput value={step.duration} onChange={(e) => onChange({ duration: e.target.value })} />
        </Field>
      )}
      {(step.kind === 'signal' || step.kind === 'approval') && (
        <>
          {step.kind === 'signal' ? (
            <Field label="Signal name">
              <TextInput value={step.signal} onChange={(e) => onChange({ signal: e.target.value })} spellCheck={false} />
            </Field>
          ) : (
            <Field label="Approvers (comma separated)">
              <TextInput value={step.approvers} onChange={(e) => onChange({ approvers: e.target.value })} />
            </Field>
          )}
          <Field label="Timeout" hint={durHint(step.timeout)}>
            <TextInput value={step.timeout} onChange={(e) => onChange({ timeout: e.target.value })} placeholder="wait forever" />
          </Field>
          <Field label="OnTimeout action (stored in state)">
            <TextInput value={step.onTimeout} onChange={(e) => onChange({ onTimeout: e.target.value })} placeholder="e.g. escalate" />
          </Field>
        </>
      )}
      {step.kind === 'checkpoint' && (
        <p className="self-end text-xs text-fd-muted-foreground">
          Named resume point for <code className="font-mono">engine.ResumeFromCheckpoint</code>.
        </p>
      )}
    </div>
  );
}

function summary(s: WfStep) {
  switch (s.kind) {
    case 'action':
      return [s.attempts > 1 && `${s.attempts} attempts`, s.timeout && `timeout ${s.timeout}`, s.compensate && 'compensates']
        .filter(Boolean)
        .join(' · ') || 'single attempt';
    case 'sleep':
      return `sleep ${s.duration}`;
    case 'signal':
      return `signal "${s.signal}"${s.timeout ? ` · ${s.timeout}` : ''}`;
    case 'approval':
      return `${s.approvers}${s.timeout ? ` · ${s.timeout}` : ''}`;
    default:
      return 'persist state';
  }
}

function StatusIcon({ status }: { status: StepStatus }) {
  switch (status) {
    case 'running':
      return <Loader2 className="size-3.5 animate-spin text-sky-500" />;
    case 'retrying':
      return <Pill tone="warning">retry</Pill>;
    case 'waiting':
      return <Pill tone="info">waiting</Pill>;
    case 'done':
      return <Check className="size-3.5 text-fd-success" />;
    case 'failed':
      return <X className="size-3.5 text-fd-error" />;
    case 'compensated':
      return <Undo2 className="size-3.5 text-fd-warning" />;
    default:
      return null;
  }
}

function IconBtn({ label, onClick, children }: { label: string; onClick: () => void; children: ReactNode }) {
  return (
    <button
      type="button"
      aria-label={label}
      onClick={(e) => {
        e.stopPropagation();
        onClick();
      }}
      className="grid size-6 place-items-center rounded-md text-fd-muted-foreground hover:bg-fd-accent hover:text-fd-foreground"
    >
      {children}
    </button>
  );
}

function safeMs(d: string) {
  try {
    return parseGoDuration(d);
  } catch {
    return 0;
  }
}

function fmt(ms: number) {
  if (ms < 1000) return `${Math.round(ms)}ms`;
  if (ms < 60_000) return `${(ms / 1000).toFixed(1)}s`;
  if (ms < 3_600_000) return `${Math.round(ms / 60_000)}m`;
  return `${(ms / 3_600_000).toFixed(1)}h`;
}

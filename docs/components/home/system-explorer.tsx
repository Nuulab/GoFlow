'use client';

import Link from 'next/link';
import { useCallback, useEffect, useRef, useState, type KeyboardEvent } from 'react';
import { ArrowRight, ChevronRight, Move3d } from 'lucide-react';
import { cn } from '@/lib/cn';
import {
  FACTORY_DELIVERIES,
  FACTORY_EXECS,
  getFactoryBlurb,
  getFactoryNodes,
  MODES,
  MODE_BY_ID,
  type FactoryDeliveryId,
  type FactoryExecId,
  type ModeId,
  type NodeInfo,
} from '@/components/three/flow-data';
import { hasWebGL, prefersReducedMotion } from '@/components/three/stage';
import type { FlowEvent, FlowScene, FlowStatus } from '@/components/three/flow-scene';

type Engine = 'pending' | '3d' | '2d';

interface LogLine extends FlowEvent {
  key: number;
}

const toneClass: Record<FlowEvent['tone'], string> = {
  info: 'text-sky-600 dark:text-sky-400',
  ok: 'text-emerald-600 dark:text-emerald-400',
  warn: 'text-amber-600 dark:text-amber-400',
  err: 'text-rose-600 dark:text-rose-400',
  muted: 'text-fd-muted-foreground',
};

/**
 * "See it flow": tabs over a three.js model of queues, workflows, the MCP
 * tool hub and tracing. Every control is a real button; the canvas is
 * decorative and mirrored by the parts list and the event log.
 */
export function SystemExplorer() {
  const sectionRef = useRef<HTMLElement>(null);
  const stageRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const labelsRef = useRef<HTMLDivElement>(null);
  const tipRef = useRef<HTMLDivElement>(null);
  const sceneRef = useRef<FlowScene | null>(null);
  const tabRefs = useRef<(HTMLButtonElement | null)[]>([]);
  const logKey = useRef(0);

  const [engine, setEngine] = useState<Engine>('pending');
  const [mode, setMode] = useState<ModeId>('queue');
  const [factoryExec, setFactoryExec] = useState<FactoryExecId>('pipeline');
  const [factoryDelivery, setFactoryDelivery] = useState<FactoryDeliveryId>('tiered');
  const [hover, setHover] = useState<string | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const [log, setLog] = useState<LogLine[]>([]);
  const [announce, setAnnounce] = useState('');
  const [status, setStatus] = useState<FlowStatus | null>(null);

  const info = MODE_BY_ID[mode];
  const activeNodes = mode === 'factory' ? getFactoryNodes(factoryExec, factoryDelivery) : info.nodes;
  const activeBlurb = mode === 'factory' ? getFactoryBlurb(factoryExec, factoryDelivery) : info.blurb;
  const nodeById = (id: string | null) => (id ? activeNodes.find((n) => n.id === id) : undefined);

  const pushLog = useCallback((e: FlowEvent) => {
    setLog((l) => [{ ...e, key: ++logKey.current }, ...l].slice(0, 7));
    if (!e.ambient) setAnnounce(e.text);
  }, []);

  // Load the 3D scene when the section comes near the viewport.
  useEffect(() => {
    const section = sectionRef.current;
    if (!section) return;
    if (prefersReducedMotion() || !hasWebGL()) {
      setEngine('2d');
      return;
    }
    let disposed = false;
    const io = new IntersectionObserver(
      (entries) => {
        if (!entries.some((e) => e.isIntersecting)) return;
        io.disconnect();
        void import('@/components/three/flow-scene')
          .then(({ createFlowScene }) => {
            const canvas = canvasRef.current;
            const stage = stageRef.current;
            const labels = labelsRef.current;
            if (disposed || !canvas || !stage || !labels) return;
            sceneRef.current = createFlowScene({
              canvas,
              container: stage,
              labels,
              onHover: (id, x, y) => {
                setHover(id);
                const tip = tipRef.current;
                if (tip) tip.style.transform = `translate3d(${Math.round(x + 14)}px, ${Math.round(y + 14)}px, 0)`;
              },
              onSelect: (id) => setSelected(id),
              onEvent: pushLog,
              onStatus: setStatus,
            });
            setEngine('3d');
          })
          .catch(() => setEngine('2d'));
      },
      { rootMargin: '400px' },
    );
    io.observe(section);
    return () => {
      disposed = true;
      io.disconnect();
      sceneRef.current?.dispose();
      sceneRef.current = null;
    };
  }, [pushLog]);

  useEffect(() => {
    setSelected(null);
    setHover(null);
    setStatus(null);
    setLog([]);
    sceneRef.current?.setFactoryConfig(factoryExec, factoryDelivery);
    sceneRef.current?.setMode(mode);
  }, [mode, engine]);

  useEffect(() => {
    if (mode !== 'factory') return;
    setSelected(null);
    setLog([]);
    sceneRef.current?.setFactoryConfig(factoryExec, factoryDelivery);
  }, [factoryExec, factoryDelivery, mode]);

  useEffect(() => {
    sceneRef.current?.highlight(hover ?? selected);
  }, [hover, selected]);

  const runAction = (id: string) => {
    if (sceneRef.current) {
      sceneRef.current.action(id);
      return;
    }
    if (mode === 'factory' && id === 'run') {
      const e = FACTORY_EXECS.find((x) => x.id === factoryExec)!;
      const d = FACTORY_DELIVERIES.find((x) => x.id === factoryDelivery)!;
      [
        `mission started · ${e.label} × ${d.label}`,
        e.short,
        'QA gate passed · Ed25519 receipt signed at head_sha',
        d.short,
      ].forEach((text, i) => pushLog({ text, tone: i === 3 ? 'ok' : 'info', ambient: false }));
      return;
    }
    const a = info.actions.find((x) => x.id === id);
    a?.fallback.forEach((text, i) => pushLog({ text, tone: i === a.fallback.length - 1 ? 'ok' : 'info', ambient: false }));
  };

  const onTabKey = (e: KeyboardEvent<HTMLButtonElement>, i: number) => {
    const dir = e.key === 'ArrowRight' ? 1 : e.key === 'ArrowLeft' ? -1 : 0;
    if (!dir && e.key !== 'Home' && e.key !== 'End') return;
    e.preventDefault();
    const next = e.key === 'Home' ? 0 : e.key === 'End' ? MODES.length - 1 : (i + dir + MODES.length) % MODES.length;
    setMode(MODES[next]!.id);
    tabRefs.current[next]?.focus();
  };

  const awaiting =
    (mode === 'workflow' && status?.mode === 'workflow' && status.awaiting) ||
    (mode === 'factory' && status?.mode === 'factory' && status.awaiting);
  const actions = info.actions.filter((a) =>
    (mode === 'workflow' || mode === 'factory') && (a.id === 'approve' || a.id === 'reject')
      ? awaiting || engine === '2d'
      : true,
  );
  const detail = nodeById(selected) ?? nodeById(hover);
  const hoverInfo = nodeById(hover);

  return (
    <section ref={sectionRef} id="flow" aria-labelledby="flow-title" className="relative border-t px-6 py-24 sm:py-28">
      <div className="mx-auto max-w-3xl text-center">
        <p className="text-flow font-mono text-xs font-medium tracking-wider uppercase">See it flow</p>
        <h2 id="flow-title" className="mt-3 text-3xl font-semibold tracking-[-0.03em] text-balance sm:text-5xl">
          Poke the system. Watch it work.
        </h2>
        <p className="mx-auto mt-4 max-w-2xl leading-relaxed text-pretty text-fd-muted-foreground">
          A small, honest model of GoFlow&apos;s moving parts. Send jobs, run a workflow, call tools through the MCP
          gateway, replay a trace or test GoFlow Factory across its execution and delivery modes. Every block links to
          the docs that explain it.
        </p>
      </div>

      <div className="mt-10 flex justify-center">
        <div role="tablist" aria-label="Part of the system" className="inline-flex max-w-full gap-1 overflow-x-auto rounded-full border bg-fd-card/70 p-1 backdrop-blur">
          {MODES.map((m, i) => (
            <button
              key={m.id}
              ref={(el) => {
                tabRefs.current[i] = el;
              }}
              type="button"
              role="tab"
              id={`flow-tab-${m.id}`}
              aria-selected={mode === m.id}
              aria-controls="flow-panel"
              tabIndex={mode === m.id ? 0 : -1}
              onClick={() => setMode(m.id)}
              onKeyDown={(e) => onTabKey(e, i)}
              className={cn(
                'shrink-0 rounded-full px-3 py-1.5 text-[13px] font-medium transition-colors sm:px-4 sm:text-sm',
                mode === m.id ? 'bg-fd-foreground text-fd-background' : 'text-fd-muted-foreground hover:text-fd-foreground',
              )}
            >
              {m.tab}
            </button>
          ))}
        </div>
      </div>

      {mode === 'factory' && (
        <div className="mx-auto mt-4 flex max-w-4xl flex-col items-center gap-2 sm:gap-2.5">
          <div className="flex flex-wrap items-center justify-center gap-1.5" role="group" aria-label="Factory execution model">
            <span className="mr-1 font-mono text-[11px] font-medium tracking-wider text-fd-muted-foreground uppercase">
              Execution
            </span>
            {FACTORY_EXECS.map((opt) => (
              <button
                key={opt.id}
                type="button"
                aria-pressed={factoryExec === opt.id}
                title={opt.short}
                onClick={() => setFactoryExec(opt.id)}
                className={cn(
                  'rounded-full border px-2.5 py-1 text-xs font-medium transition-colors',
                  factoryExec === opt.id
                    ? 'border-fd-primary/60 bg-fd-primary/12 text-fd-foreground'
                    : 'bg-fd-card/60 text-fd-muted-foreground hover:border-fd-primary/40 hover:text-fd-foreground',
                )}
              >
                {opt.label}
              </button>
            ))}
          </div>
          <div className="flex flex-wrap items-center justify-center gap-1.5" role="group" aria-label="Factory delivery policy">
            <span className="mr-1 font-mono text-[11px] font-medium tracking-wider text-fd-muted-foreground uppercase">
              Delivery
            </span>
            {FACTORY_DELIVERIES.map((opt) => (
              <button
                key={opt.id}
                type="button"
                aria-pressed={factoryDelivery === opt.id}
                title={opt.short}
                onClick={() => setFactoryDelivery(opt.id)}
                className={cn(
                  'rounded-full border px-2.5 py-1 text-xs font-medium transition-colors',
                  factoryDelivery === opt.id
                    ? opt.id === 'dark'
                      ? 'border-amber-500/60 bg-amber-500/12 text-fd-foreground'
                      : 'border-fd-primary/60 bg-fd-primary/12 text-fd-foreground'
                    : 'bg-fd-card/60 text-fd-muted-foreground hover:border-fd-primary/40 hover:text-fd-foreground',
                )}
              >
                {opt.label}
              </button>
            ))}
          </div>
        </div>
      )}

      <div
        id="flow-panel"
        role="tabpanel"
        aria-labelledby={`flow-tab-${mode}`}
        className="mx-auto mt-8 grid max-w-6xl gap-4 *:min-w-0 lg:grid-cols-[1fr_20rem]"
      >
        {/* Stage */}
        <div className="relative overflow-hidden rounded-3xl border bg-fd-card/40">
          <div aria-hidden className="bg-grid mask-radial absolute inset-0 opacity-60" />
          <div ref={stageRef} className="relative h-[30rem] sm:h-[30rem] lg:h-[32rem]">
            <canvas
              ref={canvasRef}
              aria-hidden
              className={cn('absolute inset-0 size-full touch-pan-y transition-opacity duration-500', engine === '3d' ? 'opacity-100' : 'opacity-0')}
            />
            <div ref={labelsRef} aria-hidden className="pointer-events-none absolute inset-0 overflow-hidden" />

            {engine === '2d' && <FlowDiagram modeId={mode} nodes={activeNodes} selected={selected} onSelect={setSelected} />}
            {engine === 'pending' && (
              <div aria-hidden className="absolute inset-0 grid place-items-center">
                <span className="pixel-gopher size-14 opacity-80" />
              </div>
            )}

            {/* Tooltip */}
            <div
              ref={tipRef}
              aria-hidden
              className={cn(
                'pointer-events-none absolute top-0 left-0 z-20 w-60 rounded-xl border bg-fd-popover/95 p-3 text-xs shadow-xl backdrop-blur transition-opacity duration-150',
                hoverInfo && engine === '3d' ? 'opacity-100' : 'opacity-0',
              )}
            >
              {hoverInfo && (
                <>
                  <p className="font-semibold text-fd-foreground">{hoverInfo.title}</p>
                  <p className="mt-1 leading-relaxed text-fd-muted-foreground">{hoverInfo.body}</p>
                  <p className="mt-2 font-mono text-[10.5px] text-fd-primary">click to pin · docs in the panel</p>
                </>
              )}
            </div>

            {/* Actions */}
            <div className="absolute inset-x-3 top-3 z-10 flex flex-wrap items-start gap-2">
              {actions.map((a, i) => (
                <button
                  key={a.id}
                  type="button"
                  onClick={() => runAction(a.id)}
                  className={cn(
                    'inline-flex items-center gap-1.5 rounded-full border px-3 py-1.5 font-mono text-xs font-medium shadow-sm backdrop-blur transition',
                    i === 0 || a.id === 'approve'
                      ? 'border-transparent bg-fd-primary text-fd-primary-foreground hover:opacity-90'
                      : a.id === 'reject'
                        ? 'bg-fd-card/80 text-rose-600 hover:border-rose-500/50 dark:text-rose-400'
                        : 'bg-fd-card/80 hover:border-fd-primary/40',
                    a.id === 'approve' && awaiting && 'animate-pulse',
                  )}
                >
                  {i === 0 && <ChevronRight className="size-3.5" aria-hidden />}
                  {a.label}
                </button>
              ))}
            </div>

            {/* Stats (queue) */}
            {status?.stats && engine === '3d' && (
              <dl className="absolute right-3 bottom-3 z-10 flex gap-1.5 font-mono text-[11px]">
                {status.stats.map((s) => (
                  <div key={s.label} className="flex items-center gap-1 rounded-full border bg-fd-card/80 px-2 py-1 backdrop-blur">
                    <dt className="text-fd-muted-foreground">{s.label}</dt>
                    <dd className="tabular-nums">{s.value}</dd>
                  </div>
                ))}
              </dl>
            )}

            {engine === '3d' && (
              <p aria-hidden className="pointer-events-none absolute bottom-3 left-3 z-10 hidden items-center gap-1.5 font-mono text-[11px] text-fd-muted-foreground sm:flex">
                <Move3d className="size-3.5" /> drag to orbit · hover a block
              </p>
            )}
          </div>
        </div>

        {/* Side panel */}
        <aside className="flex flex-col gap-4 rounded-3xl border bg-fd-card p-5" aria-label={`${info.tab} details`}>
          <div>
            <h3 className="font-semibold tracking-tight">{info.title}</h3>
            <p className="mt-1.5 text-sm leading-relaxed text-fd-muted-foreground">{activeBlurb}</p>
            <div className="mt-2 flex flex-wrap items-center gap-x-4 gap-y-1">
              <Link href={info.href} className="inline-flex items-center gap-1 text-sm font-medium text-fd-primary hover:underline">
                {info.hrefLabel} <ArrowRight className="size-3.5" />
              </Link>
              {mode === 'factory' && (
                <Link href="/docs/guide/factory-playbook" className="inline-flex items-center gap-1 text-sm font-medium text-fd-muted-foreground hover:text-fd-foreground hover:underline">
                  Configure playbook <ArrowRight className="size-3.5" />
                </Link>
              )}
            </div>
          </div>

          <div>
            <p className="mb-2 font-mono text-[11px] tracking-wider text-fd-muted-foreground uppercase">Parts</p>
            <ul className="flex flex-wrap gap-1.5">
              {activeNodes.map((n) => (
                <li key={n.id}>
                  <button
                    type="button"
                    aria-pressed={selected === n.id}
                    onClick={() => setSelected(selected === n.id ? null : n.id)}
                    onMouseEnter={() => setHover(n.id)}
                    onMouseLeave={() => setHover(null)}
                    onFocus={() => setHover(n.id)}
                    onBlur={() => setHover(null)}
                    className={cn(
                      'rounded-md border px-2 py-1 font-mono text-[11px] transition-colors',
                      selected === n.id ? 'border-fd-primary/60 bg-fd-accent text-fd-accent-foreground' : 'text-fd-muted-foreground hover:text-fd-foreground',
                    )}
                  >
                    {n.label}
                  </button>
                </li>
              ))}
            </ul>
            <NodeDetail node={detail} />
          </div>

          <div className="min-h-0 flex-1">
            <p className="mb-2 font-mono text-[11px] tracking-wider text-fd-muted-foreground uppercase">Events</p>
            <ol className="space-y-1 font-mono text-[11px] leading-snug" aria-label="Recent events">
              {log.length === 0 && <li className="text-fd-muted-foreground">Press a button above the stage.</li>}
              {log.map((l) => (
                <li key={l.key} className={cn('animate-fade-up truncate', toneClass[l.tone])} title={l.text}>
                  {l.text}
                </li>
              ))}
            </ol>
            <p className="sr-only" aria-live="polite">
              {announce}
            </p>
          </div>
        </aside>
      </div>
    </section>
  );
}

function NodeDetail({ node }: { node?: NodeInfo }) {
  return (
    <div className="mt-3 min-h-[5.5rem] rounded-xl border bg-fd-background/60 p-3 text-xs">
      {node ? (
        <>
          <p className="font-semibold">{node.title}</p>
          <p className="mt-1 leading-relaxed text-fd-muted-foreground">{node.body}</p>
          <Link href={node.href} className="mt-1.5 inline-flex items-center gap-1 font-medium text-fd-primary hover:underline">
            Read the docs <ArrowRight className="size-3" />
          </Link>
        </>
      ) : (
        <p className="leading-relaxed text-fd-muted-foreground">Hover a block in the scene or pick a part to see what it does.</p>
      )}
    </div>
  );
}

/** 2D version of the scene for reduced motion and browsers without WebGL. */
function FlowDiagram({
  modeId,
  nodes,
  selected,
  onSelect,
}: {
  modeId: ModeId;
  nodes: NodeInfo[];
  selected: string | null;
  onSelect: (id: string) => void;
}) {
  const m = MODE_BY_ID[modeId];
  return (
    <div className="absolute inset-0 flex items-center overflow-x-auto px-4 pt-14 pb-6">
      <div className="mx-auto flex items-center gap-2 sm:gap-3">
        {m.columns.map((col, ci) => (
          <div key={ci} className="flex items-center gap-2 sm:gap-3">
            {ci > 0 && <ArrowRight aria-hidden className="size-4 shrink-0 text-fd-muted-foreground" />}
            <div className="flex flex-col gap-1.5">
              {col.map((id) => {
                const n = nodes.find((x) => x.id === id)!;
                return (
                  <button
                    key={id}
                    type="button"
                    onClick={() => onSelect(id)}
                    className={cn(
                      'rounded-lg border bg-fd-card px-2.5 py-1.5 font-mono text-[11px] whitespace-nowrap shadow-sm',
                      selected === id && 'border-fd-primary/60 bg-fd-accent',
                    )}
                  >
                    {n.label}
                  </button>
                );
              })}
            </div>
          </div>
        ))}
      </div>
    </div>
  );
}

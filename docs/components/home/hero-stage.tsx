'use client';

import { useEffect, useRef, useState } from 'react';
import { cn } from '@/lib/cn';
import { hasWebGL, prefersReducedMotion } from '@/components/three/stage';
import { LiveRun } from './live-run';

// 'pending' until the browser says whether 3D can run: nothing is drawn, so
// the 2D sprite never flashes before the 3D gopher. 'sprite' only when 3D
// can't run (reduced motion, no WebGL, or the scene failed to load).
type Mode = 'pending' | 'sprite' | '3d';

const TOASTS = [
  { tag: 'queue', text: 'send_email · completed', tone: 'text-emerald-600 dark:text-emerald-400' },
  { tag: 'workflow', text: 'refund-request · approved', tone: 'text-sky-600 dark:text-sky-400' },
  { tag: 'gateway', text: 'fallback → openai/gpt-4o', tone: 'text-amber-600 dark:text-amber-400' },
  { tag: 'mcp', text: 'call_tools · 3 in one batch', tone: 'text-violet-600 dark:text-violet-400' },
  { tag: 'trace', text: 'span tree · 9 spans', tone: 'text-fd-foreground' },
];

/**
 * The hero's right-hand stage: the voxel gopher running on a stream of job
 * particles (three.js, loaded on demand), floating product cards, and a
 * pixel-sprite fallback for reduced motion or no WebGL.
 *
 * Gopher anchor (keep in sync with gopher-scene.ts layout()):
 *   below lg: centre 50% / 50%, 62% of the stage height
 *   lg and up: centre 72% / 47%, 54% of the stage height
 */
export function HeroStage() {
  const stageRef = useRef<HTMLDivElement>(null);
  const canvasRef = useRef<HTMLCanvasElement>(null);
  const handleRef = useRef<HTMLButtonElement>(null);
  const sceneRef = useRef<{ jump(): void; dispose(): void } | null>(null);
  const [mode, setMode] = useState<Mode>('pending');
  const [hop, setHop] = useState(0);
  const [toast, setToast] = useState(0);
  const [still, setStill] = useState(false);

  useEffect(() => {
    const reduced = prefersReducedMotion();
    setStill(reduced);
    if (reduced || !hasWebGL()) {
      setMode('sprite');
      return;
    }
    let disposed = false;
    void import('@/components/three/gopher-scene')
      .then(({ createGopherScene }) => {
        const stage = stageRef.current;
        const canvas = canvasRef.current;
        const handle = handleRef.current;
        if (disposed || !stage || !canvas || !handle) return;
        sceneRef.current = createGopherScene({
          canvas,
          container: stage,
          pointerArea: stage.closest('section') ?? stage,
          handle,
        });
        setMode('3d');
      })
      .catch(() => {
        if (!disposed) setMode('sprite');
      });
    return () => {
      disposed = true;
      sceneRef.current?.dispose();
      sceneRef.current = null;
    };
  }, []);

  // Cycle the little event toasts next to the gopher.
  useEffect(() => {
    if (still) return;
    const id = setInterval(() => setToast((t) => (t + 1) % TOASTS.length), 2600);
    return () => clearInterval(id);
  }, [still]);

  // Gentle parallax for the floating cards.
  useEffect(() => {
    const stage = stageRef.current;
    const section = stage?.closest('section');
    if (!stage || !section || prefersReducedMotion()) return;
    let raf = 0;
    const onMove = (e: PointerEvent) => {
      const r = section.getBoundingClientRect();
      const x = (e.clientX - r.left) / r.width - 0.5;
      const y = (e.clientY - r.top) / r.height - 0.5;
      cancelAnimationFrame(raf);
      raf = requestAnimationFrame(() => {
        stage.style.setProperty('--px', x.toFixed(3));
        stage.style.setProperty('--py', y.toFixed(3));
      });
    };
    section.addEventListener('pointermove', onMove);
    return () => {
      cancelAnimationFrame(raf);
      section.removeEventListener('pointermove', onMove);
    };
  }, []);

  const jump = () => {
    if (sceneRef.current) sceneRef.current.jump();
    else setHop((h) => h + 1);
  };

  const t = TOASTS[toast]!;
  const show3d = mode === '3d';

  return (
    <div
      ref={stageRef}
      className="hero-stage relative mt-4 h-[25rem] w-full sm:h-[28rem] lg:absolute lg:inset-0 lg:mt-0 lg:h-auto"
      style={{ ['--px' as string]: 0, ['--py' as string]: 0 }}
    >
      {/* Soft halo behind the gopher */}
      <div
        aria-hidden
        className="pointer-events-none absolute top-1/2 left-1/2 size-[26rem] -translate-1/2 rounded-full opacity-70 blur-3xl lg:left-[72%] lg:size-[38rem]"
        style={{
          background:
            'radial-gradient(closest-side, oklch(0.72 0.15 225 / 0.32), oklch(0.62 0.21 293 / 0.16) 60%, transparent)',
        }}
      />

      {/* The live trace floats in perspective in front of the gopher on wide screens */}
      <div
        className="float-card absolute bottom-[5%] left-[50%] z-20 hidden w-[21rem] lg:block xl:w-[23rem]"
        style={{ ['--depth' as string]: 26, ['--tilt-y' as string]: '14deg', ['--tilt-x' as string]: '5deg' }}
      >
        <LiveRun compact solid />
      </div>

      <canvas
        ref={canvasRef}
        aria-hidden
        className={cn(
          'pointer-events-none absolute inset-0 size-full transition-opacity duration-700',
          show3d ? 'opacity-100' : 'opacity-0',
        )}
      />

      {/* The gopher itself is the button: drag to spin, click (or Enter) to jump. */}
      <button
        ref={handleRef}
        type="button"
        onClick={jump}
        aria-label="Make the GoFlow gopher jump"
        title="Drag to spin · click to jump"
        className={cn(
          'group absolute top-1/2 left-1/2 z-10 aspect-[0.86] h-[62%] -translate-1/2 touch-pan-y rounded-[40%] outline-offset-4 select-none',
          'lg:top-[47%] lg:left-[72%] lg:h-[54%]',
          show3d ? 'cursor-grab active:cursor-grabbing' : 'cursor-pointer',
        )}
      >
        <span
          key={hop}
          aria-hidden
          className={cn(
            'pixel-gopher absolute inset-[6%] transition-opacity duration-700',
            still ? 'pixel-gopher-still' : hop > 0 && 'pixel-gopher-hop',
            mode === 'sprite' ? 'opacity-100' : 'opacity-0',
          )}
        />
      </button>

      {/* Hint under the gopher */}
      <p
        aria-hidden
        className="pointer-events-none absolute bottom-2 left-1/2 z-10 -translate-x-1/2 rounded-full border bg-fd-card/70 px-3 py-1 font-mono text-[11px] whitespace-nowrap text-fd-muted-foreground backdrop-blur lg:right-[3%] lg:bottom-[5%] lg:left-auto lg:translate-x-0"
      >
        {mode === 'pending' ? '' : show3d ? 'drag to spin · click to jump' : 'click to jump'}
      </p>

      {/* Event toast near the gopher's head */}
      <div
        aria-hidden
        className="float-card pointer-events-none absolute top-[6%] left-[4%] z-10 hidden sm:block lg:top-[10%] lg:left-[47%]"
        style={{ ['--depth' as string]: 18 }}
      >
        <div
          key={toast}
          className="animate-fade-up flex items-center gap-2 rounded-xl border bg-fd-card/85 px-3 py-2 font-mono text-[11.5px] shadow-[0_18px_40px_-24px_var(--glow)] backdrop-blur"
        >
          <span className="size-1.5 rounded-full bg-current text-emerald-500" />
          <span className="text-fd-muted-foreground">{t.tag}</span>
          <span className={t.tone}>{t.text}</span>
        </div>
      </div>

    </div>
  );
}

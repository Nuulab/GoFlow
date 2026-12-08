/**
 * Shared plumbing for the homepage's three.js canvases: a render loop that
 * only runs while the canvas is on screen and the tab is visible, a capped
 * device pixel ratio, resize handling and theme tracking.
 *
 * Nothing here imports three.js, so the client components can use these
 * helpers before the 3D bundle has loaded.
 */

export function prefersReducedMotion() {
  return typeof window !== 'undefined' && window.matchMedia('(prefers-reduced-motion: reduce)').matches;
}

let webglCache: boolean | undefined;
export function hasWebGL() {
  if (webglCache !== undefined) return webglCache;
  try {
    const c = document.createElement('canvas');
    webglCache = !!(c.getContext('webgl2') ?? c.getContext('webgl'));
  } catch {
    webglCache = false;
  }
  return webglCache;
}

export function isDarkTheme() {
  return document.documentElement.classList.contains('dark');
}

/** Calls `cb` whenever the html element's `dark` class flips. */
export function onThemeChange(cb: (dark: boolean) => void) {
  let last = isDarkTheme();
  const mo = new MutationObserver(() => {
    const now = isDarkTheme();
    if (now !== last) {
      last = now;
      cb(now);
    }
  });
  mo.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
  return () => mo.disconnect();
}

/** Device pixel ratio, capped lower on touch devices to save battery. */
export function cappedDpr() {
  const coarse = window.matchMedia('(pointer: coarse)').matches;
  return Math.min(window.devicePixelRatio || 1, coarse ? 1.5 : 1.75);
}

export interface LoopHandle {
  /** Request a frame even if the loop is idle (e.g. after a resize). */
  kick(): void;
  dispose(): void;
}

/**
 * Runs `frame(dt, t)` on requestAnimationFrame while `el` intersects the
 * viewport and the document is visible. `dt` is clamped so a paused scene
 * resumes smoothly instead of jumping.
 */
export function runWhileVisible(el: Element, frame: (dt: number, t: number) => void): LoopHandle {
  let onScreen = false;
  let raf = 0;
  let last = 0;
  let clock = 0;

  const tick = (now: number) => {
    raf = 0;
    const dt = last ? Math.min(0.05, (now - last) / 1000) : 1 / 60;
    last = now;
    clock += dt;
    frame(dt, clock);
    if (onScreen && !document.hidden) raf = requestAnimationFrame(tick);
  };
  const start = () => {
    if (!raf && onScreen && !document.hidden) {
      last = 0;
      raf = requestAnimationFrame(tick);
    }
  };
  const stop = () => {
    if (raf) cancelAnimationFrame(raf);
    raf = 0;
  };

  const io = new IntersectionObserver(
    (entries) => {
      onScreen = entries.some((e) => e.isIntersecting);
      if (onScreen) start();
      else stop();
    },
    { rootMargin: '80px' },
  );
  io.observe(el);
  const onVis = () => (document.hidden ? stop() : start());
  document.addEventListener('visibilitychange', onVis);

  return {
    kick() {
      if (!raf) raf = requestAnimationFrame(tick);
    },
    dispose() {
      stop();
      io.disconnect();
      document.removeEventListener('visibilitychange', onVis);
    },
  };
}

/** Observes the element's size; calls back with CSS pixels. */
export function observeSize(el: Element, cb: (w: number, h: number) => void) {
  const ro = new ResizeObserver((entries) => {
    const r = entries[0]?.contentRect;
    if (r && r.width > 0 && r.height > 0) cb(r.width, r.height);
  });
  ro.observe(el);
  return () => ro.disconnect();
}

/** Critically damped approach of `current` toward `target`. */
export function damp(current: number, target: number, lambda: number, dt: number) {
  return target + (current - target) * Math.exp(-lambda * dt);
}

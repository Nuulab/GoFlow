// Per-viewer preferences kept in local storage: theme, density, reduced
// motion, single-key shortcuts, the sidebar state and the name used when
// deciding approvals. Every read is guarded: storage may be unavailable.
import { useSyncExternalStore } from 'react';

export interface Prefs {
  theme: 'light' | 'dark' | 'system';
  density: 'comfortable' | 'compact';
  reduceMotion: boolean;
  singleKeyShortcuts: boolean;
  sidebarCollapsed: boolean;
  displayName: string;
}

const KEY = 'goflow.console.prefs';
const defaults: Prefs = {
  theme: 'system',
  density: 'comfortable',
  reduceMotion: false,
  singleKeyShortcuts: true,
  sidebarCollapsed: false,
  displayName: '',
};

function read(): Prefs {
  try {
    const raw = localStorage.getItem(KEY);
    if (!raw) return defaults;
    const parsed = JSON.parse(raw) as Partial<Prefs>;
    return {
      theme: parsed.theme === 'light' || parsed.theme === 'dark' ? parsed.theme : 'system',
      density: parsed.density === 'compact' ? 'compact' : 'comfortable',
      reduceMotion: parsed.reduceMotion === true,
      singleKeyShortcuts: parsed.singleKeyShortcuts !== false,
      sidebarCollapsed: parsed.sidebarCollapsed === true,
      displayName: typeof parsed.displayName === 'string' ? parsed.displayName.slice(0, 80) : '',
    };
  } catch {
    return defaults;
  }
}

let current = read();
const listeners = new Set<() => void>();

export function getPrefs(): Prefs {
  return current;
}

export function setPrefs(patch: Partial<Prefs>) {
  current = { ...current, ...patch };
  try {
    localStorage.setItem(KEY, JSON.stringify(current));
  } catch {
    /* storage unavailable: keep in memory */
  }
  applyPrefs(current);
  listeners.forEach((l) => l());
}

export function usePrefs(): Prefs {
  return useSyncExternalStore(
    (l) => {
      listeners.add(l);
      return () => listeners.delete(l);
    },
    () => current,
    () => current,
  );
}

export function resolvedTheme(p: Prefs = current): 'light' | 'dark' {
  if (p.theme !== 'system') return p.theme;
  return typeof window !== 'undefined' && window.matchMedia?.('(prefers-color-scheme: dark)').matches ? 'dark' : 'light';
}

export function applyPrefs(p: Prefs = current) {
  if (typeof document === 'undefined') return;
  const root = document.documentElement;
  root.classList.toggle('dark', resolvedTheme(p) === 'dark');
  if (p.density === 'compact') root.setAttribute('data-density', 'compact');
  else root.removeAttribute('data-density');
  if (p.reduceMotion) root.setAttribute('data-reduce-motion', '');
  else root.removeAttribute('data-reduce-motion');
}

/** Re-applies "system" when the OS theme changes. */
export function watchSystemTheme(onChange: () => void): () => void {
  if (typeof window === 'undefined' || !window.matchMedia) return () => {};
  const mq = window.matchMedia('(prefers-color-scheme: dark)');
  const h = () => {
    if (current.theme === 'system') {
      applyPrefs(current);
      onChange();
    }
  };
  mq.addEventListener('change', h);
  return () => mq.removeEventListener('change', h);
}

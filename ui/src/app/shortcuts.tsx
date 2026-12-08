// Keyboard shortcuts. Single keys do nothing while typing or
// in an open menu, and can be turned off (WCAG 2.1.4); modifier keys stay.
import * as React from 'react';
import { useLocation, useNavigate } from 'react-router';
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Kbd } from '@/components/ui/kbd';
import { Switch } from '@/components/ui/switch';
import { Label } from '@/components/ui/label';
import { announce } from '@/lib/live-region';
import { getPrefs, setPrefs, usePrefs } from '@/lib/prefs';
import { navItemFor, navItems } from './nav';

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);
const mod = isMac ? '⌘' : 'Ctrl';

export function isTypingTarget(el: EventTarget | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  if (el.isContentEditable) return true;
  const tag = el.tagName;
  if (tag === 'INPUT' || tag === 'TEXTAREA' || tag === 'SELECT') return true;
  return !!el.closest('[role="menu"], [role="listbox"], [cmdk-root], [role="dialog"] [role="combobox"]');
}

/** Single-key handler for a screen. Ignores typing, modifiers and the user's opt-out. */
export function useKeys(handlers: Record<string, (e: KeyboardEvent) => void>, enabled = true) {
  const ref = React.useRef(handlers);
  ref.current = handlers;
  React.useEffect(() => {
    if (!enabled) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented) return;
      if (isTypingTarget(e.target)) return;
      if (!getPrefs().singleKeyShortcuts && e.key.length === 1) return;
      if (document.querySelector('[role="dialog"][data-state="open"], [role="alertdialog"][data-state="open"]')) return;
      const h = ref.current[e.key];
      if (h) {
        h(e);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [enabled]);
}

export function useGlobalShortcuts({ openPalette, openShortcuts }: { openPalette: () => void; openShortcuts: () => void }) {
  const navigate = useNavigate();
  const pendingG = React.useRef<number | null>(null);
  React.useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      const modifier = isMac ? e.metaKey : e.ctrlKey;
      if (modifier && e.key.toLowerCase() === 'k') {
        e.preventDefault();
        openPalette();
        return;
      }
      if (modifier && e.key === '\\') {
        e.preventDefault();
        setPrefs({ sidebarCollapsed: !getPrefs().sidebarCollapsed });
        return;
      }
      if (e.metaKey || e.ctrlKey || e.altKey) return;
      if (isTypingTarget(e.target)) return;
      if (document.querySelector('[role="dialog"][data-state="open"]')) return;
      if (!getPrefs().singleKeyShortcuts) return;
      if (e.key === '?') {
        e.preventDefault();
        openShortcuts();
        return;
      }
      if (e.key === '/') {
        const search = document.querySelector<HTMLInputElement>('[data-page-search]');
        if (search) {
          e.preventDefault();
          search.focus();
          search.select();
        }
        return;
      }
      if (pendingG.current !== null) {
        window.clearTimeout(pendingG.current);
        pendingG.current = null;
        const target = navItems.find((i) => i.goKey === e.key.toLowerCase());
        if (target) {
          e.preventDefault();
          navigate(target.to);
          announce(`Opened ${target.label}`);
        }
        return;
      }
      if (e.key === 'g') {
        pendingG.current = window.setTimeout(() => (pendingG.current = null), 1200);
      }
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, [navigate, openPalette, openShortcuts]);
}

interface KeyDef {
  keys: string[];
  does: string;
}

const globalKeys: KeyDef[] = [
  { keys: [mod, 'K'], does: 'Search and commands' },
  { keys: ['?'], does: 'Keyboard shortcuts for this screen' },
  { keys: [mod, '\\'], does: 'Collapse or expand the sidebar' },
  { keys: ['/'], does: 'Search within the page' },
  ...navItems.filter((i) => i.goKey).map((i) => ({ keys: ['G', i.goKey!.toUpperCase()], does: `Go to ${i.label}` })),
];

const screenKeys: Record<string, KeyDef[]> = {
  traces: [
    { keys: ['J', 'K'], does: 'Next, previous span (or trace in the list)' },
    { keys: ['↑', '↓'], does: 'Move between spans' },
    { keys: ['←', '→'], does: 'Collapse, expand the focused span' },
    { keys: ['Enter'], does: 'Inspect the focused span' },
    { keys: ['[', ']'], does: 'Previous, next span in the inspector' },
    { keys: ['E'], does: 'Jump to the next error (Shift+E: previous)' },
    { keys: ['/'], does: 'Search spans in the trace' },
    { keys: ['N'], does: 'Next search match (Shift+N: previous)' },
    { keys: ['C'], does: 'Show or hide the critical path' },
    { keys: ['+', '-'], does: 'Zoom the waterfall in, out' },
    { keys: ['Esc'], does: 'Close the inspector' },
  ],
  missions: [
    { keys: ['V'], does: 'Focus the view switcher' },
    { keys: ['+', '-'], does: 'Zoom the timeline in, out' },
    { keys: ['0'], does: 'Scroll the timeline to now' },
  ],
  projects: [{ keys: ['V'], does: 'Focus the view switcher' }],
  queues: [{ keys: ['J', 'K'], does: 'Next, previous job' }],
  workflows: [{ keys: ['J', 'K'], does: 'Next, previous run' }],
};

function KeyRow({ k }: { k: KeyDef }) {
  return (
    <div className="flex h-8 items-center justify-between gap-4 text-sm">
      <span>{k.does}</span>
      <span className="flex shrink-0 gap-1">
        {k.keys.map((x) => (
          <Kbd key={x}>{x}</Kbd>
        ))}
      </span>
    </div>
  );
}

export function ShortcutsDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const location = useLocation();
  const item = navItemFor(location.pathname);
  const prefs = usePrefs();
  const local = item ? screenKeys[item.id] : undefined;
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent size="md">
        <DialogHeader>
          <DialogTitle>Keyboard shortcuts</DialogTitle>
          <DialogDescription>Single keys do nothing while you type in a field.</DialogDescription>
        </DialogHeader>
        <DialogBody>
          <div className="flex items-center justify-between gap-3 rounded-lg border border-border p-3">
            <Label htmlFor="single-keys" className="font-normal">
              Single-key shortcuts
            </Label>
            <Switch id="single-keys" checked={prefs.singleKeyShortcuts} onCheckedChange={(v) => setPrefs({ singleKeyShortcuts: v })} />
          </div>
          {local ? (
            <section>
              <h3 className="mb-1 text-xs font-medium text-muted-foreground">{item?.label}</h3>
              {local.map((k) => (
                <KeyRow key={k.does} k={k} />
              ))}
            </section>
          ) : null}
          <section>
            <h3 className="mb-1 text-xs font-medium text-muted-foreground">Everywhere</h3>
            {globalKeys.map((k) => (
              <KeyRow key={k.does} k={k} />
            ))}
          </section>
        </DialogBody>
      </DialogContent>
    </Dialog>
  );
}

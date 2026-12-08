'use client';

import { createElement, useEffect, useRef, useState } from 'react';
import { cn } from '@/lib/cn';
import { PlaygroundFrame } from './primitives';

/**
 * Live Workflow Kit playground: the real <goflow-workflow-editor>,
 * <goflow-workflow-runs> and <goflow-workflow-list> Web Components in mock
 * mode (an in-memory adapter: no server). The standalone bundle is served from
 * /workflow-kit/workflow-kit.js (copied from sdk/workflow-kit/dist by
 * scripts/sync-workflow-kit.mjs).
 */

const BUNDLE = '/workflow-kit/workflow-kit.js';
type View = 'editor' | 'runs' | 'list';

// Loaded outside the bundler: the kit is plain ESM in /public.
let kit: Promise<any> | undefined;
function loadKit(): Promise<any> {
  kit ??= new Function('u', 'return import(u)')(BUNDLE) as Promise<any>;
  return kit;
}

function useDocsTheme(): 'light' | 'dark' {
  const [theme, setTheme] = useState<'light' | 'dark'>('light');
  useEffect(() => {
    const read = () => setTheme(document.documentElement.classList.contains('dark') ? 'dark' : 'light');
    read();
    const mo = new MutationObserver(read);
    mo.observe(document.documentElement, { attributes: true, attributeFilter: ['class'] });
    return () => mo.disconnect();
  }, []);
  return theme;
}

export function WorkflowKitPlayground({ view: initial = 'editor', height = 640 }: { view?: View; height?: number }) {
  const [view, setView] = useState<View>(initial);
  const [error, setError] = useState('');
  const [ready, setReady] = useState(false);
  const host = useRef<HTMLDivElement>(null);
  const theme = useDocsTheme();
  const mod = useRef<any>(null);

  useEffect(() => {
    let alive = true;
    loadKit()
      .then((m) => {
        mod.current = m;
        if (alive) setReady(true);
      })
      .catch((e) => alive && setError(String(e?.message ?? e)));
    return () => {
      alive = false;
    };
  }, []);

  // Wire the element imperatively: the shared mock adapter and, for the editor, the sample workflow.
  useEffect(() => {
    const el = host.current?.firstElementChild as any;
    const m = mod.current;
    if (!el || !m) return;
    el.adapter = m.sharedMock();
    if (view === 'editor' && !el.workflow?.nodes?.length) el.workflow = structuredClone(m.SAMPLE_WORKFLOW);
    const open = (e: Event) => {
      e.preventDefault();
      setView('editor');
    };
    el.addEventListener('goflow-open', open);
    return () => el.removeEventListener('goflow-open', open);
  }, [ready, view]);

  const tag = `goflow-workflow-${view}`;
  return (
    <PlaygroundFrame
      title="Workflow Kit"
      description="The real embeddable components in mock mode: build, test-run and inspect workflows entirely in your browser."
      actions={
        <div className="flex rounded-lg border p-0.5 text-xs" role="tablist" aria-label="Component">
          {(['editor', 'runs', 'list'] as View[]).map((v) => (
            <button
              key={v}
              role="tab"
              aria-selected={view === v}
              onClick={() => setView(v)}
              className={cn('rounded-md px-2.5 py-1 font-medium capitalize transition', view === v ? 'bg-fd-primary text-fd-primary-foreground' : 'text-fd-muted-foreground hover:text-fd-foreground')}
            >
              {v === 'list' ? 'Workflows' : v}
            </button>
          ))}
        </div>
      }
    >
      <div ref={host} className="relative" style={{ height }}>
        {error ? (
          <p className="p-6 text-sm text-fd-muted-foreground">
            The playground bundle isn't built yet ({error}). Run <code>npm run build</code> in <code>sdk/workflow-kit</code>, then <code>node scripts/sync-workflow-kit.mjs</code> in <code>docs</code>.
          </p>
        ) : ready ? (
          createElement(tag, { key: view, mock: '', bare: '', theme, style: { '--gf-height': `${height}px` } })
        ) : (
          <p className="p-6 text-sm text-fd-muted-foreground">Loading the components…</p>
        )}
      </div>
    </PlaygroundFrame>
  );
}

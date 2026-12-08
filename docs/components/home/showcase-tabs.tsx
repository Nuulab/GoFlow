'use client';

import { useState, type ReactNode } from 'react';
import { cn } from '@/lib/cn';

/** Editor-style file tabs over pre-rendered (server-highlighted) code. */
export function ShowcaseTabs({ tabs }: { tabs: { label: string; file: string; content: ReactNode }[] }) {
  const [active, setActive] = useState(0);
  return (
    <div className="overflow-hidden rounded-2xl border bg-fd-card shadow-[0_30px_80px_-50px_var(--glow)]">
      <div role="tablist" aria-label="Code samples" className="flex items-center gap-1 overflow-x-auto border-b bg-fd-background/40 px-2 py-2">
        {tabs.map((t, i) => (
          <button
            key={t.label}
            type="button"
            role="tab"
            aria-selected={i === active}
            onClick={() => setActive(i)}
            className={cn(
              'flex shrink-0 items-center gap-2 rounded-lg px-3 py-1.5 text-sm transition-colors',
              i === active ? 'bg-fd-accent text-fd-accent-foreground' : 'text-fd-muted-foreground hover:text-fd-foreground',
            )}
          >
            {t.label}
            <span className="hidden font-mono text-[11px] opacity-60 sm:inline">{t.file}</span>
          </button>
        ))}
      </div>
      {tabs.map((t, i) => (
        <div key={t.label} role="tabpanel" hidden={i !== active} className="[&_figure]:my-0 [&_figure]:rounded-none [&_figure]:border-0 [&_pre]:py-4">
          {t.content}
        </div>
      ))}
    </div>
  );
}

import Link from 'next/link';
import type { ReactNode } from 'react';
import { Flag, Package, ScanSearch, SlidersHorizontal, Target, Terminal, type LucideIcon } from 'lucide-react';
import { cn } from '@/lib/cn';
import { StageBadge, StageFooter } from './progress';
import { PACKAGES } from './stages';

export { PlaybookProgress } from './progress';

/**
 * One stage of the playbook on a numbered rail. Children are the stage's
 * Markdown: its `### Stage n: … [#stage-n]` heading, then `<StageField>`s.
 */
export function PlaybookStage({ stage, children }: { stage: number; children: ReactNode }) {
  return (
    <section className="relative ps-11 pb-12 sm:ps-14 [&>h3:first-child]:mt-0.5 [&>h3:first-child]:scroll-mt-28">
      <span aria-hidden className="absolute top-0 left-0">
        <StageBadge stage={stage} />
      </span>
      <span aria-hidden className="absolute top-10 bottom-2 left-[15.5px] w-px bg-gradient-to-b from-fd-border via-fd-border to-transparent" />
      {children}
      <StageFooter stage={stage} />
    </section>
  );
}

const FIELDS: Record<string, { label: string; icon: LucideIcon }> = {
  goal: { label: 'Goal', icon: Target },
  packages: { label: 'Packages', icon: Package },
  run: { label: 'Run', icon: Terminal },
  config: { label: 'Config', icon: SlidersHorizontal },
  verify: { label: 'Verify', icon: ScanSearch },
  exit: { label: 'Exit criteria', icon: Flag },
};

/** A labelled part of a stage: goal, packages, run, config, verify or exit criteria. */
export function StageField({ kind, children }: { kind: keyof typeof FIELDS; children: ReactNode }) {
  const field = FIELDS[kind] ?? FIELDS.goal;
  const Icon = field.icon;
  return (
    <div
      className={cn(
        'mt-5 first:mt-0 [&>:last-child]:mb-0 [&>p:first-of-type]:mt-1.5',
        kind === 'goal' && 'text-[1.0625rem] leading-relaxed text-fd-foreground',
        kind === 'exit' &&
          'rounded-xl border bg-fd-card/60 px-4 py-3 [&_ul]:my-1 [&_ul]:list-none [&_ul]:ps-0 [&_li]:relative [&_li]:my-1.5 [&_li]:ps-6 [&_li]:before:absolute [&_li]:before:top-[0.4em] [&_li]:before:left-0 [&_li]:before:size-3.5 [&_li]:before:rounded-[4px] [&_li]:before:border [&_li]:before:border-fd-primary/50 [&_li]:before:bg-fd-primary/10',
      )}
    >
      <p className="not-prose flex items-center gap-1.5 font-mono text-[11px] font-medium uppercase tracking-wider text-fd-muted-foreground">
        <Icon aria-hidden className="size-3.5" />
        {field.label}
      </p>
      {children}
    </div>
  );
}

/**
 * The packages a stage adds, as chips that link to their docs. `ids` are the
 * component ids of `goflow factory components`, comma-separated.
 */
export function StagePackages({ ids, children }: { ids: string; children?: ReactNode }) {
  const list = ids
    .split(',')
    .map((id) => id.trim())
    .filter(Boolean)
    .map((id) => PACKAGES[id] ?? { id, pkg: id, href: '/docs/guide/factory-components' });
  return (
    <div className="mt-5">
      <p className="not-prose flex items-center gap-1.5 font-mono text-[11px] font-medium uppercase tracking-wider text-fd-muted-foreground">
        <Package aria-hidden className="size-3.5" />
        Packages
      </p>
      <ul className="not-prose mt-2 flex flex-wrap gap-1.5">
        {list.map((p) => (
          <li key={p.id}>
            <Link
              href={p.href}
              title={[p.pkg, p.binary].filter(Boolean).join(' · ')}
              className="group inline-flex items-center gap-1.5 rounded-full border bg-fd-card py-1 ps-2 pe-2.5 font-mono text-xs text-fd-card-foreground transition-colors hover:border-fd-primary/50 hover:bg-fd-accent hover:text-fd-accent-foreground"
            >
              <span aria-hidden className="bg-flow size-1.5 rounded-full" />
              <span className="font-medium">{p.id}</span>
              <span className="hidden text-fd-muted-foreground group-hover:text-inherit sm:inline">{p.pkg}</span>
            </Link>
          </li>
        ))}
      </ul>
      {children && <div className="mt-2 text-sm text-fd-muted-foreground [&>p]:my-1">{children}</div>}
    </div>
  );
}

import Link from 'next/link';
import type { ReactNode } from 'react';
import {
  Bot,
  Braces,
  CalendarClock,
  MessagesSquare,
  Route,
  Telescope,
  Workflow,
  type LucideIcon,
} from 'lucide-react';
import { cn } from '@/lib/cn';

export function Badge({ children, tone = 'default' }: { children: ReactNode; tone?: 'default' | 'new' | 'beta' }) {
  return (
    <span
      className={cn(
        'not-prose inline-flex translate-y-[-1px] items-center rounded-full border px-2 py-px align-middle font-mono text-[10px] font-medium uppercase tracking-wider',
        tone === 'new' && 'border-fd-primary/40 bg-fd-primary/10 text-fd-primary',
        tone === 'beta' && 'border-fd-warning/40 bg-fd-warning/10 text-fd-warning',
        tone === 'default' && 'text-fd-muted-foreground',
      )}
    >
      {children}
    </span>
  );
}

export function FeatureGrid({ children }: { children: ReactNode }) {
  return <div className="not-prose my-6 grid gap-3 sm:grid-cols-2">{children}</div>;
}

export function Feature({ title, children }: { title: string; children: ReactNode }) {
  return (
    <div className="rounded-xl border bg-fd-card p-4">
      <p className="mb-1 text-sm font-semibold">{title}</p>
      <div className="text-sm leading-relaxed text-fd-muted-foreground">{children}</div>
    </div>
  );
}

const PLAYGROUNDS: { href: string; title: string; description: string; icon: LucideIcon }[] = [
  { href: '/docs/playground/api-explorer', title: 'API Explorer', description: 'Every REST endpoint, mock or live.', icon: Telescope },
  { href: '/docs/playground/chat', title: 'AI Chat', description: 'Token streaming over SSE.', icon: MessagesSquare },
  { href: '/docs/playground/agent-builder', title: 'Agent Builder', description: 'Tools, memory, hooks → main.go.', icon: Bot },
  { href: '/docs/playground/workflow-builder', title: 'Workflow Builder', description: 'Retries, sagas, signals, approvals.', icon: Workflow },
  { href: '/docs/playground/gateway-simulator', title: 'Gateway Simulator', description: 'Failover, cooldowns, cost routing.', icon: Route },
  { href: '/docs/playground/sdk-generator', title: 'SDK Generator', description: '11 frameworks × 6 capabilities.', icon: Braces },
  { href: '/docs/playground/cron', title: 'Cron Lab', description: 'GoFlow’s parser, quirks included.', icon: CalendarClock },
];

/** Seven playgrounds; the first spans two columns so 2- and 4-column grids fill evenly. */
export function PlaygroundGrid({ wide = false }: { wide?: boolean }) {
  return (
    <div className={cn('not-prose my-6 grid gap-3 sm:grid-cols-2', wide && 'lg:grid-cols-4')}>
      {PLAYGROUNDS.map(({ href, title, description, icon: Icon }, i) => (
        <Link
          key={href}
          href={href}
          className={cn(
            'group relative overflow-hidden rounded-2xl border bg-fd-card p-4 transition hover:border-fd-primary/40 hover:shadow-[0_8px_30px_-12px_var(--glow)]',
            i === 0 && 'bg-grid sm:col-span-2',
          )}
        >
          <span className="bg-flow absolute inset-x-0 top-0 h-px opacity-0 transition group-hover:opacity-100" />
          <span className="mb-3 grid size-9 place-items-center rounded-xl border bg-fd-background text-fd-primary">
            <Icon className="size-4" />
          </span>
          <span className="block font-semibold tracking-tight">{title}</span>
          <span className="block text-sm text-fd-muted-foreground">{description}</span>
        </Link>
      ))}
    </div>
  );
}

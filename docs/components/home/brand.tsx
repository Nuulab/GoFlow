import type { LucideIcon } from 'lucide-react';
import { Box, Brain, Database, Globe, Sparkle } from 'lucide-react';
import { cn } from '@/lib/cn';
import { brandPaths } from './brand-icons';

/** The Nuulab logo, drawn in the current text colour so it works in both themes. */
export function NuulabLogo({ className }: { className?: string }) {
  return (
    <span
      role="img"
      aria-label="Nuulab"
      className={cn('inline-block aspect-[1174/264] bg-current', className)}
      style={{
        maskImage: 'url(/nuulab-logo.svg)',
        WebkitMaskImage: 'url(/nuulab-logo.svg)',
        maskSize: 'contain',
        WebkitMaskSize: 'contain',
        maskRepeat: 'no-repeat',
        WebkitMaskRepeat: 'no-repeat',
        maskPosition: 'center',
      }}
    />
  );
}

type Integration = { name: string; brand?: keyof typeof brandPaths; icon?: LucideIcon };

const INTEGRATIONS: Integration[] = [
  { name: 'OpenAI', icon: Sparkle },
  { name: 'Anthropic', brand: 'anthropic' },
  { name: 'Gemini', brand: 'googlegemini' },
  { name: 'Vercel AI Gateway', brand: 'vercel' },
  { name: 'MCP', brand: 'modelcontextprotocol' },
  { name: 'Redis', brand: 'redis' },
  { name: 'DragonflyDB', icon: Database },
  { name: 'PostgreSQL', brand: 'postgresql' },
  { name: 'Mem0', icon: Brain },
  { name: 'GitHub', brand: 'github' },
  { name: 'Docker', brand: 'docker' },
  { name: 'Kubernetes', brand: 'kubernetes' },
  { name: 'E2B', icon: Box },
  { name: 'Browserbase', icon: Globe },
];

export function IntegrationStrip() {
  return (
    <ul className="flex flex-wrap items-center justify-center gap-x-7 gap-y-4">
      {INTEGRATIONS.map(({ name, brand, icon: Icon }) => (
        <li key={name} className="flex items-center gap-2 text-sm text-fd-muted-foreground transition-colors hover:text-fd-foreground">
          {brand ? (
            <svg viewBox="0 0 24 24" aria-hidden className="size-[18px] fill-current">
              <path d={brandPaths[brand]} />
            </svg>
          ) : Icon ? (
            <Icon aria-hidden className="size-[18px]" strokeWidth={1.75} />
          ) : null}
          <span className="font-medium">{name}</span>
        </li>
      ))}
    </ul>
  );
}

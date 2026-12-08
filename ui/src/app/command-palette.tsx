// The command palette: ⌘K reaches every screen and command.
// Commands navigate; they never decide.
import { Dialog as DialogPrimitive } from 'radix-ui';
import { Bot, ChartGantt, Keyboard, Layers, Moon, PanelLeft, Rocket, Sun, Workflow, type LucideIcon } from 'lucide-react';
import * as React from 'react';
import { useNavigate } from 'react-router';
import { Command, CommandEmpty, CommandGroup, CommandInput, CommandItem, CommandList } from '@/components/ui/command';
import { Kbd } from '@/components/ui/kbd';
import { getPrefs, resolvedTheme, setPrefs } from '@/lib/prefs';
import { getRecents } from '@/lib/recents';
import { navItems } from './nav';

const kindIcon: Record<string, LucideIcon> = { trace: ChartGantt, job: Layers, workflow: Workflow, agent: Bot, mission: Rocket, project: Rocket };

export function CommandPalette({ open, onOpenChange, onShortcuts }: { open: boolean; onOpenChange: (o: boolean) => void; onShortcuts: () => void }) {
  const navigate = useNavigate();
  const [query, setQuery] = React.useState('');
  const recents = React.useMemo(() => (open ? getRecents() : []), [open]);
  const go = (to: string) => {
    onOpenChange(false);
    setQuery('');
    navigate(to);
  };
  const q = query.trim();
  // Ids always carry a digit; a screen name like "Gateway" must not offer "Open trace Gateway" first.
  const looksLikeId = q.length >= 6 && /^[\w.:-]+$/.test(q) && /\d/.test(q);
  const enc = encodeURIComponent(q);

  return (
    <DialogPrimitive.Root open={open} onOpenChange={onOpenChange}>
      <DialogPrimitive.Portal>
        <DialogPrimitive.Overlay className="fixed inset-0 z-50 bg-overlay" />
        <DialogPrimitive.Content
          aria-label="Search and commands"
          className="fixed top-[15vh] left-1/2 z-50 w-[calc(100vw-32px)] max-w-[640px] -translate-x-1/2 overflow-hidden rounded-lg border border-border bg-popover shadow-2 outline-none"
        >
          <DialogPrimitive.Title className="sr-only">Search and commands</DialogPrimitive.Title>
          <Command loop>
            <CommandInput placeholder="Search screens, or paste a trace, job, run or mission id" value={query} onValueChange={setQuery} />
            <CommandList>
              <CommandEmpty>No matches for “{q}”.</CommandEmpty>
              {looksLikeId ? (
                <CommandGroup heading="Open by id">
                  <CommandItem value={`open-trace ${q}`} onSelect={() => go(`/traces/${enc}`)}>
                    <ChartGantt /> Open trace <span className="font-mono text-xs">{q}</span>
                  </CommandItem>
                  <CommandItem value={`open-job ${q}`} onSelect={() => go(`/queues/jobs/${enc}`)}>
                    <Layers /> Open job <span className="font-mono text-xs">{q}</span>
                  </CommandItem>
                  <CommandItem value={`open-run ${q}`} onSelect={() => go(`/workflows/${enc}`)}>
                    <Workflow /> Open workflow run <span className="font-mono text-xs">{q}</span>
                  </CommandItem>
                  <CommandItem value={`open-mission ${q}`} onSelect={() => go(`/factory/missions/${enc}`)}>
                    <Rocket /> Open mission <span className="font-mono text-xs">{q}</span>
                  </CommandItem>
                  <CommandItem value={`search-traces ${q}`} onSelect={() => go(`/traces?q=${enc}&window=all`)}>
                    <ChartGantt /> Search traces for <span className="font-mono text-xs">{q}</span>
                  </CommandItem>
                </CommandGroup>
              ) : null}
              {recents.length && !q ? (
                <CommandGroup heading="Recent">
                  {recents.map((r) => {
                    const Icon = kindIcon[r.kind] ?? ChartGantt;
                    return (
                      <CommandItem key={r.to} value={`recent ${r.label} ${r.id}`} onSelect={() => go(r.to)}>
                        <Icon />
                        <span className="truncate">{r.label}</span>
                        <span className="ml-auto font-mono text-2xs text-muted-foreground">{r.id.length > 16 ? `${r.id.slice(0, 12)}…` : r.id}</span>
                      </CommandItem>
                    );
                  })}
                </CommandGroup>
              ) : null}
              <CommandGroup heading="Navigation">
                {navItems.map((i) => (
                  <CommandItem key={i.id} value={`${i.label} ${i.description}`} onSelect={() => go(i.to)}>
                    <i.icon />
                    {i.label}
                    {i.goKey ? (
                      <span className="ml-auto flex gap-1">
                        <Kbd>G</Kbd>
                        <Kbd>{i.goKey.toUpperCase()}</Kbd>
                      </span>
                    ) : null}
                  </CommandItem>
                ))}
              </CommandGroup>
              <CommandGroup heading="Commands">
                <CommandItem
                  value="Toggle theme dark light"
                  onSelect={() => {
                    setPrefs({ theme: resolvedTheme() === 'dark' ? 'light' : 'dark' });
                    onOpenChange(false);
                  }}
                >
                  {resolvedTheme() === 'dark' ? <Sun /> : <Moon />} Toggle theme
                </CommandItem>
                <CommandItem
                  value="Collapse sidebar expand"
                  onSelect={() => {
                    setPrefs({ sidebarCollapsed: !getPrefs().sidebarCollapsed });
                    onOpenChange(false);
                  }}
                >
                  <PanelLeft /> {getPrefs().sidebarCollapsed ? 'Expand sidebar' : 'Collapse sidebar'}
                  <span className="ml-auto flex gap-1">
                    <Kbd>⌘</Kbd>
                    <Kbd>\</Kbd>
                  </span>
                </CommandItem>
                <CommandItem
                  value="Keyboard shortcuts help"
                  onSelect={() => {
                    onOpenChange(false);
                    onShortcuts();
                  }}
                >
                  <Keyboard /> Keyboard shortcuts
                  <Kbd className="ml-auto">?</Kbd>
                </CommandItem>
                <CommandItem value="Failed traces errors" onSelect={() => go('/traces?status=error')}>
                  <ChartGantt /> Show traces with errors
                </CommandItem>
                <CommandItem value="Dead letter queue dlq" onSelect={() => go('/queues?tab=dlq')}>
                  <Layers /> Open dead letters
                </CommandItem>
              </CommandGroup>
            </CommandList>
          </Command>
        </DialogPrimitive.Content>
      </DialogPrimitive.Portal>
    </DialogPrimitive.Root>
  );
}

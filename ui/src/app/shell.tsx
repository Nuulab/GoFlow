// The app shell: sidebar, 48px top bar, banner stack, content.
// The page never scrolls as a whole; each column scrolls on its own.
import { version as consoleVersion } from '../../package.json';
import { onlineManager, useQueryClient } from '@tanstack/react-query';
import {
  ChevronsLeft,
  ChevronsRight,
  CircleUser,
  Keyboard,
  LogOut,
  Menu,
  Monitor,
  Moon,
  Search,
  Sun,
} from 'lucide-react';
import * as React from 'react';
import { Link, NavLink, Outlet, useLocation } from 'react-router';
import { StatusIcon } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuSeparator,
  DropdownMenuShortcut,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu';
import { Kbd } from '@/components/ui/kbd';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/ui/popover';
import { Sheet, SheetContent, SheetTitle } from '@/components/ui/sheet';
import { Tooltip } from '@/components/ui/tooltip';
import { useApprovals, useFactoryEvents } from '@/data/factory';
import { useGatewayProviders, useQueueStats } from '@/data/ops';
import { cn } from '@/lib/cn';
import { connection, useConnection } from '@/lib/connection';
import { relativeTime } from '@/lib/format';
import { useMediaQuery } from '@/lib/hooks';
import { registerLiveRegion } from '@/lib/live-region';
import { setPrefs, usePrefs } from '@/lib/prefs';
import { providerHealth } from '@/features/gateway/health';
import { useCrumbsValue } from './breadcrumbs';
import { CommandPalette } from './command-palette';
import { ConsoleMark } from './mark';
import { navGroups, type NavItem } from './nav';
import { useSession, useSignOut } from './session';
import { ShortcutsDialog, useGlobalShortcuts } from './shortcuts';

const isMac = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform);
export const modKey = isMac ? '⌘' : 'Ctrl';

interface Counts {
  [id: string]: { value: number; tone?: 'danger' | 'warn'; label?: string } | undefined;
}

function useNavCounts(): Counts {
  const stats = useQueueStats();
  const approvals = useApprovals('pending');
  const providers = useGatewayProviders();
  const dlq = stats.data?.dlq_size ?? 0;
  const pending = approvals.data?.length ?? 0;
  const down = (providers.data ?? []).filter((p) => {
    const h = providerHealth(p).value;
    return h === 'down' || h === 'degraded' || h === 'cooling';
  }).length;
  return {
    queues: dlq ? { value: dlq, tone: 'danger', label: `${dlq} dead letters` } : undefined,
    approvals: pending ? { value: pending, tone: 'warn', label: `${pending} approvals waiting` } : undefined,
    gateway: down ? { value: down, tone: 'warn', label: `${down} providers degraded or down` } : undefined,
  };
}

function SidebarItem({ item, collapsed, count, onNavigate }: { item: NavItem; collapsed: boolean; count?: Counts[string]; onNavigate?: () => void }) {
  const Icon = item.icon;
  const link = (
    <NavLink
      to={item.to}
      end={item.to === '/'}
      onClick={onNavigate}
      aria-label={collapsed ? (count?.label ? `${item.label}, ${count.label}` : item.label) : undefined}
      className={({ isActive }) =>
        cn(
          'relative flex h-sidebar-item items-center gap-2 rounded-lg px-2 text-sm font-medium text-sidebar-foreground outline-none transition-colors duration-100 hover:bg-sidebar-accent focus-visible:ring-2 focus-visible:ring-sidebar-ring focus-visible:ring-inset',
          isActive && 'bg-sidebar-accent text-sidebar-accent-foreground before:absolute before:top-1.5 before:bottom-1.5 before:-left-2 before:w-0.5 before:rounded-full before:bg-sidebar-primary',
          collapsed && 'justify-center px-0',
        )
      }
    >
      <span className="relative">
        <Icon className="size-4 text-muted-foreground" strokeWidth={1.5} aria-hidden />
        {collapsed && count ? (
          <span className={cn('absolute -top-0.5 -right-0.5 size-1.5 rounded-full', count.tone === 'danger' ? 'bg-danger' : 'bg-warn')} aria-hidden />
        ) : null}
      </span>
      {!collapsed && <span className="truncate">{item.label}</span>}
      {!collapsed && count ? (
        <span className={cn('ml-auto flex items-center gap-1 text-xs tabular-nums', count.tone === 'danger' ? 'text-danger-text' : count.tone === 'warn' ? 'text-warn-text' : 'text-muted-foreground')} aria-label={count.label}>
          {count.tone ? <span className={cn('size-1.5 rounded-full', count.tone === 'danger' ? 'bg-danger' : 'bg-warn')} aria-hidden /> : null}
          {count.value > 99 ? '99+' : count.value}
        </span>
      ) : null}
    </NavLink>
  );
  return collapsed ? (
    <Tooltip content={count ? `${item.label} · ${count.label}` : item.label} side="right">
      {link}
    </Tooltip>
  ) : (
    link
  );
}

function SidebarNav({ collapsed, onNavigate }: { collapsed: boolean; onNavigate?: () => void }) {
  const counts = useNavCounts();
  return (
    <nav aria-label="Main" className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-2 py-2">
      {navGroups.map((g) => (
        <div key={g.id} className="flex flex-col gap-0.5">
          {!collapsed ? <div className="flex h-7 items-center px-2 text-xs font-medium text-muted-foreground">{g.label}</div> : <div className="mx-2 my-1 h-px bg-sidebar-border" />}
          {g.items.map((item) => (
            <SidebarItem key={item.id} item={item} collapsed={collapsed} count={counts[item.id]} onNavigate={onNavigate} />
          ))}
        </div>
      ))}
    </nav>
  );
}

function SidebarHeader({ collapsed }: { collapsed: boolean }) {
  return (
    <div className={cn('flex h-12 shrink-0 items-center gap-2 border-b border-sidebar-border px-4', collapsed && 'justify-center px-0')}>
      <Link to="/" className="flex items-center gap-2 rounded-md outline-none focus-visible:ring-2 focus-visible:ring-sidebar-ring" aria-label="GoFlow Console, Overview">
        <ConsoleMark />
        {!collapsed && <span className="text-sm font-semibold">GoFlow Console</span>}
      </Link>
    </div>
  );
}

function Sidebar() {
  const prefs = usePrefs();
  const collapsed = prefs.sidebarCollapsed;
  return (
    <aside
      data-gf="sidebar"
      aria-label="Sidebar"
      className={cn('relative z-30 hidden h-dvh shrink-0 flex-col border-r border-sidebar-border bg-sidebar text-sidebar-foreground md:flex', collapsed ? 'w-14' : 'w-60')}
    >
      <SidebarHeader collapsed={collapsed} />
      <SidebarNav collapsed={collapsed} />
      <div className={cn('flex h-10 shrink-0 items-center justify-between border-t border-sidebar-border px-3', collapsed && 'justify-center px-0')}>
        {!collapsed && <span className="text-2xs text-subtle-foreground">Console {consoleVersion}</span>}
        <Tooltip content={`${collapsed ? 'Expand' : 'Collapse'} sidebar (${modKey} \\)`} side="right">
          <Button variant="ghost" size="icon-sm" aria-label={collapsed ? 'Expand sidebar' : 'Collapse sidebar'} onClick={() => setPrefs({ sidebarCollapsed: !collapsed })}>
            {collapsed ? <ChevronsRight /> : <ChevronsLeft />}
          </Button>
        </Tooltip>
      </div>
    </aside>
  );
}

function MobileSidebar({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  return (
    <Sheet open={open} onOpenChange={onOpenChange}>
      <SheetContent side="left" width={240} className="bg-sidebar p-0" aria-describedby={undefined}>
        <SheetTitle className="sr-only">Navigation</SheetTitle>
        <SidebarHeader collapsed={false} />
        <SidebarNav collapsed={false} onNavigate={() => onOpenChange(false)} />
      </SheetContent>
    </Sheet>
  );
}

function Breadcrumbs() {
  const crumbs = useCrumbsValue();
  const narrow = useMediaQuery('(max-width: 767px)');
  const shown = narrow ? crumbs.slice(-1) : crumbs;
  return (
    <nav aria-label="Location" className="min-w-0 flex-1">
      <ol className="flex min-w-0 items-center gap-1.5 text-sm">
        {shown.map((c, i) => {
          const last = i === shown.length - 1;
          return (
            <li key={`${c.label}-${i}`} className={cn('flex min-w-0 items-center gap-1.5', !last && 'shrink-0')}>
              {i > 0 && (
                <span className="text-subtle-foreground" aria-hidden>
                  /
                </span>
              )}
              {last || !c.to ? (
                <span aria-current={last ? 'page' : undefined} className={cn('truncate', last ? 'font-medium text-foreground' : 'text-muted-foreground', c.mono && 'font-mono text-xs')}>
                  {c.label}
                </span>
              ) : (
                <Link to={c.to} className={cn('truncate rounded-sm text-muted-foreground outline-none hover:text-foreground focus-visible:ring-2 focus-visible:ring-ring', c.mono && 'font-mono text-xs')}>
                  {c.label}
                </Link>
              )}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

function ConnectionPill() {
  const c = useConnection();
  const map = {
    live: { glyph: 'live' as const, tone: 'success' as const, label: 'Live' },
    reconnecting: { glyph: 'pie-2' as const, tone: 'warn' as const, label: 'Reconnecting' },
    paused: { glyph: 'pause' as const, tone: 'neutral' as const, label: 'Paused' },
    offline: { glyph: 'x' as const, tone: 'danger' as const, label: 'Offline' },
  }[c.state];
  const qc = useQueryClient();
  return (
    <Popover>
      <PopoverTrigger asChild>
        <button
          type="button"
          className="inline-flex h-7 items-center gap-1.5 rounded-lg px-2 text-xs text-muted-foreground outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring"
          aria-label={`Connection: ${map.label}`}
        >
          <StatusIcon glyph={map.glyph} tone={map.tone} size={14} />
          <span className="hidden sm:inline">{map.label}</span>
        </button>
      </PopoverTrigger>
      <PopoverContent align="end" className="flex w-64 flex-col gap-3">
        <div className="text-sm font-medium">{map.label}</div>
        <p className="text-xs text-muted-foreground">
          {c.lastOkAt ? `Last answer from the server ${relativeTime(c.lastOkAt) ?? 'just now'}.` : 'No answer from the server yet.'}{' '}
          {c.state === 'paused' ? 'Live updates are paused.' : 'Screens refresh every few seconds and stream live traces.'}
        </p>
        <div className="flex gap-2">
          <Button
            size="sm"
            variant="outline"
            onClick={() => {
              connection.reset();
              onlineManager.setOnline(true);
              void qc.invalidateQueries();
            }}
          >
            Reconnect
          </Button>
          <Button
            size="sm"
            variant="ghost"
            onClick={() => {
              const paused = !connection.isPaused();
              connection.setPaused(paused);
              // Offline in TanStack Query terms pauses every refetch until resumed.
              onlineManager.setOnline(!paused);
              if (!paused) void qc.invalidateQueries();
            }}
          >
            {c.state === 'paused' ? 'Resume live updates' : 'Pause live updates'}
          </Button>
        </div>
      </PopoverContent>
    </Popover>
  );
}

function AccountMenu({ onShortcuts }: { onShortcuts: () => void }) {
  const prefs = usePrefs();
  const session = useSession();
  const signOut = useSignOut();
  const passwordMode = session.data?.mode === 'password';
  return (
    <DropdownMenu>
      <Tooltip content="Account and display">
        <DropdownMenuTrigger asChild>
          <Button variant="ghost" size="icon-sm" aria-label="Account and display">
            <CircleUser />
          </Button>
        </DropdownMenuTrigger>
      </Tooltip>
      <DropdownMenuContent align="end" className="w-60">
        <DropdownMenuLabel>{prefs.displayName || 'Console operator'}</DropdownMenuLabel>
        <DropdownMenuSeparator />
        <DropdownMenuLabel>Theme</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={prefs.theme} onValueChange={(v) => setPrefs({ theme: v as typeof prefs.theme })}>
          <DropdownMenuRadioItem value="light">
            <Sun /> Light
          </DropdownMenuRadioItem>
          <DropdownMenuRadioItem value="dark">
            <Moon /> Dark
          </DropdownMenuRadioItem>
          <DropdownMenuRadioItem value="system">
            <Monitor /> System
          </DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <DropdownMenuLabel>Density</DropdownMenuLabel>
        <DropdownMenuRadioGroup value={prefs.density} onValueChange={(v) => setPrefs({ density: v as typeof prefs.density })}>
          <DropdownMenuRadioItem value="comfortable">Comfortable</DropdownMenuRadioItem>
          <DropdownMenuRadioItem value="compact">Compact</DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>
        <DropdownMenuSeparator />
        <DropdownMenuCheckboxItem checked={prefs.reduceMotion} onCheckedChange={(v) => setPrefs({ reduceMotion: v === true })}>
          Reduce motion
        </DropdownMenuCheckboxItem>
        <DropdownMenuItem onSelect={onShortcuts}>
          <Keyboard /> Keyboard shortcuts <DropdownMenuShortcut>?</DropdownMenuShortcut>
        </DropdownMenuItem>
        {passwordMode ? (
          <>
            <DropdownMenuSeparator />
            <DropdownMenuItem onSelect={() => signOut.mutate()}>
              <LogOut /> Sign out
            </DropdownMenuItem>
          </>
        ) : null}
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function TopBar({ onMenu, onSearch, onShortcuts }: { onMenu: () => void; onSearch: () => void; onShortcuts: () => void }) {
  const prefs = usePrefs();
  return (
    <header className="z-40 flex h-12 shrink-0 items-center gap-2 border-b border-border bg-background px-3 md:px-4">
      <Button variant="ghost" size="icon-sm" className="md:hidden" aria-label="Open navigation" onClick={onMenu}>
        <Menu />
      </Button>
      {prefs.sidebarCollapsed ? <span className="hidden md:block" /> : null}
      <Breadcrumbs />
      <button
        type="button"
        onClick={onSearch}
        aria-label="Search… and commands"
        className="hidden h-7 w-56 items-center gap-2 rounded-lg border border-border bg-background px-2 text-sm text-subtle-foreground outline-none transition-colors duration-100 hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring lg:flex"
      >
        <Search className="size-3.5" strokeWidth={1.5} aria-hidden />
        <span className="flex-1 text-left">Search…</span>
        <Kbd>{modKey} K</Kbd>
      </button>
      <Tooltip content={`Search (${modKey} K)`}>
        <Button variant="ghost" size="icon-sm" className="lg:hidden" aria-label="Search and commands" onClick={onSearch}>
          <Search />
        </Button>
      </Tooltip>
      <ConnectionPill />
      <AccountMenu onShortcuts={onShortcuts} />
    </header>
  );
}

function Banner({ tone, children, actions, role = 'status' }: { tone: 'danger' | 'warn' | 'info'; children: React.ReactNode; actions?: React.ReactNode; role?: 'status' | 'alert' }) {
  const bg = tone === 'danger' ? 'bg-danger-subtle' : tone === 'warn' ? 'bg-warn-subtle' : 'bg-info-subtle';
  return (
    <div role={role} data-gf="banner" className={cn('flex min-h-10 shrink-0 items-center gap-2 border-b border-border px-4 py-2', bg)}>
      <StatusIcon glyph={tone === 'danger' ? 'x' : 'alert'} tone={tone} size={16} />
      <p className="min-w-0 flex-1 text-sm text-foreground">{children}</p>
      {actions}
    </div>
  );
}

function BannerStack() {
  const session = useSession();
  const conn = useConnection();
  const signOut = useSignOut();
  const banners: React.ReactNode[] = [];
  if (conn.state === 'offline') {
    banners.push(
      <Banner key="offline" tone="danger" role="alert">
        The GoFlow server isn't answering. The console keeps trying; what you see may be out of date.
      </Banner>,
    );
  }
  if (session.data?.mode === 'off') {
    banners.push(
      <Banner key="auth-off" tone="warn">
        Console authentication is off (<span className="font-mono text-xs">GOFLOW_CONSOLE_AUTH=off</span>). Anyone who can reach this server can operate it. Set a
        password to protect it.
      </Banner>,
    );
  }
  if (conn.unauthorized > 0 && session.data?.mode === 'password') {
    banners.push(
      <Banner
        key="unauth"
        tone="warn"
        actions={
          <Button size="sm" variant="outline" onClick={() => signOut.mutate()}>
            Sign in again
          </Button>
        }
      >
        The API refused this console session. Sign in again; if it keeps happening, the server isn't accepting console sessions on /api.
      </Banner>,
    );
  }
  if (!banners.length) return null;
  return <div className="flex shrink-0 flex-col">{banners.slice(0, 3)}</div>;
}

export function Shell() {
  const [mobileNav, setMobileNav] = React.useState(false);
  const [palette, setPalette] = React.useState(false);
  const [shortcuts, setShortcuts] = React.useState(false);
  const location = useLocation();
  useFactoryEvents(true);
  useGlobalShortcuts({ openPalette: () => setPalette(true), openShortcuts: () => setShortcuts(true) });

  // Focus moves to the page title on navigation, for screen readers and keyboard users.
  const first = React.useRef(true);
  React.useEffect(() => {
    if (first.current) {
      first.current = false;
      return;
    }
    const t = setTimeout(() => document.getElementById('page-title')?.focus({ preventScroll: true }), 50);
    return () => clearTimeout(t);
  }, [location.pathname]);

  return (
    <div className="flex h-dvh w-full overflow-hidden bg-background">
      <a
        href="#content"
        className="sr-only z-90 rounded-lg bg-primary px-3 py-2 text-sm text-primary-foreground focus:not-sr-only focus:fixed focus:top-2 focus:left-2"
        onClick={(e) => {
          e.preventDefault();
          document.getElementById('content')?.focus();
        }}
      >
        Skip to content
      </a>
      <Sidebar />
      <MobileSidebar open={mobileNav} onOpenChange={setMobileNav} />
      <div className="flex min-w-0 flex-1 flex-col">
        <TopBar onMenu={() => setMobileNav(true)} onSearch={() => setPalette(true)} onShortcuts={() => setShortcuts(true)} />
        <BannerStack />
        <main id="content" tabIndex={-1} className="min-h-0 flex-1 overflow-hidden outline-none">
          <Outlet />
        </main>
      </div>
      <CommandPalette open={palette} onOpenChange={setPalette} onShortcuts={() => setShortcuts(true)} />
      <ShortcutsDialog open={shortcuts} onOpenChange={setShortcuts} />
      <div ref={registerLiveRegion} aria-live="polite" role="status" className="sr-only" />
    </div>
  );
}

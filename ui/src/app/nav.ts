// The console's screens, in sidebar order. Used by the sidebar,
// the command palette, the `g` shortcuts and the breadcrumbs.
import {
  Bot, Terminal, Brain, MessagesSquare, Plug,
  ChartGantt,
  CircleCheckBig,
  FolderKanban,
  Layers,
  LayoutDashboard,
  Rocket,
  Settings,
  Timer,
  Waypoints,
  Workflow,
  Wrench,
  type LucideIcon,
} from 'lucide-react';

export interface NavItem {
  id: string;
  label: string;
  to: string;
  icon: LucideIcon;
  /** Second key after `g`. */
  goKey?: string;
  description: string;
}

export interface NavGroup {
  id: string;
  label: string;
  items: NavItem[];
}

export const navGroups: NavGroup[] = [
  {
    id: 'ops',
    label: 'Operate',
    items: [
      { id: 'overview', label: 'Overview', to: '/', icon: LayoutDashboard, goKey: 'o', description: 'Health, throughput, failures and what is running now.' },
      { id: 'traces', label: 'Traces', to: '/traces', icon: ChartGantt, goKey: 't', description: 'Every run as a tree of spans, end to end.' },
      { id: 'workflows', label: 'Workflows', to: '/workflows', icon: Workflow, goKey: 'w', description: 'Workflow runs, their steps and signals.' },
      { id: 'queues', label: 'Queues', to: '/queues', icon: Layers, goKey: 'q', description: 'Jobs, dead letters and scheduled jobs.' },
      { id: 'automations', label: 'Automations', to: '/automations', icon: Timer, goKey: 'u', description: 'Schedules, webhooks and Connect triggers.' },
      { id: 'agents', label: 'Agents', to: '/agents', icon: Bot, goKey: 'a', description: 'Managed agents and live runs.' },
      { id: 'tools', label: 'Tools', to: '/tools', icon: Wrench, goKey: 'l', description: 'Tool catalog, custom tools and MCP servers.' },
      { id: 'gateway', label: 'Gateway', to: '/gateway', icon: Waypoints, goKey: 'y', description: 'Model providers, latency and estimated cost.' },
      { id: 'workflow-kit', label: 'Workflow Kit', to: '/workflow-kit', icon: Workflow, goKey: 'k', description: "Your users' workflows and runs, by tenant." },
    ],
  },
  {
    id:'runtime', label:'Develop', items:[
      { id:'harness', label:'Coding Harness', to:'/harness', icon:Terminal, description:'Open Coding Harness.' },
      { id:'memory', label:'Memory', to:'/memory', icon:Brain, description:'Open Memory.' },
      { id:'workspace', label:'Workspace', to:'/workspace', icon:MessagesSquare, description:'Open Workspace.' },
      { id:'connect', label:'Connect', to:'/connect', icon:Plug, description:'Open Connect.' },
    ],
  },
  {
    id: 'factory',
    label: 'Factory',
    items: [
      { id: 'projects', label: 'Projects', to: '/factory/projects', icon: FolderKanban, goKey: 'p', description: 'Projects, their repositories and work orders.' },
      { id: 'missions', label: 'Missions', to: '/factory/missions', icon: Rocket, goKey: 'm', description: 'Missions as a board, a list and a timeline.' },
      { id: 'approvals', label: 'Approvals', to: '/factory/approvals', icon: CircleCheckBig, goKey: 'v', description: 'Decisions waiting on a person.' },
    ],
  },
  {
    id: 'admin',
    label: 'Admin',
    items: [{ id: 'settings', label: 'Settings', to: '/settings', icon: Settings, goKey: 's', description: 'Server settings and console preferences.' }],
  },
];

export const navItems: NavItem[] = navGroups.flatMap((g) => g.items);

export function navItemFor(pathname: string): NavItem | undefined {
  const path = pathname.replace(/\/+$/, '') || '/';
  if (path === '/') return navItems[0];
  return [...navItems].filter((i) => i.to !== '/').sort((a, b) => b.to.length - a.to.length).find((i) => path === i.to || path.startsWith(`${i.to}/`));
}

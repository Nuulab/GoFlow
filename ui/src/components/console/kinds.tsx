import { Bot, Cog, Cpu, Globe, Layers, ListChecks, Milestone, Rocket, Workflow, Wrench, type LucideIcon } from 'lucide-react';
import { cn } from '@/lib/cn';

export const spanKinds = ['workflow', 'step', 'job', 'agent', 'llm', 'tool', 'http', 'mission', 'stage', 'internal'] as const;

export const kindMeta: Record<string, { icon: LucideIcon; label: string }> = {
  workflow: { icon: Workflow, label: 'Workflow' },
  step: { icon: ListChecks, label: 'Step' },
  job: { icon: Layers, label: 'Job' },
  agent: { icon: Bot, label: 'Agent' },
  llm: { icon: Cpu, label: 'Model call' },
  tool: { icon: Wrench, label: 'Tool' },
  http: { icon: Globe, label: 'HTTP request' },
  mission: { icon: Rocket, label: 'Mission' },
  stage: { icon: Milestone, label: 'Stage' },
  internal: { icon: Cog, label: 'Internal' },
};

export function KindIcon({ kind, className, label }: { kind: string; className?: string; label?: boolean }) {
  const m = kindMeta[kind] ?? kindMeta.internal!;
  const Icon = m.icon;
  return (
    <Icon
      size={14}
      strokeWidth={1.5}
      className={cn('shrink-0 text-muted-foreground', className)}
      aria-hidden={label ? undefined : true}
      aria-label={label ? m.label : undefined}
      role={label ? 'img' : undefined}
    />
  );
}

export function kindLabel(kind: string): string {
  return kindMeta[kind]?.label ?? kind;
}

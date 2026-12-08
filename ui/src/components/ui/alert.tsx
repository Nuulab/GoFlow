import * as React from 'react';
import { StatusIcon } from '@/components/console/status';
import { cn } from '@/lib/cn';
import { tonePill, type Tone } from '@/status/status-map';

const glyphFor: Record<Tone, 'alert' | 'x' | 'check' | 'unknown' | 'ring'> = {
  danger: 'x',
  warn: 'alert',
  success: 'check',
  info: 'alert',
  neutral: 'unknown',
  muted: 'ring',
};

/** Inline alert: tone tint, glyph, a title and a description; never icon-only. */
export function Alert({
  tone = 'neutral',
  title,
  children,
  actions,
  className,
  role,
}: {
  tone?: Tone;
  title: React.ReactNode;
  children?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
  role?: 'alert' | 'status';
}) {
  return (
    <div role={role} className={cn('flex items-start gap-2 rounded-lg border border-border p-3', tonePill[tone].split(' ')[0], className)}>
      <StatusIcon glyph={glyphFor[tone]} tone={tone} size={16} className="mt-0.5" />
      <div className="flex min-w-0 flex-1 flex-col gap-0.5">
        <div className="text-sm font-medium text-foreground">{title}</div>
        {children ? <div className="text-sm text-foreground">{children}</div> : null}
      </div>
      {actions ? <div className="flex shrink-0 items-center gap-2">{actions}</div> : null}
    </div>
  );
}

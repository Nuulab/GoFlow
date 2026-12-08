import * as React from 'react';
import { cn } from '@/lib/cn';

// Card: no shadow, hairline border, 16px padding.
export function Card({ className, ...props }: React.ComponentProps<'div'>) {
  return <div data-slot="card" className={cn('rounded-lg border border-border bg-card p-4 text-card-foreground', className)} {...props} />;
}

export function CardTitle({ className, as: As = 'h3', ...props }: React.ComponentProps<'h3'> & { as?: 'h2' | 'h3' }) {
  return <As data-slot="card-title" className={cn('text-md font-semibold', className)} {...props} />;
}

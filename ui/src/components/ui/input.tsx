import * as React from 'react';
import { cn } from '@/lib/cn';

export const inputClass =
  'flex h-8 w-full min-w-0 rounded-lg border border-input bg-background px-2 text-sm text-foreground placeholder:text-subtle-foreground outline-none transition-colors duration-100 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:cursor-not-allowed disabled:opacity-50 aria-invalid:border-danger';

export function Input({ className, type, ...props }: React.ComponentProps<'input'>) {
  return <input type={type} data-slot="input" className={cn(inputClass, className)} {...props} />;
}

export function Textarea({ className, ...props }: React.ComponentProps<'textarea'>) {
  return <textarea data-slot="textarea" className={cn(inputClass, 'h-auto min-h-20 py-1.5', className)} {...props} />;
}

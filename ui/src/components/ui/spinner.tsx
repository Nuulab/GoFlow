import { LoaderCircle } from 'lucide-react';
import { cn } from '@/lib/cn';

export function Spinner({ className, label, ...rest }: { className?: string; label?: string; 'data-spinner'?: boolean }) {
  return (
    <LoaderCircle
      {...rest}
      role={label ? 'status' : undefined}
      aria-label={label}
      aria-hidden={label ? undefined : true}
      strokeWidth={1.5}
      className={cn('size-3.5 animate-spin text-current', className)}
    />
  );
}

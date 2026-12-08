import * as React from 'react';
import { cn } from '@/lib/cn';

// Tables: sticky 32px header, --row-h rows, hairlines, 12px cell padding.
export function Table({ className, ...props }: React.ComponentProps<'table'>) {
  return <table data-slot="table" className={cn('w-full caption-bottom border-separate border-spacing-0 text-sm', className)} {...props} />;
}
export function TableHeader({ className, ...props }: React.ComponentProps<'thead'>) {
  return <thead className={cn('sticky top-0 z-10 bg-background', className)} {...props} />;
}
export function TableBody(props: React.ComponentProps<'tbody'>) {
  return <tbody {...props} />;
}
export function TableRow({ className, ...props }: React.ComponentProps<'tr'>) {
  return <tr className={cn('group/row transition-colors duration-100', className)} {...props} />;
}
export function TableHead({ className, ...props }: React.ComponentProps<'th'>) {
  return (
    <th
      scope="col"
      className={cn('h-table-head border-b border-border px-3 text-left align-middle text-xs font-medium whitespace-nowrap text-muted-foreground', className)}
      {...props}
    />
  );
}
export function TableCell({ className, ...props }: React.ComponentProps<'td'>) {
  return <td className={cn('h-row border-b border-border px-3 align-middle', className)} {...props} />;
}

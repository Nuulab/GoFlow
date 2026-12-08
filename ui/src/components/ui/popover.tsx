import { Popover as P } from 'radix-ui';
import * as React from 'react';
import { cn } from '@/lib/cn';

export const Popover = P.Root;
export const PopoverTrigger = P.Trigger;
export const PopoverAnchor = P.Anchor;

export function PopoverContent({ className, align = 'start', sideOffset = 4, ...props }: React.ComponentProps<typeof P.Content>) {
  return (
    <P.Portal>
      <P.Content
        align={align}
        sideOffset={sideOffset}
        collisionPadding={8}
        className={cn('z-60 w-72 rounded-lg border border-border bg-popover p-3 text-popover-foreground shadow-1 outline-none', className)}
        {...props}
      />
    </P.Portal>
  );
}

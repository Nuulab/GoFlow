import { Tooltip as T } from 'radix-ui';
import * as React from 'react';
import { cn } from '@/lib/cn';

// Tooltip: --tooltip fill, text-xs, 400ms delay, also on focus.
export const TooltipProvider = ({ children }: { children: React.ReactNode }) => (
  <T.Provider delayDuration={400} skipDelayDuration={200}>
    {children}
  </T.Provider>
);

export function Tooltip({
  content,
  children,
  side = 'top',
  asChild = true,
}: {
  content: React.ReactNode;
  children: React.ReactNode;
  side?: 'top' | 'right' | 'bottom' | 'left';
  asChild?: boolean;
}) {
  if (content === null || content === undefined || content === '') return <>{children}</>;
  return (
    <T.Root>
      <T.Trigger asChild={asChild}>{children}</T.Trigger>
      <T.Portal>
        <T.Content
          side={side}
          sideOffset={6}
          collisionPadding={8}
          className={cn('z-80 max-w-[280px] rounded-md bg-tooltip px-2 py-1 text-xs text-tooltip-foreground shadow-1')}
        >
          {content}
        </T.Content>
      </T.Portal>
    </T.Root>
  );
}

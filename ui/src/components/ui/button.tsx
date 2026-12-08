import { cva, type VariantProps } from 'class-variance-authority';
import { Slot } from 'radix-ui';
import * as React from 'react';
import { cn } from '@/lib/cn';
import { Spinner } from './spinner';

// shadcn Button with the console's sizes and a solid focus ring.
export const buttonVariants = cva(
  "inline-flex shrink-0 items-center justify-center gap-1.5 whitespace-nowrap rounded-lg text-sm font-medium transition-colors duration-100 outline-none focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-offset-2 focus-visible:ring-offset-background disabled:pointer-events-none disabled:opacity-50 aria-disabled:cursor-not-allowed aria-disabled:opacity-50 [&_svg]:pointer-events-none [&_svg]:shrink-0",
  {
    variants: {
      variant: {
        default: 'bg-primary text-primary-foreground hover:bg-primary/90',
        secondary: 'bg-secondary text-secondary-foreground hover:bg-accent border border-transparent dark:hover:bg-secondary/70',
        outline: 'border border-border bg-background text-foreground hover:bg-accent',
        ghost: 'text-foreground hover:bg-accent hover:text-accent-foreground',
        destructive: 'bg-destructive text-destructive-foreground hover:bg-destructive/90',
        link: 'h-auto px-0 text-primary-text underline-offset-2 hover:underline',
      },
      size: {
        xs: 'h-6 rounded-md px-2 text-xs [&_svg]:size-3.5',
        sm: 'h-7 px-2.5 [&_svg]:size-3.5',
        default: 'h-8 px-3 [&_svg]:size-4',
        lg: 'h-9 px-4 [&_svg]:size-4',
        icon: 'size-8 [&_svg]:size-4',
        'icon-sm': 'size-7 [&_svg]:size-4',
        'icon-xs': 'size-6 rounded-md [&_svg]:size-3.5',
      },
    },
    defaultVariants: { variant: 'default', size: 'default' },
  },
);

export interface ButtonProps extends React.ComponentProps<'button'>, VariantProps<typeof buttonVariants> {
  asChild?: boolean;
  /** In flight: a spinner replaces the icon, the label stays, clicks are ignored. */
  loading?: boolean;
}

export function Button({ className, variant, size, asChild = false, loading, children, onClick, ...props }: ButtonProps) {
  const Comp = asChild ? Slot.Root : 'button';
  return (
    <Comp
      data-slot="button"
      className={cn(buttonVariants({ variant, size, className }), loading && '[&>svg:not([data-spinner])]:hidden')}
      aria-busy={loading || undefined}
      onClick={loading ? (e: React.MouseEvent<HTMLButtonElement>) => e.preventDefault() : onClick}
      {...props}
    >
      {asChild ? (
        children
      ) : (
        <>
          {loading ? <Spinner data-spinner /> : null}
          {children}
        </>
      )}
    </Comp>
  );
}

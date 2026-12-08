import { Toaster as Sonner } from 'sonner';

// Toasts: bottom right, 360px, popover surface, polite.
export function Toaster({ theme }: { theme: 'light' | 'dark' }) {
  return (
    <Sonner
      theme={theme}
      position="bottom-right"
      visibleToasts={3}
      offset={16}
      gap={8}
      toastOptions={{
        classNames: {
          toast: 'w-[360px] !rounded-lg !border !border-border !bg-popover !text-popover-foreground !shadow-1 !text-sm',
          title: '!text-sm !font-medium',
          description: '!text-xs !text-muted-foreground',
          actionButton: '!h-6 !rounded-md !bg-primary !px-2 !text-xs !text-primary-foreground',
        },
      }}
    />
  );
}

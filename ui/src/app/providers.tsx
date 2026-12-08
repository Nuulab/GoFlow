import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { MotionConfig } from 'motion/react';
import * as React from 'react';
import { Toaster } from '@/components/ui/sonner';
import { TooltipProvider } from '@/components/ui/tooltip';
import { isApiError } from '@/lib/api';
import { applyPrefs, resolvedTheme, usePrefs, watchSystemTheme } from '@/lib/prefs';
import { CrumbsProvider } from './breadcrumbs';

export function createQueryClient() {
  return new QueryClient({
    defaultOptions: {
      queries: {
        staleTime: 2_000,
        refetchOnWindowFocus: true,
        // Client errors (404, 401, 501…) are answers, not glitches: don't retry them.
        retry: (count, err) => (isApiError(err) && err.status >= 400 && err.status < 500) || (isApiError(err) && err.status === 501) ? false : count < 2,
      },
      mutations: { retry: false },
    },
  });
}

export function Providers({ children, client }: { children: React.ReactNode; client?: QueryClient }) {
  const [qc] = React.useState(() => client ?? createQueryClient());
  const prefs = usePrefs();
  const [, force] = React.useReducer((x: number) => x + 1, 0);
  React.useEffect(() => applyPrefs(prefs), [prefs]);
  React.useEffect(() => watchSystemTheme(force), []);
  return (
    <QueryClientProvider client={qc}>
      <MotionConfig reducedMotion={prefs.reduceMotion ? 'always' : 'user'}>
        <TooltipProvider>
          <CrumbsProvider>{children}</CrumbsProvider>
          <Toaster theme={resolvedTheme(prefs)} />
        </TooltipProvider>
      </MotionConfig>
    </QueryClientProvider>
  );
}

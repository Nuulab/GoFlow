// Empty, loading, error and "not enabled" states.
import type { UseQueryResult } from '@tanstack/react-query';
import { Lock, Plug, SearchX, type LucideIcon } from 'lucide-react';
import * as React from 'react';
import { Alert } from '@/components/ui/alert';
import { Button } from '@/components/ui/button';
import { Skeleton } from '@/components/ui/skeleton';
import { errorMessage, isApiError, isUnavailable } from '@/lib/api';
import { cn } from '@/lib/cn';
import { clockTime } from '@/lib/format';
import { useDelayed } from '@/lib/hooks';

/** Empty: 96px from the top, a 20px icon, one line, one action. */
export function EmptyState({
  icon: Icon,
  children,
  action,
  className,
  detail,
}: {
  icon: LucideIcon;
  children: React.ReactNode;
  action?: React.ReactNode;
  detail?: React.ReactNode;
  className?: string;
}) {
  return (
    <div data-gf="empty" className={cn('flex flex-col items-center gap-3 px-4 pt-24 pb-8 text-center', className)}>
      <Icon className="size-5 text-muted-foreground" strokeWidth={1.5} aria-hidden />
      <p className="max-w-[60ch] text-sm text-muted-foreground">{children}</p>
      {detail ? <div className="max-w-[72ch] text-xs text-muted-foreground">{detail}</div> : null}
      {action}
    </div>
  );
}

/** What the server must enable for a screen whose endpoint is missing. Never fakes data. */
export interface UnavailableInfo {
  /** "Traces", "the factory" … */
  what: string;
  /** One sentence on how to enable it. */
  enable: React.ReactNode;
}

export function UnavailableState({ info, error, compact }: { info: UnavailableInfo; error?: unknown; compact?: boolean }) {
  const path = isApiError(error) ? error.path.split('?')[0] : undefined;
  return (
    <EmptyState
      icon={Plug}
      className={compact ? 'pt-8' : undefined}
      detail={
        <>
          {info.enable}
          {path ? (
            <span className="mt-1 block">
              The console asked <code className="rounded-sm bg-muted px-1 font-mono">{path}</code>
              {isApiError(error) && error.status ? ` and got ${error.status}.` : '.'}
            </span>
          ) : null}
        </>
      }
    >
      {info.what} isn't available on this server.
    </EmptyState>
  );
}

export function ErrorState({ error, what, onRetry }: { error: unknown; what: string; onRetry?: () => void }) {
  if (isApiError(error) && error.status === 401) {
    return (
      <EmptyState icon={Lock} detail="The API did not accept the console session. The server must accept console sessions on /api, or the session has ended.">
        The server refused this request.
      </EmptyState>
    );
  }
  return (
    <div className="p-page">
      <Alert
        tone="danger"
        role="alert"
        title={`Couldn't load ${what}.`}
        actions={
          onRetry ? (
            <Button size="sm" variant="outline" onClick={onRetry}>
              Retry
            </Button>
          ) : undefined
        }
      >
        {errorMessage(error)}
      </Alert>
    </div>
  );
}

export function NotFoundState({ children }: { children: React.ReactNode }) {
  return <EmptyState icon={SearchX}>{children}</EmptyState>;
}

/** Skeleton rows the height of real rows, 3 to 8. */
export function SkeletonRows({ rows = 6, className }: { rows?: number; className?: string }) {
  return (
    <div aria-hidden className={cn('flex flex-col', className)}>
      {Array.from({ length: rows }, (_, i) => (
        <div key={i} className="flex h-row items-center gap-3 border-b border-border px-3">
          <Skeleton className="size-3.5 rounded-full" />
          <Skeleton className="h-3 w-24" />
          <Skeleton className="h-3 flex-1" style={{ maxWidth: `${40 + ((i * 17) % 40)}%` }} />
          <Skeleton className="h-3 w-16" />
        </div>
      ))}
    </div>
  );
}

/**
 * Renders a query's states in order: nothing for 300ms,
 * then skeletons; an error alert when there is no data; "not available" when
 * the endpoint is missing; a stale-data warning when a refresh failed; then the content.
 */
export function QueryState<T>({
  query,
  what,
  unavailable,
  notFound,
  skeleton,
  children,
}: {
  query: UseQueryResult<T>;
  what: string;
  unavailable?: UnavailableInfo;
  notFound?: React.ReactNode;
  skeleton?: React.ReactNode;
  children: (data: T) => React.ReactNode;
}) {
  const showSkeleton = useDelayed(query.isPending);
  if (query.isPending) return showSkeleton ? <>{skeleton ?? <SkeletonRows />}</> : null;
  if (query.isError && query.data === undefined) {
    if (isUnavailable(query.error) && unavailable) return <UnavailableState info={unavailable} error={query.error} />;
    if (isApiError(query.error) && query.error.notFound && notFound) return <NotFoundState>{notFound}</NotFoundState>;
    return <ErrorState error={query.error} what={what} onRetry={() => void query.refetch()} />;
  }
  return (
    <>
      {query.isError && query.data !== undefined ? (
        <div className="px-page pt-3">
          <Alert
            tone="warn"
            title={`Couldn't refresh ${what}. ${errorMessage(query.error)}`}
            actions={
              <Button size="sm" variant="outline" onClick={() => void query.refetch()}>
                Retry
              </Button>
            }
          >
            Showing what was loaded at {clockTime(query.dataUpdatedAt) ?? 'an earlier time'}.
          </Alert>
        </div>
      ) : null}
      {children(query.data as T)}
    </>
  );
}

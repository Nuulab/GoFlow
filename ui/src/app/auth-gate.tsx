// Full-screen notices: sign-in, the locked console and an
// unreachable server. A centred 400px card, the mark, a heading, one
// paragraph and one primary button. No sidebar or top bar.
import { LockKeyhole } from 'lucide-react';
import * as React from 'react';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { Label } from '@/components/ui/label';
import { Spinner } from '@/components/ui/spinner';
import { errorMessage, isApiError } from '@/lib/api';
import { useDocumentTitle } from './breadcrumbs';
import { useSession, useSignIn } from './session';
import { ConsoleMark } from './mark';

function Notice({ title, children }: { title: string; children: React.ReactNode }) {
  useDocumentTitle(title);
  return (
    <main id="content" className="flex min-h-dvh items-center justify-center bg-background p-4">
      <div className="flex w-full max-w-[400px] flex-col gap-4 rounded-lg border border-border bg-card p-6">
        <div className="flex items-center gap-2">
          <ConsoleMark />
          <span className="text-sm font-semibold">GoFlow Console</span>
        </div>
        <h1 className="text-xl font-semibold tracking-tight">{title}</h1>
        {children}
      </div>
    </main>
  );
}

function SignIn() {
  const signIn = useSignIn();
  const [password, setPassword] = React.useState('');
  const err = signIn.error;
  const rateLimited = isApiError(err) && err.status === 429;
  return (
    <Notice title="Sign in to the console">
      <p className="text-sm text-muted-foreground">Enter the console password set in GOFLOW_CONSOLE_PASSWORD on this server.</p>
      <form
        className="flex flex-col gap-3"
        onSubmit={(e) => {
          e.preventDefault();
          if (password) signIn.mutate(password);
        }}
      >
        <div className="flex flex-col gap-1">
          <Label htmlFor="console-password">Password</Label>
          <Input
            id="console-password"
            type="password"
            autoComplete="current-password"
            autoFocus
            value={password}
            onChange={(e) => setPassword(e.target.value)}
            aria-invalid={err ? true : undefined}
            aria-describedby={err ? 'console-password-error' : undefined}
          />
          {err ? (
            <p id="console-password-error" role="alert" className="text-xs text-danger-text">
              {rateLimited
                ? 'Too many attempts from this address. Wait a few minutes, then try again.'
                : isApiError(err) && err.status === 401
                  ? 'That password is not right.'
                  : errorMessage(err)}
            </p>
          ) : null}
        </div>
        <Button type="submit" size="lg" loading={signIn.isPending} disabled={!password}>
          Sign in
        </Button>
      </form>
    </Notice>
  );
}

function Locked() {
  const session = useSession();
  return (
    <Notice title="The console is locked">
      <p className="text-sm text-muted-foreground">
        Set <code className="rounded-sm bg-muted px-1 font-mono text-xs">GOFLOW_CONSOLE_PASSWORD</code> to enable the console, then restart the server. To run
        without a password on a trusted network, set <code className="rounded-sm bg-muted px-1 font-mono text-xs">GOFLOW_CONSOLE_AUTH=off</code> instead.
      </p>
      <Button size="lg" variant="secondary" loading={session.isFetching} onClick={() => void session.refetch()}>
        <LockKeyhole />
        Check again
      </Button>
    </Notice>
  );
}

function Unreachable({ error, onRetry, retrying }: { error: unknown; onRetry: () => void; retrying: boolean }) {
  const missing = isApiError(error) && (error.notMounted || error.status === 404);
  return (
    <Notice title={missing ? 'The console API is not mounted' : "Couldn't reach the server"}>
      <p className="text-sm text-muted-foreground">
        {missing
          ? 'This server serves the console page but not /console/api/session. Mount pkg/console with console.Handler on /console/.'
          : `${errorMessage(error)} Check that the GoFlow server is running, then try again.`}
      </p>
      <Button size="lg" onClick={onRetry} loading={retrying}>
        Try again
      </Button>
    </Notice>
  );
}

export function AuthGate({ children }: { children: React.ReactNode }) {
  const session = useSession();
  if (session.isPending) {
    return (
      <div className="flex min-h-dvh items-center justify-center" aria-busy>
        <Spinner label="Loading the console" className="size-4 text-muted-foreground" />
      </div>
    );
  }
  if (session.isError || !session.data) {
    return <Unreachable error={session.error} onRetry={() => void session.refetch()} retrying={session.isFetching} />;
  }
  const s = session.data;
  if (s.mode === 'password' && !s.password_configured) return <Locked />;
  if (s.mode === 'password' && !s.authenticated) return <SignIn />;
  return <>{children}</>;
}

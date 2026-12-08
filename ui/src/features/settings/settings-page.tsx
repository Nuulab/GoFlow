// Settings: the server's runtime settings, this browser's console
// preferences, and the console session.
import * as React from 'react';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { useSession, useSignOut } from '@/app/session';
import { Page, PageBody, PageHeader } from '@/components/console/page';
import { QueryState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Input, Textarea } from '@/components/ui/input';
import { Field, Label } from '@/components/ui/label';
import { Switch } from '@/components/ui/switch';
import { Segmented } from '@/components/ui/toggle-group';
import { useServerSettings, useUpdateServerSettings } from '@/data/ops';
import { errorMessage } from '@/lib/api';
import { setPrefs, usePrefs } from '@/lib/prefs';
import type { ServerSettings } from '@/types/api';

function SettingsSection({ title, description, children }: { title: string; description: string; children: React.ReactNode }) {
  const id = `set-${title.toLowerCase().replace(/\W+/g, '-')}`;
  return (
    <section aria-labelledby={id} className="grid gap-4 border-b border-border py-6 first:pt-0 last:border-b-0 lg:grid-cols-[200px_minmax(0,560px)]">
      <div className="flex flex-col gap-1">
        <h2 id={id} className="text-md font-semibold">
          {title}
        </h2>
        <p className="text-xs text-muted-foreground">{description}</p>
      </div>
      <div className="flex flex-col gap-4">{children}</div>
    </section>
  );
}

function ServerSettingsForm({ settings }: { settings: ServerSettings }) {
  const update = useUpdateServerSettings();
  const [max, setMax] = React.useState(String(settings.max_iterations));
  const [timeout, setTimeoutS] = React.useState(String(settings.default_timeout));
  const [origins, setOrigins] = React.useState((settings.allowed_origins ?? []).join('\n'));
  const [verbose, setVerbose] = React.useState(settings.verbose_logging);
  const dirty = max !== String(settings.max_iterations) || timeout !== String(settings.default_timeout) || origins !== (settings.allowed_origins ?? []).join('\n') || verbose !== settings.verbose_logging;
  const maxErr = !/^\d+$/.test(max) || Number(max) < 1 ? 'Enter a whole number of 1 or more.' : null;
  const toErr = !(Number(timeout) > 0) ? 'Enter a number of seconds above 0.' : null;
  return (
    <form
      className="flex flex-col gap-4"
      onSubmit={(e) => {
        e.preventDefault();
        if (maxErr || toErr) return;
        update.mutate(
          { max_iterations: Number(max), default_timeout: Number(timeout), verbose_logging: verbose, allowed_origins: origins.split(/\s+/).filter(Boolean) },
          { onSuccess: () => toast.success('Saved server settings'), onError: (err) => toast.error("Couldn't save the settings", { description: errorMessage(err) }) },
        );
      }}
    >
      <Field label="Max iterations" htmlFor="s-max" help="Agent reasoning steps before a run gives up. Applies to agents created afterwards." error={maxErr}>
        <Input id="s-max" inputMode="numeric" value={max} onChange={(e) => setMax(e.target.value)} className="w-32 tabular-nums" aria-invalid={maxErr ? true : undefined} />
      </Field>
      <Field label="Default timeout" htmlFor="s-timeout" help="Seconds an agent run may take when the request sets none." error={toErr}>
        <div className="flex items-center gap-2">
          <Input id="s-timeout" inputMode="decimal" value={timeout} onChange={(e) => setTimeoutS(e.target.value)} className="w-32 tabular-nums" aria-invalid={toErr ? true : undefined} />
          <span className="text-sm text-muted-foreground">seconds</span>
        </div>
      </Field>
      <Field label="Allowed origins" htmlFor="s-origins" help="CORS origins, one per line. * allows any origin.">
        <Textarea id="s-origins" rows={3} value={origins} onChange={(e) => setOrigins(e.target.value)} className="font-mono text-xs" />
      </Field>
      <div className="flex items-center gap-3">
        <Switch id="s-verbose" checked={verbose} onCheckedChange={setVerbose} />
        <Label htmlFor="s-verbose" className="font-normal">
          Verbose logging
        </Label>
      </div>
      <div>
        <Button type="submit" size="sm" disabled={!dirty || !!maxErr || !!toErr} loading={update.isPending}>
          Save server settings
        </Button>
      </div>
    </form>
  );
}

export function SettingsPage() {
  useCrumbs([{ label: 'Settings' }]);
  const settings = useServerSettings();
  const prefs = usePrefs();
  const session = useSession();
  const signOut = useSignOut();
  const [name, setName] = React.useState(prefs.displayName);
  return (
    <Page>
      <PageHeader title="Settings" subtitle="Server settings apply to everyone; console preferences apply to this browser only." />
      <PageBody>
        <SettingsSection title="Server" description="Runtime settings held in the server's memory. They reset when it restarts.">
          <QueryState query={settings} what="server settings">
            {(s) => <ServerSettingsForm key={JSON.stringify(s)} settings={s} />}
          </QueryState>
        </SettingsSection>
        <SettingsSection title="Display" description="Stored in this browser.">
          <div className="flex flex-col gap-1">
            <Label>Theme</Label>
            <Segmented label="Theme" value={prefs.theme} onValueChange={(v) => setPrefs({ theme: v })} items={[{ value: 'light', label: 'Light' }, { value: 'dark', label: 'Dark' }, { value: 'system', label: 'System' }]} />
          </div>
          <div className="flex flex-col gap-1">
            <Label>Density</Label>
            <Segmented label="Density" value={prefs.density} onValueChange={(v) => setPrefs({ density: v })} items={[{ value: 'comfortable', label: 'Comfortable' }, { value: 'compact', label: 'Compact' }]} />
          </div>
          <div className="flex items-center gap-3">
            <Switch id="p-motion" checked={prefs.reduceMotion} onCheckedChange={(v) => setPrefs({ reduceMotion: v })} />
            <Label htmlFor="p-motion" className="font-normal">
              Reduce motion
            </Label>
          </div>
          <div className="flex items-center gap-3">
            <Switch id="p-keys" checked={prefs.singleKeyShortcuts} onCheckedChange={(v) => setPrefs({ singleKeyShortcuts: v })} />
            <Label htmlFor="p-keys" className="font-normal">
              Single-key shortcuts
            </Label>
          </div>
        </SettingsSection>
        <SettingsSection title="Approvals" description="Recorded as decided_by when you approve or reject in the factory.">
          <form
            className="flex items-end gap-2"
            onSubmit={(e) => {
              e.preventDefault();
              setPrefs({ displayName: name.trim() });
              toast.success('Saved your name');
            }}
          >
            <Field label="Your name" htmlFor="p-name" className="flex-1">
              <Input id="p-name" value={name} maxLength={80} onChange={(e) => setName(e.target.value)} placeholder="Ada Lovelace" />
            </Field>
            <Button type="submit" size="sm" disabled={name.trim() === prefs.displayName}>
              Save name
            </Button>
          </form>
        </SettingsSection>
        <SettingsSection title="Console access" description="How this console is protected. Set by environment variables on the server.">
          {session.data ? (
            <div className="flex flex-col gap-3 text-sm">
              <div className="flex items-center gap-3">
                <span className="w-40 text-xs text-muted-foreground">GOFLOW_CONSOLE_AUTH</span>
                <StatusPill machine="feature" value={session.data.mode === 'password' ? 'on' : 'off'} suffix={session.data.mode === 'password' ? '· password' : '· anyone can operate'} />
              </div>
              <div className="flex items-center gap-3">
                <span className="w-40 text-xs text-muted-foreground">Password</span>
                <StatusPill machine="feature" value={session.data.password_configured ? 'on' : 'off'} suffix={session.data.password_configured ? '· set' : '· not set'} />
              </div>
              {session.data.mode === 'password' ? (
                <div>
                  <Button size="sm" variant="outline" loading={signOut.isPending} onClick={() => signOut.mutate()}>
                    Sign out
                  </Button>
                </div>
              ) : null}
            </div>
          ) : null}
        </SettingsSection>
      </PageBody>
    </Page>
  );
}

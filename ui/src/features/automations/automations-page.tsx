import { useQueries } from '@tanstack/react-query';
import { CalendarClock, Plus, Webhook, Zap } from 'lucide-react';
import * as React from 'react';
import { useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { Page, PageHeader } from '@/components/console/page';
import { RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusPill } from '@/components/console/status';
import { Button } from '@/components/ui/button';
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input } from '@/components/ui/input';
import { Field } from '@/components/ui/label';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { qk } from '@/data/keys';
import { useConnectors, useRegisterTrigger, useSchedules, useWebhooks } from '@/data/ops';
import { api, errorMessage, listOf } from '@/lib/api';
import { count } from '@/lib/format';
import type { Connector, Trigger } from '@/types/api';

function SchedulesTab() {
  const query = useSchedules();
  return (
    <QueryState
      query={query}
      what="schedules"
      unavailable={{
        what: 'Cron schedules',
        enable: 'Schedules registered with workflow.Engine.Schedule run on this server, but the API does not list them yet. Expose GET /api/schedules to see them here.',
      }}
    >
      {(list) =>
        list.length === 0 ? (
          <EmptyState icon={CalendarClock}>No cron schedules. Register one with the workflow engine's Schedule and it appears here.</EmptyState>
        ) : (
          <Table aria-label="Cron schedules">
            <TableHeader>
              <TableRow>
                <TableHead>Name</TableHead>
                <TableHead>Schedule</TableHead>
                <TableHead className="hidden md:table-cell">Runs</TableHead>
                <TableHead>Last run</TableHead>
                <TableHead>Next run</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {list.map((s) => (
                <TableRow key={s.id ?? s.name}>
                  <TableCell className="font-medium">{s.name}</TableCell>
                  <TableCell className="font-mono text-xs">{s.spec}</TableCell>
                  <TableCell className="hidden font-mono text-xs md:table-cell">{s.target ?? <span className="text-muted-foreground">Unknown</span>}</TableCell>
                  <TableCell>
                    {s.last_status ? <StatusPill machine="workflow" value={s.last_status} dense /> : null} <RelTime value={s.last_run} />
                  </TableCell>
                  <TableCell>
                    <RelTime value={s.next_run} mode="date" />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )
      }
    </QueryState>
  );
}

function WebhooksTab() {
  const query = useWebhooks();
  return (
    <QueryState
      query={query}
      what="webhooks"
      unavailable={{
        what: 'Webhook endpoints',
        enable: (
          <>
            Durable workflow webhooks are served at <code className="font-mono">/.well-known/workflow/v1/webhook/:token</code> and are created inside a running
            workflow. Expose GET /api/webhooks to list registered endpoints here.
          </>
        ),
      }}
    >
      {(list) =>
        list.length === 0 ? (
          <EmptyState icon={Webhook}>No webhook endpoints are registered.</EmptyState>
        ) : (
          <Table aria-label="Webhooks">
            <TableHeader>
              <TableRow>
                <TableHead>Path</TableHead>
                <TableHead>Target</TableHead>
                <TableHead className="text-right">Deliveries</TableHead>
                <TableHead>Last delivery</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {list.map((w) => (
                <TableRow key={w.id ?? w.path}>
                  <TableCell className="font-mono text-xs">{w.path}</TableCell>
                  <TableCell className="font-mono text-xs">{w.target ?? <span className="text-muted-foreground">Unknown</span>}</TableCell>
                  <TableCell className="text-right tabular-nums">{count(w.deliveries) ?? 'Unknown'}</TableCell>
                  <TableCell>
                    <RelTime value={w.last_delivery_at} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        )
      }
    </QueryState>
  );
}

function RegisterTriggerDialog({ open, onOpenChange, connectors }: { open: boolean; onOpenChange: (o: boolean) => void; connectors: Connector[] }) {
  const register = useRegisterTrigger();
  const [connector, setConnector] = React.useState('');
  const [event, setEvent] = React.useState('');
  const [path, setPath] = React.useState('');
  const [environment, setEnvironment] = React.useState('production');
  React.useEffect(() => {
    if (open) {
      setConnector(connectors[0]?.ref ?? '');
      register.reset();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  return (
    <Dialog open={open} onOpenChange={(o) => !register.isPending && onOpenChange(o)}>
      <DialogContent size="md">
        <DialogHeader>
          <DialogTitle>Register a trigger</DialogTitle>
          <DialogDescription>An inbound webhook for a connector. Signing secrets are set with the SDK or CLI, never typed here.</DialogDescription>
        </DialogHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            register.mutate(
              { connector, event: event.trim(), path: path.trim() || undefined, environment: environment.trim() || undefined },
              {
                onSuccess: () => {
                  toast.success(`Registered a ${event || 'catch-all'} trigger on ${connector}`);
                  onOpenChange(false);
                },
              },
            );
          }}
        >
          <DialogBody>
            <Field label="Connector" htmlFor="trg-connector">
              <select id="trg-connector" value={connector} onChange={(e) => setConnector(e.target.value)} className="h-8 rounded-lg border border-input bg-background px-2 font-mono text-xs">
                {connectors.map((c) => (
                  <option key={c.ref} value={c.ref}>
                    {c.ref}
                  </option>
                ))}
              </select>
            </Field>
            <Field label="Event" htmlFor="trg-event" help="An event name such as push, or * for every event." optional>
              <Input id="trg-event" value={event} onChange={(e) => setEvent(e.target.value)} className="font-mono text-xs" placeholder="push" />
            </Field>
            <Field label="Path" htmlFor="trg-path" optional>
              <Input id="trg-path" value={path} onChange={(e) => setPath(e.target.value)} className="font-mono text-xs" placeholder="/hooks/github" />
            </Field>
            <Field label="Environment" htmlFor="trg-env" optional>
              <Input id="trg-env" value={environment} onChange={(e) => setEnvironment(e.target.value)} className="font-mono text-xs" />
            </Field>
            {register.isError ? <p className="text-sm text-danger-text">{errorMessage(register.error)}</p> : null}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={register.isPending}>
              Cancel
            </Button>
            <Button type="submit" loading={register.isPending} disabled={!connector}>
              Register trigger
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function TriggersTab() {
  const connectors = useConnectors();
  const [open, setOpen] = React.useState(false);
  const list = connectors.data ?? [];
  const triggerQueries = useQueries({
    queries: list.map((c) => ({
      queryKey: qk.triggers(c.ref),
      queryFn: async () => listOf<Trigger>(await api.get('/api/connect/triggers', { connector: c.ref }), 'triggers'),
    })),
  });
  const rows = triggerQueries.flatMap((q, i) => (q.data ?? []).map((t) => ({ ...t, connector: list[i]! })));
  return (
    <>
      <div className="flex items-center gap-2 border-b border-border px-page py-2">
        <span className="text-sm text-muted-foreground">Inbound events from connected services start jobs and workflows.</span>
        <Button size="sm" variant="outline" className="ml-auto" disabled={!list.length} onClick={() => setOpen(true)}>
          <Plus /> Register trigger
        </Button>
      </div>
      <QueryState query={connectors} what="connectors" unavailable={{ what: 'Connect', enable: 'Connect is part of the API server; this server did not answer /api/connect.' }}>
        {(cs) =>
          cs.length === 0 ? (
            <EmptyState icon={Zap}>No connectors yet. Create one with goflow connect or POST /api/connect/connectors, then register triggers on it.</EmptyState>
          ) : rows.length === 0 && triggerQueries.every((q) => !q.isPending) ? (
            <EmptyState
              icon={Zap}
              action={
                <Button onClick={() => setOpen(true)}>
                  <Plus /> Register trigger
                </Button>
              }
            >
              {count(cs.length)} connectors, no triggers. Register one to receive their events.
            </EmptyState>
          ) : (
            <Table aria-label="Connect triggers">
              <TableHeader>
                <TableRow>
                  <TableHead>Connector</TableHead>
                  <TableHead>Event</TableHead>
                  <TableHead className="hidden md:table-cell">Path</TableHead>
                  <TableHead className="hidden sm:table-cell">Environment</TableHead>
                  <TableHead>Signature</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {rows.map((t) => {
                  // Newer servers report only whether a secret is set; older ones echo it. Never show the value.
                  const signed = (t as Trigger & { has_signing_secret?: boolean; signing_secret?: string }).has_signing_secret ?? !!(t as Trigger & { signing_secret?: string }).signing_secret;
                  return (
                  <TableRow key={t.id}>
                    <TableCell className="font-mono text-xs">{t.connector_ref}</TableCell>
                    <TableCell className="font-mono text-xs">{t.event || '*'}</TableCell>
                    <TableCell className="hidden font-mono text-xs md:table-cell">{t.path ?? <span className="text-muted-foreground">None</span>}</TableCell>
                    <TableCell className="hidden text-xs sm:table-cell">{t.environment ?? 'production'}</TableCell>
                    <TableCell>
                      <StatusPill machine="feature" value={signed ? 'on' : 'off'} dense suffix={signed ? '· signed' : '· unsigned'} />
                    </TableCell>
                  </TableRow>
                  );
                })}
              </TableBody>
            </Table>
          )
        }
      </QueryState>
      <RegisterTriggerDialog open={open} onOpenChange={setOpen} connectors={list} />
    </>
  );
}

export function AutomationsPage() {
  useCrumbs([{ label: 'Automations' }]);
  const [params, setParams] = useSearchParams();
  const tab = (params.get('tab') ?? 'schedules') as 'schedules' | 'webhooks' | 'triggers';
  return (
    <Page>
      <PageHeader
        title="Automations"
        subtitle="What starts work on its own: cron schedules, webhooks and Connect triggers."
        toolbar={
          <Segmented
            label="Automation kind"
            value={tab}
            onValueChange={(v) => setParams(v === 'schedules' ? {} : { tab: v }, { replace: true })}
            items={[
              { value: 'schedules', label: 'Schedules', icon: <CalendarClock /> },
              { value: 'webhooks', label: 'Webhooks', icon: <Webhook /> },
              { value: 'triggers', label: 'Connect triggers', icon: <Zap /> },
            ]}
          />
        }
      />
      <div className="min-h-0 flex-1 overflow-auto">{tab === 'schedules' ? <SchedulesTab /> : tab === 'webhooks' ? <WebhooksTab /> : <TriggersTab />}</div>
    </Page>
  );
}

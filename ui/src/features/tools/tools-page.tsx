// Tools: the hub catalog (search, describe, call), custom tools (create,
// edit, delete, test) and upstream MCP servers (attach, detach).
import { FlaskConical, Pencil, Play, Plug, Plus, Search, Trash2, Unplug, Wrench } from 'lucide-react';
import * as React from 'react';
import { useSearchParams } from 'react-router';
import { toast } from 'sonner';
import { useCrumbs } from '@/app/breadcrumbs';
import { JsonField, parseJsonInput } from '@/components/console/json-field';
import { Page, PageHeader } from '@/components/console/page';
import { MonoBlock, Property, PropertyList, RelTime } from '@/components/console/primitives';
import { EmptyState, QueryState } from '@/components/console/states';
import { StatusPill, TonePill } from '@/components/console/status';
import { ConfirmDialog } from '@/components/ui/alert-dialog';
import { Button } from '@/components/ui/button';
import { Dialog, DialogBody, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle } from '@/components/ui/dialog';
import { Input, Textarea } from '@/components/ui/input';
import { Field, Label } from '@/components/ui/label';
import { Sheet, SheetBody, SheetContent, SheetDescription, SheetHeader, SheetTitle } from '@/components/ui/sheet';
import { Switch } from '@/components/ui/switch';
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table';
import { Segmented } from '@/components/ui/toggle-group';
import { Tooltip } from '@/components/ui/tooltip';
import { useCallTool, useCustomToolActions, useCustomTools, useMcpActions, useMcpServers, useToolInfo, useToolSearch } from '@/data/ops';
import { errorMessage } from '@/lib/api';
import { useDebounced } from '@/lib/hooks';
import { prettyJson } from '@/lib/format';
import type { CustomTool, McpServer } from '@/types/api';

const toolsUnavailable = {
  what: 'The tool hub',
  enable: 'Start the server with MCP enabled (api.Config.MCP) to serve /api/tools, custom tools and MCP servers.',
};

/* ── Catalog ─────────────────────────────────────────────────── */

function CallToolForm({ name, call }: { name: string; call: (args: unknown) => Promise<{ output: unknown }> }) {
  const [args, setArgs] = React.useState('');
  const [err, setErr] = React.useState<string | null>(null);
  const [out, setOut] = React.useState<{ ok: boolean; value: unknown } | null>(null);
  const [busy, setBusy] = React.useState(false);
  const submit = async () => {
    const parsed = parseJsonInput(args);
    if (!parsed.ok) return setErr(parsed.error);
    setErr(null);
    setBusy(true);
    try {
      const res = await call(parsed.value);
      setOut({ ok: true, value: res?.output });
    } catch (e) {
      setOut({ ok: false, value: errorMessage(e) });
    } finally {
      setBusy(false);
    }
  };
  return (
    <form
      className="flex flex-col gap-3"
      onSubmit={(e) => {
        e.preventDefault();
        void submit();
      }}
    >
      <JsonField id={`args-${name}`} label="Arguments" value={args} onChange={setArgs} error={err} rows={5} optional help="A JSON object of the tool's arguments." />
      <div>
        <Button type="submit" size="sm" loading={busy}>
          <Play /> Call tool
        </Button>
      </div>
      {out ? (
        <div className="flex flex-col gap-1">
          <StatusPill machine="check" value={out.ok ? 'pass' : 'fail'} dense suffix={out.ok ? '· output' : '· error'} />
          <MonoBlock value={out.ok ? out.value : String(out.value)} json={out.ok} wrap={!out.ok} label="Tool output" />
        </div>
      ) : null}
    </form>
  );
}

function ToolSheet({ name, onClose }: { name: string | null; onClose: () => void }) {
  const info = useToolInfo(name);
  const call = useCallTool();
  return (
    <Sheet open={!!name} onOpenChange={(o) => !o && onClose()}>
      <SheetContent width={640}>
        <SheetHeader>
          <SheetTitle className="font-mono text-md">{name}</SheetTitle>
          <SheetDescription>{info.data?.description ?? (info.isPending ? 'Loading…' : 'No description')}</SheetDescription>
        </SheetHeader>
        <SheetBody>
          {info.isError ? <p className="text-sm text-danger-text">{errorMessage(info.error)}</p> : null}
          {info.data ? (
            <>
              <PropertyList>
                <Property label="Source">
                  <span className="font-mono text-xs">{info.data.source}</span>
                </Property>
                <Property label="Effects">
                  {info.data.read_only ? <TonePill tone="neutral">Read only</TonePill> : info.data.destructive ? <TonePill tone="danger">Destructive</TonePill> : <TonePill tone="warn">Changes state</TonePill>}
                </Property>
              </PropertyList>
              <div className="flex flex-col gap-2">
                <h3 className="text-xs font-medium text-muted-foreground">Input schema</h3>
                <MonoBlock value={info.data.input_schema} json label="Input schema" emptyText="No schema: the tool takes no arguments." />
              </div>
              <div className="flex flex-col gap-2 border-t border-border pt-4">
                <h3 className="text-md font-semibold">Call it</h3>
                {info.data.destructive ? <p className="text-xs text-warn-text">This tool is marked destructive. Calling it runs it for real.</p> : null}
                {name ? <CallToolForm name={name} call={(args) => call.mutateAsync({ name, args })} /> : null}
              </div>
            </>
          ) : null}
        </SheetBody>
      </SheetContent>
    </Sheet>
  );
}

function CatalogTab() {
  const [params, setParams] = useSearchParams();
  const [q, setQ] = React.useState(params.get('q') ?? '');
  const dq = useDebounced(q, 250);
  const query = useToolSearch(dq);
  const [open, setOpen] = React.useState<string | null>(null);
  React.useEffect(() => {
    setParams((p) => {
      const n = new URLSearchParams(p);
      if (dq) n.set('q', dq);
      else n.delete('q');
      return n;
    }, { replace: true });
  }, [dq, setParams]);
  return (
    <>
      <div className="flex items-center gap-2 border-b border-border px-page py-2">
        <div className="relative">
          <Search className="pointer-events-none absolute top-1/2 left-2 size-3.5 -translate-y-1/2 text-muted-foreground" aria-hidden />
          <Input data-page-search aria-label="Search tools" placeholder="Search tools by name or purpose" value={q} onChange={(e) => setQ(e.target.value)} className="h-7 w-72 pl-7" />
        </div>
        {query.data ? <span className="text-xs text-muted-foreground tabular-nums">{query.data.length} tools</span> : null}
      </div>
      <QueryState query={query} what="tools" unavailable={toolsUnavailable}>
        {(tools) =>
          tools.length === 0 ? (
            <EmptyState icon={Wrench}>{dq ? `No tools match “${dq}”.` : 'No tools are registered. Register tools, attach an MCP server or create a custom tool.'}</EmptyState>
          ) : (
            <Table aria-label="Tools">
              <TableHeader>
                <TableRow>
                  <TableHead>Tool</TableHead>
                  <TableHead className="hidden md:table-cell">Description</TableHead>
                  <TableHead className="hidden lg:table-cell">Arguments</TableHead>
                  <TableHead className="w-[110px]">Effects</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {tools.map((t) => (
                  <TableRow
                    key={t.name}
                    tabIndex={0}
                    onClick={() => setOpen(t.name)}
                    onKeyDown={(e) => e.key === 'Enter' && setOpen(t.name)}
                    className="cursor-pointer outline-none hover:bg-accent focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset"
                  >
                    <TableCell className="font-mono text-xs">{t.name}</TableCell>
                    <TableCell className="hidden max-w-0 md:table-cell">
                      <span className="block truncate text-muted-foreground">{t.description}</span>
                    </TableCell>
                    <TableCell className="hidden font-mono text-xs text-muted-foreground lg:table-cell">{(t.args ?? []).join(', ') || 'None'}</TableCell>
                    <TableCell>{t.read_only ? <TonePill tone="neutral">Read only</TonePill> : <TonePill tone="warn">Changes state</TonePill>}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )
        }
      </QueryState>
      <ToolSheet name={open} onClose={() => setOpen(null)} />
    </>
  );
}

/* ── Custom tools ────────────────────────────────────────────── */

function ToolEditor({ open, onOpenChange, initial }: { open: boolean; onOpenChange: (o: boolean) => void; initial?: CustomTool }) {
  const { create, update } = useCustomToolActions();
  const editing = !!initial;
  const m = editing ? update : create;
  const [name, setName] = React.useState('');
  const [description, setDescription] = React.useState('');
  const [kind, setKind] = React.useState<'http' | 'script'>('http');
  const [method, setMethod] = React.useState('GET');
  const [url, setUrl] = React.useState('');
  const [code, setCode] = React.useState('');
  const [schema, setSchema] = React.useState('');
  const [readOnly, setReadOnly] = React.useState(true);
  const [schemaErr, setSchemaErr] = React.useState<string | null>(null);
  React.useEffect(() => {
    if (!open) return;
    m.reset();
    setName(initial?.name ?? '');
    setDescription(initial?.description ?? '');
    setKind(initial?.kind === 'script' ? 'script' : 'http');
    setMethod(initial?.http?.method ?? 'GET');
    setUrl(initial?.http?.url ?? '');
    setCode(initial?.script?.code ?? '');
    setSchema(initial?.input_schema ? prettyJson(initial.input_schema) : '');
    setReadOnly(initial?.read_only ?? true);
    setSchemaErr(null);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open, initial]);
  const submit = () => {
    let input_schema: unknown;
    if (schema.trim()) {
      const p = parseJsonInput(schema);
      if (!p.ok) return setSchemaErr(p.error);
      input_schema = p.value;
    }
    const def: CustomTool = {
      name: name.trim(),
      description: description.trim(),
      kind,
      read_only: readOnly,
      ...(input_schema ? { input_schema } : {}),
      ...(kind === 'http' ? { http: { ...(initial?.http ?? {}), method, url: url.trim() } } : { script: { ...(initial?.script ?? {}), code } }),
    };
    const done = { onSuccess: () => (toast.success(`${editing ? 'Saved' : 'Created'} ${def.name}`), onOpenChange(false)) };
    if (editing) update.mutate({ name: initial!.name, def }, done);
    else create.mutate(def, done);
  };
  return (
    <Dialog open={open} onOpenChange={(o) => !m.isPending && onOpenChange(o)}>
      <DialogContent size="lg">
        <DialogHeader>
          <DialogTitle>{editing ? `Edit ${initial?.name}` : 'New custom tool'}</DialogTitle>
          <DialogDescription>An HTTP call or a script, exposed to agents and MCP clients. Use {'{{field}}'} placeholders for arguments.</DialogDescription>
        </DialogHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            submit();
          }}
        >
          <DialogBody>
            <div className="grid gap-4 sm:grid-cols-2">
              <Field label="Name" htmlFor="ct-name" help="Lowercase snake_case.">
                <Input id="ct-name" value={name} onChange={(e) => setName(e.target.value)} disabled={editing} className="font-mono text-xs" autoFocus={!editing} />
              </Field>
              <div className="flex flex-col gap-1">
                <Label>Kind</Label>
                <Segmented label="Kind" value={kind} onValueChange={setKind} items={[{ value: 'http', label: 'HTTP' }, { value: 'script', label: 'Script' }]} />
              </div>
            </div>
            <Field label="Description" htmlFor="ct-desc" help="What the tool does and when to use it. Agents read this.">
              <Textarea id="ct-desc" rows={2} value={description} onChange={(e) => setDescription(e.target.value)} />
            </Field>
            {kind === 'http' ? (
              <div className="grid gap-4 sm:grid-cols-[120px_1fr]">
                <Field label="Method" htmlFor="ct-method">
                  <select id="ct-method" value={method} onChange={(e) => setMethod(e.target.value)} className="h-8 rounded-lg border border-input bg-background px-2 text-sm">
                    {['GET', 'POST', 'PUT', 'PATCH', 'DELETE'].map((x) => (
                      <option key={x}>{x}</option>
                    ))}
                  </select>
                </Field>
                <Field label="URL" htmlFor="ct-url" help="Headers with {{env.NAME}} come from allow-listed env vars; set them with the SDK.">
                  <Input id="ct-url" value={url} onChange={(e) => setUrl(e.target.value)} className="font-mono text-xs" placeholder="https://api.example.com/items/{{id}}" />
                </Field>
              </div>
            ) : (
              <Field label="Code" htmlFor="ct-code" help="Runs in the server's code mode sandbox.">
                <Textarea id="ct-code" rows={8} value={code} onChange={(e) => setCode(e.target.value)} className="font-mono text-xs" spellCheck={false} />
              </Field>
            )}
            <JsonField id="ct-schema" label="Input schema" value={schema} onChange={setSchema} error={schemaErr} optional rows={5} help="JSON Schema of the arguments. Inferred from {{placeholders}} when empty." />
            <div className="flex items-center gap-3">
              <Switch id="ct-ro" checked={readOnly} onCheckedChange={setReadOnly} />
              <Label htmlFor="ct-ro" className="font-normal">
                Read only (doesn't change anything)
              </Label>
            </div>
            {m.isError ? <p className="text-sm text-danger-text">{errorMessage(m.error)}</p> : null}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={m.isPending}>
              Cancel
            </Button>
            <Button type="submit" loading={m.isPending} disabled={!name.trim() || !description.trim() || (kind === 'http' ? !url.trim() : !code.trim())}>
              {editing ? 'Save tool' : 'Create tool'}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function CustomTab() {
  const query = useCustomTools();
  const actions = useCustomToolActions();
  const [editor, setEditor] = React.useState<{ open: boolean; tool?: CustomTool }>({ open: false });
  const [testing, setTesting] = React.useState<CustomTool | null>(null);
  const [deleting, setDeleting] = React.useState<CustomTool | null>(null);
  return (
    <>
      <div className="flex items-center gap-2 border-b border-border px-page py-2">
        <span className="text-sm text-muted-foreground">Tools defined at runtime and stored on the server.</span>
        <Button size="sm" variant="outline" className="ml-auto" onClick={() => setEditor({ open: true })}>
          <Plus /> New tool
        </Button>
      </div>
      <QueryState query={query} what="custom tools" unavailable={{ what: 'Custom tools', enable: 'Enable MCP on the server with a tools file (MCPConfig.ToolsFile) to manage custom tools.' }}>
        {(tools) =>
          tools.length === 0 ? (
            <EmptyState
              icon={Wrench}
              action={
                <Button onClick={() => setEditor({ open: true })}>
                  <Plus /> New tool
                </Button>
              }
            >
              No custom tools. Create an HTTP or script tool and agents can call it at once.
            </EmptyState>
          ) : (
            <Table aria-label="Custom tools">
              <TableHeader>
                <TableRow>
                  <TableHead>Tool</TableHead>
                  <TableHead className="w-[80px]">Kind</TableHead>
                  <TableHead className="hidden md:table-cell">Target</TableHead>
                  <TableHead className="hidden w-[120px] sm:table-cell">Updated</TableHead>
                  <TableHead className="w-[150px]">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {tools.map((t) => (
                  <TableRow key={t.name} className="hover:bg-accent">
                    <TableCell>
                      <div className="flex flex-col">
                        <span className="font-mono text-xs">{t.name}</span>
                        <span className="truncate text-xs text-muted-foreground">{t.description}</span>
                      </div>
                    </TableCell>
                    <TableCell className="text-xs uppercase">{t.kind}</TableCell>
                    <TableCell className="hidden max-w-0 md:table-cell">
                      <span className="block truncate font-mono text-xs text-muted-foreground">{t.kind === 'http' ? `${t.http?.method ?? 'GET'} ${t.http?.url ?? ''}` : 'Script'}</span>
                    </TableCell>
                    <TableCell className="hidden text-muted-foreground sm:table-cell">
                      <RelTime value={t.updated_at} />
                    </TableCell>
                    <TableCell>
                      <div className="flex justify-end gap-1">
                        <Tooltip content="Test">
                          <Button size="icon-xs" variant="ghost" aria-label={`Test ${t.name}`} onClick={() => setTesting(t)}>
                            <FlaskConical />
                          </Button>
                        </Tooltip>
                        <Tooltip content="Edit">
                          <Button size="icon-xs" variant="ghost" aria-label={`Edit ${t.name}`} onClick={() => setEditor({ open: true, tool: t })}>
                            <Pencil />
                          </Button>
                        </Tooltip>
                        <Tooltip content="Delete">
                          <Button size="icon-xs" variant="ghost" aria-label={`Delete ${t.name}`} className="text-danger-text" onClick={() => setDeleting(t)}>
                            <Trash2 />
                          </Button>
                        </Tooltip>
                      </div>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )
        }
      </QueryState>
      <ToolEditor open={editor.open} initial={editor.tool} onOpenChange={(o) => setEditor((s) => ({ ...s, open: o }))} />
      <Dialog open={!!testing} onOpenChange={(o) => !o && setTesting(null)}>
        <DialogContent size="md">
          <DialogHeader>
            <DialogTitle>Test {testing?.name}</DialogTitle>
            <DialogDescription>Calls the tool with these arguments, for real.</DialogDescription>
          </DialogHeader>
          <DialogBody>{testing ? <CallToolForm name={testing.name} call={(args) => actions.test.mutateAsync({ name: testing.name, args })} /> : null}</DialogBody>
        </DialogContent>
      </Dialog>
      <ConfirmDialog
        open={!!deleting}
        onOpenChange={(o) => !o && setDeleting(null)}
        title={`Delete ${deleting?.name}?`}
        description="Agents and MCP clients stop seeing it at once. This can't be undone."
        confirmLabel="Delete tool"
        destructive
        loading={actions.remove.isPending}
        onConfirm={() =>
          deleting &&
          actions.remove.mutate(deleting.name, {
            onSuccess: () => {
              toast.success(`Deleted ${deleting.name}`);
              setDeleting(null);
            },
            onError: (e) => toast.error("Couldn't delete the tool", { description: errorMessage(e) }),
          })
        }
      />
    </>
  );
}

/* ── MCP servers ─────────────────────────────────────────────── */

function AttachDialog({ open, onOpenChange }: { open: boolean; onOpenChange: (o: boolean) => void }) {
  const { attach } = useMcpActions();
  const [name, setName] = React.useState('');
  const [transport, setTransport] = React.useState<'command' | 'url'>('url');
  const [command, setCommand] = React.useState('');
  const [url, setUrl] = React.useState('');
  React.useEffect(() => {
    if (open) attach.reset();
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  return (
    <Dialog open={open} onOpenChange={(o) => !attach.isPending && onOpenChange(o)}>
      <DialogContent size="md">
        <DialogHeader>
          <DialogTitle>Attach an MCP server</DialogTitle>
          <DialogDescription>Its tools join the hub. Credentials belong in the server's environment, not here.</DialogDescription>
        </DialogHeader>
        <form
          className="contents"
          onSubmit={(e) => {
            e.preventDefault();
            const parts = command.trim().split(/\s+/);
            attach.mutate(transport === 'url' ? { name: name.trim(), url: url.trim() } : { name: name.trim(), command: parts[0] ?? '', args: parts.slice(1) }, {
              onSuccess: () => {
                toast.success(`Attached ${name.trim()}`);
                onOpenChange(false);
                setName('');
                setCommand('');
                setUrl('');
              },
            });
          }}
        >
          <DialogBody>
            <Field label="Name" htmlFor="mcp-name">
              <Input id="mcp-name" value={name} onChange={(e) => setName(e.target.value)} className="font-mono text-xs" autoFocus />
            </Field>
            <div className="flex flex-col gap-1">
              <Label>Transport</Label>
              <Segmented label="Transport" value={transport} onValueChange={setTransport} items={[{ value: 'url', label: 'HTTP URL' }, { value: 'command', label: 'Command' }]} />
            </div>
            {transport === 'url' ? (
              <Field label="URL" htmlFor="mcp-url">
                <Input id="mcp-url" value={url} onChange={(e) => setUrl(e.target.value)} className="font-mono text-xs" placeholder="https://mcp.example.com/mcp" />
              </Field>
            ) : (
              <Field label="Command" htmlFor="mcp-cmd" help="Run on the server, for example: npx -y @modelcontextprotocol/server-filesystem /data">
                <Input id="mcp-cmd" value={command} onChange={(e) => setCommand(e.target.value)} className="font-mono text-xs" />
              </Field>
            )}
            {attach.isError ? <p className="text-sm text-danger-text">{errorMessage(attach.error)}</p> : null}
          </DialogBody>
          <DialogFooter>
            <Button type="button" variant="secondary" onClick={() => onOpenChange(false)} disabled={attach.isPending}>
              Cancel
            </Button>
            <Button type="submit" loading={attach.isPending} disabled={!name.trim() || (transport === 'url' ? !url.trim() : !command.trim())}>
              <Plug /> Attach server
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function McpTab() {
  const query = useMcpServers();
  const { detach } = useMcpActions();
  const [open, setOpen] = React.useState(false);
  const [detaching, setDetaching] = React.useState<McpServer | null>(null);
  return (
    <>
      <div className="flex items-center gap-2 border-b border-border px-page py-2">
        <span className="text-sm text-muted-foreground">Upstream MCP servers whose tools the hub serves.</span>
        <Button size="sm" variant="outline" className="ml-auto" onClick={() => setOpen(true)}>
          <Plug /> Attach server
        </Button>
      </div>
      <QueryState query={query} what="MCP servers" unavailable={toolsUnavailable}>
        {(servers) =>
          servers.length === 0 ? (
            <EmptyState
              icon={Plug}
              action={
                <Button onClick={() => setOpen(true)}>
                  <Plug /> Attach server
                </Button>
              }
            >
              No MCP servers attached.
            </EmptyState>
          ) : (
            <Table aria-label="MCP servers">
              <TableHeader>
                <TableRow>
                  <TableHead>Server</TableHead>
                  <TableHead className="w-[140px]">Status</TableHead>
                  <TableHead className="hidden md:table-cell">Transport</TableHead>
                  <TableHead className="w-[70px] text-right">Tools</TableHead>
                  <TableHead className="w-[100px]">
                    <span className="sr-only">Actions</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {servers.map((s) => (
                  <TableRow key={s.config.name}>
                    <TableCell>
                      <div className="flex flex-col">
                        <span className="font-mono text-xs">{s.config.name}</span>
                        {s.error ? <span className="truncate text-xs text-danger-text">{s.error}</span> : s.server ? <span className="text-xs text-muted-foreground">{s.server}</span> : null}
                      </div>
                    </TableCell>
                    <TableCell>
                      <StatusPill machine="mcp" value={s.connected ? 'connected' : s.error ? 'disconnected' : 'connecting'} dense />
                    </TableCell>
                    <TableCell className="hidden max-w-0 md:table-cell">
                      <span className="block truncate font-mono text-xs text-muted-foreground">{s.config.url ?? [s.config.command, ...(s.config.args ?? [])].join(' ')}</span>
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{s.tools}</TableCell>
                    <TableCell className="text-right">
                      <Button size="xs" variant="secondary" onClick={() => setDetaching(s)}>
                        <Unplug /> Detach
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          )
        }
      </QueryState>
      <AttachDialog open={open} onOpenChange={setOpen} />
      <ConfirmDialog
        open={!!detaching}
        onOpenChange={(o) => !o && setDetaching(null)}
        title={`Detach ${detaching?.config.name}?`}
        description={`Its ${detaching?.tools ?? 0} tools leave the hub at once. You can attach it again later.`}
        confirmLabel="Detach server"
        destructive
        loading={detach.isPending}
        onConfirm={() =>
          detaching &&
          detach.mutate(detaching.config.name, {
            onSuccess: () => {
              toast.success(`Detached ${detaching.config.name}`);
              setDetaching(null);
            },
            onError: (e) => toast.error("Couldn't detach", { description: errorMessage(e) }),
          })
        }
      />
    </>
  );
}

export function ToolsPage() {
  useCrumbs([{ label: 'Tools' }]);
  const [params, setParams] = useSearchParams();
  const tab = (params.get('tab') ?? 'catalog') as 'catalog' | 'custom' | 'mcp';
  return (
    <Page>
      <PageHeader
        title="Tools"
        subtitle="Every tool agents and MCP clients can call, where it comes from, and a way to try it."
        toolbar={
          <Segmented
            label="Tools view"
            value={tab}
            onValueChange={(v) => setParams(v === 'catalog' ? {} : { tab: v }, { replace: true })}
            items={[
              { value: 'catalog', label: 'Catalog' },
              { value: 'custom', label: 'Custom tools' },
              { value: 'mcp', label: 'MCP servers' },
            ]}
          />
        }
      />
      <div className="min-h-0 flex-1 overflow-auto">{tab === 'catalog' ? <CatalogTab /> : tab === 'custom' ? <CustomTab /> : <McpTab />}</div>
    </Page>
  );
}

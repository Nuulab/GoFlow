import { useMutation, useQuery } from '@tanstack/react-query';
import { Brain, MessagesSquare, Plug, Terminal } from 'lucide-react';
import { useState } from 'react';
import { toast } from 'sonner';
import { Page, PageBody, PageHeader } from '@/components/console/page';
import { EmptyState, QueryState, UnavailableState } from '@/components/console/states';
import { Button } from '@/components/ui/button';
import { Input } from '@/components/ui/input';
import { api, errorMessage, isApiError, listOf } from '@/lib/api';
import type { ApiComponents } from '@nuulab/goflow';

type Harness = ApiComponents['schemas']['Harness'];
type Memory = ApiComponents['schemas']['Memory'];
type Turn = { user_message: string; assistant: string };
const fail = (err: unknown) => toast.error(errorMessage(err));

export function HarnessPage() { return <Sessions coding />; }
export function WorkspacePage() { return <Sessions coding={false} />; }

function Sessions({ coding }: { coding: boolean }) {
  const title = coding ? 'Coding Harness' : 'Workspace';
  const root = coding ? '/api/harness' : '/api/workspace';
  const [id, select] = useState('');
  const [text, setText] = useState('');
  const [answers, setAnswers] = useState<Record<string, Turn[]>>({});
  const sessions = useQuery({
    queryKey: [root, 'sessions'], refetchInterval: 10000,
    queryFn: async () => listOf<Harness | string>(await api.get(root + '/sessions'), 'sessions'),
  });
  const detail = useQuery({
    queryKey: [root, id], enabled: !!id && !coding,
    queryFn: () => api.get<{turns: Turn[]}>(root + '/sessions/' + encodeURIComponent(id)),
  });
  const create = useMutation({
    mutationFn: () => api.post<Harness>(root + '/sessions'),
    onSuccess: (row) => { select(row.session_id); void sessions.refetch(); }, onError: fail,
  });
  const send = useMutation({
    mutationFn: async () => {
      if (coding) {
        const result = await api.post<{text:string}>(root + '/sessions/' + encodeURIComponent(id) + '/prompt', {text});
        setAnswers(old => ({...old, [id]: [...(old[id] ?? []), {user_message:text, assistant:result.text}]}));
      } else {
        const result = await api.post<{session_id:string}>(root + '/run', {session_id:id, message:text});
        select(result.session_id);
        if (id === result.session_id) await detail.refetch();
      }
    },
    onSuccess: () => { setText(''); void sessions.refetch(); }, onError: fail,
  });
  if (coding && isApiError(sessions.error) && sessions.error.notMounted) {
    return <Page>
      <PageHeader title={title} />
      <UnavailableState error={sessions.error} info={{
        what: title,
        enable: <>Set <code>GOFLOW_HARNESS=1</code> and restart the server to enable coding sessions.</>,
      }} />
    </Page>;
  }
  const turns = coding ? answers[id] : detail.data?.turns;
  const current = sessions.data?.find((s): s is Harness => typeof s !== 'string' && s.session_id === id);
  return <Page>
    <PageHeader title={title} subtitle={coding ? 'Run a coding turn in the configured working directory.' : 'Start a conversation or pick up a saved session.'}
      actions={<Button disabled={send.isPending} loading={create.isPending} onClick={() => coding ? create.mutate() : select('')}>New session</Button>} />
    <div className="grid min-h-0 flex-1 grid-rows-[auto_1fr] md:grid-cols-[17rem_1fr] md:grid-rows-1">
      <aside className="max-h-48 overflow-auto border-b border-border p-3 md:max-h-none md:border-r md:border-b-0">
        <QueryState query={sessions} what="sessions">{rows => rows.length ? rows.map(row => {
          const key = typeof row === 'string' ? row : row.session_id;
          return <button disabled={send.isPending} key={key} aria-pressed={key === id} className="block w-full truncate rounded-md px-3 py-2 text-left text-sm hover:bg-accent aria-pressed:bg-accent" onClick={() => select(key)}>
            {key}{typeof row !== 'string' && <span className="block text-xs text-muted-foreground">{row.model} · {row.running ? 'Running' : row.profile}</span>}
          </button>;
        }) : <EmptyState icon={coding ? Terminal : MessagesSquare}>No sessions yet.</EmptyState>}</QueryState>
      </aside>
      <section className="flex min-h-0 min-w-0 flex-col">
        <PageBody>
          {current && <p className="mb-4 break-all font-mono text-xs text-muted-foreground">{current.work_dir} · {current.context_tokens} context tokens</p>}
          {detail.isError && <p role="alert">{errorMessage(detail.error)}</p>}
          {!turns?.length && <p className="text-sm text-muted-foreground">{coding ? id ? 'New turns will appear here.' : 'Choose a session or create one to run a prompt.' : 'Send a message to begin.'}</p>}
          {turns?.map((turn, i) => <article key={i} className="mb-5 space-y-3 text-sm whitespace-pre-wrap break-words">
            <p className="rounded-lg bg-muted px-4 py-3">{turn.user_message}</p><p>{turn.assistant}</p>
          </article>)}
        </PageBody>
        <form className="flex gap-2 border-t border-border p-4" onSubmit={e=>{e.preventDefault();if(text.trim() && !send.isPending && (!coding || id)) send.mutate();}}>
          <Input aria-label="Message" placeholder={coding ? 'Enter a coding task' : 'Write a message'} value={text} disabled={send.isPending || (coding && !id)} onChange={e=>setText(e.target.value)} />
          <Button loading={send.isPending} disabled={!text.trim() || (coding && !id)}>Send</Button>
        </form>
      </section>
    </div>
  </Page>;
}

export function MemoryPage() {
  const [user, setUser] = useState('');
  const [scope, setScope] = useState('');
  const [text, setText] = useState('');
  const path = '/api/memory/memories';
  const query = useQuery({
    queryKey: [path, scope], enabled: !!scope,
    queryFn: async () => listOf<Memory>(await api.get(path,{user_id:scope,limit:100}),'results'),
  });
  const add = useMutation({
    mutationFn: () => api.post(path, {user_id:scope,text,infer:false}),
    onSuccess: () => {setText(''); void query.refetch();}, onError:fail,
  });
  return <Page>
    <PageHeader title="Memory" subtitle="Review the latest 100 memories for a user."
      toolbar={<form className="flex gap-2" onSubmit={e=>{e.preventDefault();setScope(user.trim());setText('');}}>
        <Input aria-label="User ID" placeholder="User ID" value={user} onChange={e=>setUser(e.target.value)} />
        <Button disabled={!user.trim() || add.isPending}>Load memories</Button></form>} />
    <PageBody>{scope ? <>
      <form className="mb-5 flex gap-2" onSubmit={e=>{e.preventDefault();if(text.trim() && !add.isPending)add.mutate();}}>
        <Input aria-label="New memory" placeholder={'Add a fact for ' + scope} value={text} onChange={e=>setText(e.target.value)} />
        <Button disabled={!text.trim()} loading={add.isPending}>Save memory</Button>
      </form>
      <QueryState query={query} what="memories">{rows=>rows.length ? rows.map(row=><article key={row.id} className="border-b border-border py-3 text-sm">
        <p className="whitespace-pre-wrap break-words">{row.text}</p>
        <p className="mt-1 text-xs text-muted-foreground">{row.user_id} · {new Date(row.updated_at).toLocaleString()}</p>
      </article>):<EmptyState icon={Brain}>No memories for {scope}.</EmptyState>}</QueryState>
    </> : <EmptyState icon={Brain}>Enter a user ID to load their memories.</EmptyState>}</PageBody>
  </Page>;
}

export function ConnectPage(){
  const [provider,setProvider]=useState('');
  const [name,setName]=useState('');
  const [auth,setAuth]=useState('oauth2');
  const path='/api/connect/connectors';
  const query=useQuery({queryKey:[path],queryFn:async()=>listOf<{id:string;ref:string;auth_type:string}>(await api.get(path),'connectors')});
  const add=useMutation({mutationFn:()=>api.post(path,{provider:provider.trim(),name:name.trim(),auth_type:auth}),onSuccess:()=>{setName('');void query.refetch();},onError:fail});
  return <Page><PageHeader title="Connect" subtitle="Register a connector and review available integrations."/>
    <PageBody>
      <form className="mb-5 grid gap-2 sm:grid-cols-[1fr_1fr_auto_auto]" onSubmit={e=>{e.preventDefault();if(!add.isPending)add.mutate();}}>
        <Input required aria-label="Provider" placeholder="Provider" value={provider} onChange={e=>setProvider(e.target.value)} />
        <Input required aria-label="Connector name" placeholder="Connector name" value={name} onChange={e=>setName(e.target.value)} />
        <select aria-label="Authentication" className="rounded-lg border border-border bg-background px-2 text-sm" value={auth} onChange={e=>setAuth(e.target.value)}>
          <option value="oauth2">OAuth 2</option><option value="api_key">API key</option><option value="mcp">MCP</option>
        </select>
        <Button loading={add.isPending}>Register connector</Button>
      </form>
      <QueryState query={query} what="connectors">{rows=>rows.length ? rows.map(row=><div key={row.id} className="flex justify-between gap-3 border-b border-border py-3 text-sm"><span>{row.ref}</span><code>{row.auth_type}</code></div>):<EmptyState icon={Plug}>No connectors registered.</EmptyState>}</QueryState>
    </PageBody>
  </Page>;
}

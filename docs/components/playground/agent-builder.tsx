'use client';

import { useMemo, useState } from 'react';
import { Loader2, Play } from 'lucide-react';
import { apiEndpoints } from '@/lib/api-catalog';
import { cn } from '@/lib/cn';
import { ConnectionBar, buildHeaders, joinUrl, useConnection } from './connection';
import {
  Button,
  CodePanel,
  Field,
  Pill,
  PlaygroundFrame,
  Segmented,
  Select,
  Switch,
  TextArea,
  TextInput,
  toJSON,
  type CodeTab,
} from './primitives';
import { sleep } from './sse';

type Provider = 'openai' | 'anthropic' | 'gemini' | 'gateway';
type Memory = 'buffer' | 'window' | 'summary';
type Hooks = 'none' | 'logging' | 'debug' | 'metrics';
type ToolkitId = 'web' | 'data' | 'math' | 'filesystem' | 'shell' | 'git';

const PROVIDERS: Record<Provider, { label: string; model: string; env: string }> = {
  openai: { label: 'OpenAI', model: 'gpt-4o', env: 'OPENAI_API_KEY' },
  anthropic: { label: 'Anthropic', model: 'claude-3-5-sonnet-20241022', env: 'ANTHROPIC_API_KEY' },
  gemini: { label: 'Gemini', model: 'gemini-3-flash-preview', env: 'GEMINI_API_KEY' },
  gateway: { label: 'AI Gateway', model: 'openai/gpt-4o', env: '' },
};

const TOOLKITS: Record<ToolkitId, { label: string; ctor: string; tools: string[]; note: string }> = {
  web: { label: 'Web', ctor: 'WebToolkit()', tools: ['http_get', 'http_post', 'json_api', 'url_encode'], note: 'HTTP + JSON APIs' },
  data: { label: 'Data', ctor: 'DataToolkit()', tools: ['json_parse', 'json_format', 'text_transform', 'template'], note: 'JSON & text' },
  math: { label: 'Math', ctor: 'MathToolkit()', tools: ['calculator', 'statistics', 'convert'], note: 'calculator, stats, units' },
  filesystem: {
    label: 'Files',
    ctor: 'FileToolkit',
    tools: ['read_file', 'write_file', 'list_directory', 'file_info', 'search_files'],
    note: 'sandboxed to allowed paths',
  },
  shell: { label: 'Shell', ctor: 'ShellToolkit', tools: ['run_command', 'which', 'get_env'], note: 'allow-listed commands' },
  git: { label: 'Git', ctor: 'GitToolkit', tools: ['git_status', 'git_log', 'git_diff', 'git_branch'], note: 'read-only repo info' },
};

const DEFAULT_PROMPT_HEAD = `You are a helpful AI assistant that can use tools to accomplish tasks.

When you need to use a tool, respond with a JSON object in this exact format:
{"action": "tool_name", "action_input": {"param1": "value1"}}

When you have the final answer and no more tools are needed, respond with:
{"action": "final_answer", "action_input": "Your final response here"}

Think step by step about what tools you need to use and in what order.
Always explain your reasoning before taking an action.`;

interface Config {
  provider: Provider;
  model: string;
  fallbacks: string;
  persona: string;
  toolkits: ToolkitId[];
  allowedPaths: string;
  allowedCommands: string;
  repoPath: string;
  memory: Memory;
  memorySize: number;
  maxIterations: number;
  hooks: Hooks;
  verbose: boolean;
  task: string;
}

const INITIAL: Config = {
  provider: 'openai',
  model: PROVIDERS.openai.model,
  fallbacks: 'anthropic/claude-sonnet-4-5',
  persona: 'You are a release engineer. Be precise and cite files you read.',
  toolkits: ['math', 'filesystem'],
  allowedPaths: './docs',
  allowedCommands: 'ls, cat, go',
  repoPath: '.',
  memory: 'buffer',
  memorySize: 20,
  maxIterations: 10,
  hooks: 'logging',
  verbose: false,
  task: 'Summarize the CHANGELOG and tell me how many entries it has.',
};

const quoteList = (s: string) =>
  s
    .split(',')
    .map((x) => x.trim())
    .filter(Boolean)
    .map((x) => JSON.stringify(x));

function goCode(c: Config): string {
  const imports = new Set(['context', 'fmt', 'log', 'github.com/nuulab/goflow/pkg/agent', 'github.com/nuulab/goflow/pkg/tools']);
  const lines: string[] = [];

  if (c.provider === 'gateway') {
    imports.add('github.com/nuulab/goflow/pkg/gateway');
    const fb = quoteList(c.fallbacks);
    lines.push(
      '\t// Reads OPENAI_API_KEY, ANTHROPIC_API_KEY, GEMINI_API_KEY and AI_GATEWAY_API_KEY.',
      '\tgw := gateway.NewFromEnv()',
      fb.length
        ? `\tllm := gw.Model(${JSON.stringify(c.model)}, gateway.RoutingOptions{\n\t\tFallbacks: []string{${fb.join(', ')}},\n\t})`
        : `\tllm := gw.Model(${JSON.stringify(c.model)})`,
    );
  } else {
    imports.add('os');
    imports.add(`github.com/nuulab/goflow/pkg/llm/${c.provider}`);
    lines.push(
      `\tllm := ${c.provider}.New(os.Getenv(${JSON.stringify(PROVIDERS[c.provider].env)}), ${c.provider}.WithModel(${JSON.stringify(c.model)}))`,
    );
  }

  lines.push('', '\t// final_answer + think, then the toolkits you picked.', '\tregistry := tools.BuiltinTools()');
  for (const id of c.toolkits) {
    if (id === 'filesystem') {
      lines.push(`\tmust(tools.FileToolkit(${quoteList(c.allowedPaths).join(', ')}).RegisterTo(registry))`);
    } else if (id === 'shell') {
      imports.add('time');
      lines.push(
        '\tshell := tools.DefaultShellConfig() // blocks rm, sudo, chmod, …',
        `\tshell.AllowedCommands = []string{${quoteList(c.allowedCommands).join(', ')}}`,
        '\tshell.Timeout = 15 * time.Second',
        '\tmust(tools.ShellToolkit(shell).RegisterTo(registry))',
      );
    } else if (id === 'git') {
      lines.push(`\tmust(tools.GitToolkit(${JSON.stringify(c.repoPath)}).RegisterTo(registry))`);
    } else {
      lines.push(`\tmust(tools.${TOOLKITS[id].ctor}.RegisterTo(registry))`);
    }
  }

  const opts: string[] = [];
  if (c.persona.trim()) {
    opts.push(
      `\t\t// Keep the default prompt: it defines the JSON action protocol the agent parses.\n\t\tagent.WithSystemPrompt(agent.DefaultConfig().SystemPrompt + "\\n\\n" + ${JSON.stringify(c.persona.trim())}),`,
    );
  }
  if (c.maxIterations !== 10) opts.push(`\t\tagent.WithMaxIterations(${c.maxIterations}),`);
  if (c.memory === 'window') opts.push(`\t\tagent.WithMemory(agent.NewWindowMemory(${c.memorySize})),`);
  if (c.memory === 'summary') opts.push(`\t\tagent.WithMemory(agent.NewSummaryMemory(llm, ${c.memorySize})),`);
  if (c.memory === 'buffer' && c.memorySize !== 20) opts.push(`\t\tagent.WithMemory(agent.NewBufferMemory(${c.memorySize})),`);
  if (c.hooks === 'logging') opts.push('\t\tagent.WithHooks(agent.LoggingHooks(log.Printf)),');
  if (c.hooks === 'debug') opts.push('\t\tagent.WithHooks(agent.DebugHooks()),');
  if (c.hooks === 'metrics') opts.push('\t\tagent.WithHooks(*hooks),');
  if (c.verbose) opts.push('\t\tagent.WithVerbose(true),');

  lines.push('');
  if (c.hooks === 'metrics') lines.push('\thooks, metrics := agent.MetricsHooks()');
  lines.push(opts.length ? `\ta := agent.New(llm, registry,\n${opts.join('\n')}\n\t)` : '\ta := agent.New(llm, registry)');
  lines.push(
    '',
    `\tresult, err := a.Run(context.Background(), ${JSON.stringify(c.task)})`,
    '\tif err != nil {',
    '\t\tlog.Fatal(err)',
    '\t}',
    '\tfmt.Println(result.Output)',
    '\tfmt.Printf("%d iterations, %d tool calls\\n", result.Iterations, len(result.ToolCalls))',
  );
  if (c.hooks === 'metrics') lines.push('\tfmt.Printf("metrics: %+v\\n", metrics)');

  const std = [...imports].filter((i) => !i.includes('/')).sort();
  const ext = [...imports].filter((i) => i.includes('/')).sort();
  const needsMust = c.toolkits.length > 0;

  return `package main

import (
${std.map((i) => `\t"${i}"`).join('\n')}

${ext.map((i) => `\t"${i}"`).join('\n')}
)

func main() {
${lines.join('\n')}
}
${needsMust ? '\nfunc must(err error) {\n\tif err != nil {\n\t\tlog.Fatal(err)\n\t}\n}\n' : ''}`;
}

function promptPreview(c: Config): string {
  const tools = ['final_answer', 'think', ...c.toolkits.flatMap((t) => TOOLKITS[t].tools)];
  const head = c.persona.trim() ? `${DEFAULT_PROMPT_HEAD}\n\n${c.persona.trim()}` : DEFAULT_PROMPT_HEAD;
  return `${head}\n\nAvailable tools:\n${tools.map((t) => `- ${t}: …`).join('\n')}`;
}

function remoteCode(c: Config): string {
  return `import { GoFlowClient } from '@nuulab/goflow';

const client = new GoFlowClient({ baseUrl: 'http://localhost:8080' });

// Server-managed agents use the server's model, tools and max_iterations setting.
await client.createAgent('release-bot');

// Blocking run…
const result = await client.agent('release-bot').run(${JSON.stringify(c.task)});
console.log(result);

// …or stream tokens as they arrive.
for await (const chunk of client.agent('release-bot').runStream(${JSON.stringify(c.task)})) {
  process.stdout.write(chunk);
}`;
}

const mockRun = apiEndpoints.find((e) => e.id === 'agents.run')?.response;

export function AgentBuilder() {
  const [c, setC] = useState<Config>(INITIAL);
  const conn = useConnection();
  const [run, setRun] = useState<{ status: 'idle' | 'running' | 'done' | 'error'; output?: unknown }>({ status: 'idle' });
  const set = <K extends keyof Config>(key: K, value: Config[K]) => setC((prev) => ({ ...prev, [key]: value }));

  const tabs = useMemo<CodeTab[]>(
    () => [
      { label: 'main.go', lang: 'go', code: goCode(c) },
      { label: 'System prompt', lang: 'md', code: promptPreview(c) },
      { label: 'SDK (server agent)', lang: 'ts', code: remoteCode(c) },
    ],
    [c],
  );

  async function runOnServer() {
    setRun({ status: 'running' });
    try {
      if (conn.mode === 'mock') {
        await sleep(900);
        setRun({ status: 'done', output: mockRun });
        return;
      }
      const create = await fetch(joinUrl(conn.baseUrl, '/api/agents'), {
        method: 'POST',
        headers: buildHeaders(conn),
        body: JSON.stringify({ id: 'playground-agent' }),
      });
      if (!create.ok && create.status !== 409) throw new Error(`create agent: ${create.status} ${await create.text()}`);
      const res = await fetch(joinUrl(conn.baseUrl, '/api/agents/playground-agent/run'), {
        method: 'POST',
        headers: buildHeaders(conn),
        body: JSON.stringify({ task: c.task }),
      });
      const body = await res.json().catch(() => null);
      if (!res.ok) throw new Error(`${res.status}: ${toJSON(body)}`);
      setRun({ status: 'done', output: body });
    } catch (e) {
      setRun({ status: 'error', output: e instanceof Error ? e.message : String(e) });
    }
  }

  return (
    <PlaygroundFrame
      title="Agent Builder"
      description="Configure an agent and get a runnable main.go that uses the real pkg/agent and pkg/tools APIs."
    >
      <div className="grid @5xl:grid-cols-[minmax(0,24rem)_minmax(0,1fr)]">
        <div className="flex min-w-0 flex-col gap-4 border-b p-4 @5xl:border-r @5xl:border-b-0">
          <Field label="Model provider">
            <Segmented<Provider>
              label="Model provider"
              size="sm"
              value={c.provider}
              onChange={(provider) => setC((prev) => ({ ...prev, provider, model: PROVIDERS[provider].model }))}
              options={(Object.keys(PROVIDERS) as Provider[]).map((p) => ({ value: p, label: PROVIDERS[p].label }))}
            />
          </Field>
          <div className="grid gap-3 @xl:grid-cols-2 @5xl:grid-cols-1 @6xl:grid-cols-2">
            <Field label={c.provider === 'gateway' ? 'Model spec (provider/model)' : 'Model'}>
              <TextInput value={c.model} onChange={(e) => set('model', e.target.value)} spellCheck={false} />
            </Field>
            {c.provider === 'gateway' && (
              <Field label="Fallbacks">
                <TextInput value={c.fallbacks} onChange={(e) => set('fallbacks', e.target.value)} spellCheck={false} />
              </Field>
            )}
          </div>
          <Field label="Persona (appended to the default protocol prompt)">
            <TextArea rows={3} value={c.persona} onChange={(e) => set('persona', e.target.value)} className="font-sans text-sm" />
          </Field>

          <fieldset className="flex flex-col gap-2">
            <legend className="mb-1.5 text-xs font-medium text-fd-muted-foreground">Toolkits</legend>
            <div className="grid grid-cols-2 gap-1.5">
              {(Object.keys(TOOLKITS) as ToolkitId[]).map((id) => {
                const on = c.toolkits.includes(id);
                return (
                  <button
                    key={id}
                    type="button"
                    aria-pressed={on}
                    onClick={() =>
                      set('toolkits', on ? c.toolkits.filter((t) => t !== id) : [...c.toolkits, id])
                    }
                    className={cn(
                      'rounded-lg border px-2.5 py-1.5 text-left transition',
                      on ? 'border-fd-primary/50 bg-fd-primary/5' : 'hover:bg-fd-accent/60',
                    )}
                  >
                    <span className="block text-sm font-medium">{TOOLKITS[id].label}</span>
                    <span className="block text-[11px] text-fd-muted-foreground">{TOOLKITS[id].note}</span>
                  </button>
                );
              })}
            </div>
            {c.toolkits.includes('filesystem') && (
              <Field label="Allowed paths">
                <TextInput value={c.allowedPaths} onChange={(e) => set('allowedPaths', e.target.value)} spellCheck={false} />
              </Field>
            )}
            {c.toolkits.includes('shell') && (
              <Field label="Allowed commands">
                <TextInput value={c.allowedCommands} onChange={(e) => set('allowedCommands', e.target.value)} spellCheck={false} />
              </Field>
            )}
            {c.toolkits.includes('git') && (
              <Field label="Repository path">
                <TextInput value={c.repoPath} onChange={(e) => set('repoPath', e.target.value)} spellCheck={false} />
              </Field>
            )}
          </fieldset>

          <div className="grid grid-cols-2 gap-3">
            <Field label="Memory">
              <Select<Memory>
                value={c.memory}
                onChange={(v) => set('memory', v)}
                options={[
                  { value: 'buffer', label: 'Buffer (default)' },
                  { value: 'window', label: 'Window' },
                  { value: 'summary', label: 'Summary (LLM)' },
                ]}
              />
            </Field>
            <Field label={`Size: ${c.memorySize}`}>
              <input
                type="range"
                min={5}
                max={100}
                step={5}
                value={c.memorySize}
                onChange={(e) => set('memorySize', Number(e.target.value))}
                className="mt-2 accent-fd-primary"
              />
            </Field>
            <Field label={`Max iterations: ${c.maxIterations}`}>
              <input
                type="range"
                min={1}
                max={50}
                value={c.maxIterations}
                onChange={(e) => set('maxIterations', Number(e.target.value))}
                className="mt-2 accent-fd-primary"
              />
            </Field>
            <Field label="Hooks">
              <Select<Hooks>
                value={c.hooks}
                onChange={(v) => set('hooks', v)}
                options={[
                  { value: 'none', label: 'None' },
                  { value: 'logging', label: 'LoggingHooks' },
                  { value: 'debug', label: 'DebugHooks' },
                  { value: 'metrics', label: 'MetricsHooks' },
                ]}
              />
            </Field>
          </div>
          <Switch checked={c.verbose} onChange={(v) => set('verbose', v)} label="Verbose logging" />
          <Field label="Task">
            <TextArea rows={2} value={c.task} onChange={(e) => set('task', e.target.value)} className="font-sans text-sm" />
          </Field>
        </div>

        <div className="flex min-w-0 flex-col">
          <CodePanel tabs={tabs} className="flex-1" />
          <div className="border-t">
            <ConnectionBar compact />
            <div className="flex flex-col gap-3 p-4">
              <div className="flex items-center gap-2">
                <Button size="sm" onClick={runOnServer} disabled={run.status === 'running' || !c.task.trim()}>
                  {run.status === 'running' ? <Loader2 className="size-3.5 animate-spin" /> : <Play className="size-3.5" />}
                  Run task on server
                </Button>
                {run.status === 'done' && <Pill tone="success">completed</Pill>}
                {run.status === 'error' && <Pill tone="error">failed</Pill>}
              </div>
              {run.output !== undefined && (
                <pre className="max-h-64 overflow-auto rounded-lg border bg-fd-background p-3 font-mono text-xs whitespace-pre-wrap">
                  {toJSON(run.output)}
                </pre>
              )}
            </div>
          </div>
        </div>
      </div>
    </PlaygroundFrame>
  );
}

'use client';

import { useEffect, useMemo, useRef, useState, type FormEvent } from 'react';
import { ArrowUp, Bot, Eraser, Square, User } from 'lucide-react';
import { cn } from '@/lib/cn';
import { ConnectionBar, buildHeaders, joinUrl, useConnection } from './connection';
import { Button, CodePanel, Field, Pill, PlaygroundFrame, TextInput, type CodeTab } from './primitives';
import { readSSE, sleep } from './sse';

interface Message {
  id: number;
  role: 'user' | 'assistant';
  content: string;
}

interface StreamPart {
  type?: string;
  text?: string;
  error?: string;
  usage?: Record<string, number>;
}

const SUGGESTIONS = [
  'How does the AI gateway fail over?',
  'Write a durable approval workflow',
  'Which JS frameworks does the SDK support?',
];

const MOCK_ANSWERS: [RegExp, string][] = [
  [
    /gateway|fail ?over|provider/i,
    'The gateway resolves `provider/model` specs into an ordered list of targets: the primary, your `Fallbacks`, then any Vercel AI Gateway proxy. Providers that failed recently sit in **cooldown** and are tried last. Each attempt records latency, tokens and estimated cost, so `Sort: "latency"` or `"cost"` gets smarter as traffic flows. Try the Gateway Simulator to watch it happen.',
  ],
  [
    /workflow|durable|approval/i,
    'Use `workflow.New("refund")` and chain `.Step(...)`, `.AwaitApproval("manager", []string{"ops@acme.dev"}).Timeout(24 * time.Hour)` and `.Checkpoint(...)`. Durable runs persist state between steps, and `client.resumeWorkflowHook(token, payload)` resumes a paused run from any JS runtime.',
  ],
  [
    /sdk|framework|react|vue|svelte|js/i,
    '`@nuulab/goflow` has zero runtime dependencies. `ChatSession` and `PlatformMonitor` expose `subscribe`/`getSnapshot` for React `useSyncExternalStore`, `watch()` for Vue, Solid and vanilla JS, and `asSvelteStore()` for `$store` syntax. Pass a custom `fetch` for SvelteKit or Next.js server code.',
  ],
];

function mockAnswer(prompt: string) {
  return (
    MOCK_ANSWERS.find(([re]) => re.test(prompt))?.[1] ??
    `GoFlow is a Go framework for AI agents, durable workflows and job queues. You asked: “${prompt}”. Switch the playground to **Live server** to get a real answer from your configured model.`
  );
}

async function* mockStream(prompt: string, signal: AbortSignal): AsyncGenerator<StreamPart> {
  await sleep(350);
  const tokens = mockAnswer(prompt).match(/\S+\s*/g) ?? [];
  for (const token of tokens) {
    if (signal.aborted) return;
    await sleep(18 + Math.random() * 40);
    yield { type: 'text-delta', text: token };
  }
  yield { type: 'result', usage: { prompt_tokens: 42, completion_tokens: tokens.length, total_tokens: 42 + tokens.length } };
}

function render(text: string) {
  // Tiny, safe formatter: **bold** and `code` only (no HTML injection).
  return text.split(/(\*\*[^*]+\*\*|`[^`]+`)/g).map((part, i) =>
    part.startsWith('**') ? (
      <strong key={i}>{part.slice(2, -2)}</strong>
    ) : part.startsWith('`') ? (
      <code key={i} className="rounded bg-fd-muted px-1 font-mono text-[0.85em]">
        {part.slice(1, -1)}
      </code>
    ) : (
      part
    ),
  );
}

export function ChatPlayground() {
  const conn = useConnection();
  const [model, setModel] = useState('openai/gpt-4o-mini');
  const [system, setSystem] = useState('You are a concise assistant for GoFlow developers.');
  const [messages, setMessages] = useState<Message[]>([]);
  const [input, setInput] = useState('');
  const [status, setStatus] = useState<'idle' | 'streaming' | 'error'>('idle');
  const [error, setError] = useState<string | null>(null);
  const [usage, setUsage] = useState<Record<string, number> | null>(null);
  const abortRef = useRef<AbortController | null>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const nextId = useRef(0);

  useEffect(() => {
    scrollRef.current?.scrollTo({ top: scrollRef.current.scrollHeight, behavior: 'smooth' });
  }, [messages]);

  useEffect(() => () => abortRef.current?.abort(), []);

  async function send(text: string) {
    const prompt = text.trim();
    if (!prompt || status === 'streaming') return;
    const history: Message[] = [...messages, { id: nextId.current++, role: 'user', content: prompt }];
    const assistantId = nextId.current++;
    setMessages([...history, { id: assistantId, role: 'assistant', content: '' }]);
    setInput('');
    setError(null);
    setUsage(null);
    setStatus('streaming');

    const controller = new AbortController();
    abortRef.current = controller;
    const append = (delta: string) =>
      setMessages((prev) => prev.map((m) => (m.id === assistantId ? { ...m, content: m.content + delta } : m)));

    try {
      let parts: AsyncGenerator<unknown>;
      if (conn.mode === 'mock') {
        parts = mockStream(prompt, controller.signal);
      } else {
        const res = await fetch(joinUrl(conn.baseUrl, '/api/ai/stream'), {
          method: 'POST',
          headers: buildHeaders(conn),
          signal: controller.signal,
          body: JSON.stringify({
            model: model || undefined,
            system: system || undefined,
            messages: history.map(({ role, content }) => ({ role, content })),
          }),
        });
        if (!res.ok) {
          const body = await res.text();
          throw new Error(`${res.status} ${res.statusText}: ${body}`);
        }
        parts = readSSE(res, controller.signal);
      }
      for await (const raw of parts) {
        const part = raw as StreamPart;
        if (part.type === 'text-delta' && part.text) append(part.text);
        if (part.type === 'error' || part.error) throw new Error(part.error ?? 'stream error');
        if (part.usage) setUsage(part.usage);
      }
      setStatus('idle');
    } catch (e) {
      if (controller.signal.aborted) {
        setStatus('idle');
        return;
      }
      setStatus('error');
      setError(e instanceof Error ? e.message : String(e));
    }
  }

  function onSubmit(e: FormEvent) {
    e.preventDefault();
    void send(input);
  }

  const code = useMemo<CodeTab[]>(() => {
    const opts = `{ model: '${model}', system: ${JSON.stringify(system)} }`;
    return [
      {
        label: 'React',
        lang: 'tsx',
        code: `import { useState, useSyncExternalStore } from 'react';
import { GoFlowClient } from '@nuulab/goflow';

const client = new GoFlowClient({ baseUrl: '' }); // same-origin /api proxy
const chat = client.createChat(${opts});

export function Chat() {
  const state = useSyncExternalStore(chat.subscribe, chat.getSnapshot, chat.getSnapshot);
  const [input, setInput] = useState('');
  return (
    <form onSubmit={(e) => { e.preventDefault(); void chat.send(input); setInput(''); }}>
      {state.messages.map((m) => <p key={m.id}><b>{m.role}:</b> {m.content}</p>)}
      <input value={input} onChange={(e) => setInput(e.target.value)} />
      {state.status === 'streaming' && <button type="button" onClick={chat.stop}>Stop</button>}
    </form>
  );
}`,
      },
      {
        label: 'Vue',
        lang: 'vue',
        code: `<script setup lang="ts">
import { onUnmounted, ref, shallowRef } from 'vue';
import { GoFlowClient } from '@nuulab/goflow';

const chat = new GoFlowClient({ baseUrl: '' }).createChat(${opts});
const state = shallowRef(chat.getSnapshot());
const stop = chat.watch((s) => (state.value = s));
onUnmounted(stop);
const input = ref('');
</script>

<template>
  <p v-for="m in state.messages" :key="m.id"><b>{{ m.role }}:</b> {{ m.content }}</p>
  <form @submit.prevent="chat.send(input); input = ''"><input v-model="input" /></form>
</template>`,
      },
      {
        label: 'Svelte',
        lang: 'svelte',
        code: `<script lang="ts">
  import { GoFlowClient } from '@nuulab/goflow';

  const chat = new GoFlowClient({ baseUrl: '' }).createChat(${opts});
  const state = chat.asSvelteStore();
  let input = '';
</script>

{#each $state.messages as m (m.id)}
  <p><b>{m.role}:</b> {m.content}</p>
{/each}
<form on:submit|preventDefault={() => { chat.send(input); input = ''; }}>
  <input bind:value={input} />
</form>`,
      },
      {
        label: 'cURL',
        lang: 'bash',
        code: `curl -N -X POST http://localhost:8080/api/ai/stream \\
  -H 'Content-Type: application/json' \\
  -d '${JSON.stringify({ model, system, messages: [{ role: 'user', content: 'Hello!' }] })}'`,
      },
    ];
  }, [model, system]);

  return (
    <PlaygroundFrame
      title="AI Chat"
      description="Streams from POST /api/ai/stream: the same endpoint ChatSession uses."
      actions={
        <Button
          variant="ghost"
          size="sm"
          onClick={() => {
            abortRef.current?.abort();
            setMessages([]);
            setUsage(null);
            setError(null);
            setStatus('idle');
          }}
        >
          <Eraser className="size-3.5" /> Clear
        </Button>
      }
    >
      <ConnectionBar />
      <div className="grid gap-3 border-b px-4 py-3 @xl:grid-cols-[14rem_1fr]">
        <Field label="Model (provider/model)">
          <TextInput value={model} onChange={(e) => setModel(e.target.value)} spellCheck={false} />
        </Field>
        <Field label="System prompt">
          <TextInput value={system} onChange={(e) => setSystem(e.target.value)} />
        </Field>
      </div>
      <div className="grid @4xl:grid-cols-[1fr_minmax(0,26rem)]">
        <div className="flex min-h-[26rem] min-w-0 flex-col border-b @4xl:border-r @4xl:border-b-0">
          <div ref={scrollRef} className="flex max-h-[26rem] flex-1 flex-col gap-4 overflow-y-auto p-4" aria-live="polite">
            {messages.length === 0 && (
              <div className="m-auto flex max-w-sm flex-col items-center gap-3 text-center">
                <div className="bg-flow animate-flow-pan grid size-10 place-items-center rounded-xl text-white">
                  <Bot className="size-5" />
                </div>
                <p className="text-sm text-fd-muted-foreground">Ask anything. Try one of these:</p>
                <div className="flex flex-wrap justify-center gap-2">
                  {SUGGESTIONS.map((s) => (
                    <button
                      key={s}
                      type="button"
                      onClick={() => void send(s)}
                      className="rounded-full border px-3 py-1 text-xs transition hover:border-fd-ring hover:bg-fd-accent"
                    >
                      {s}
                    </button>
                  ))}
                </div>
              </div>
            )}
            {messages.map((m) => (
              <div key={m.id} className={cn('flex gap-3', m.role === 'user' && 'flex-row-reverse')}>
                <div
                  className={cn(
                    'grid size-7 shrink-0 place-items-center rounded-lg border',
                    m.role === 'assistant' ? 'bg-fd-primary/10 text-fd-primary' : 'bg-fd-muted',
                  )}
                >
                  {m.role === 'assistant' ? <Bot className="size-3.5" /> : <User className="size-3.5" />}
                </div>
                <div
                  className={cn(
                    'max-w-[85%] rounded-2xl px-3.5 py-2 text-sm leading-relaxed',
                    m.role === 'user' ? 'bg-fd-primary text-fd-primary-foreground' : 'border bg-fd-background',
                  )}
                >
                  {m.content ? render(m.content) : null}
                  {m.role === 'assistant' && status === 'streaming' && m.id === messages.at(-1)?.id && (
                    <span className="animate-blink ml-0.5 inline-block h-4 w-1.5 translate-y-0.5 bg-current" />
                  )}
                </div>
              </div>
            ))}
            {error && (
              <p role="alert" className="rounded-lg border border-fd-error/30 bg-fd-error/5 p-3 text-xs text-fd-error">
                {error}
              </p>
            )}
          </div>
          <form onSubmit={onSubmit} className="flex items-center gap-2 border-t p-3">
            <TextInput
              value={input}
              onChange={(e) => setInput(e.target.value)}
              placeholder="Message GoFlow…"
              aria-label="Message"
              className="py-2"
            />
            {status === 'streaming' ? (
              <Button variant="outline" onClick={() => abortRef.current?.abort()} aria-label="Stop generating">
                <Square className="size-3.5" />
              </Button>
            ) : (
              <Button type="submit" disabled={!input.trim()} aria-label="Send">
                <ArrowUp className="size-4" />
              </Button>
            )}
          </form>
          {usage && (
            <div className="flex flex-wrap gap-1.5 border-t px-3 py-2">
              {Object.entries(usage).map(([k, v]) => (
                <Pill key={k}>
                  {k} {v}
                </Pill>
              ))}
            </div>
          )}
        </div>
        <CodePanel tabs={code} className="min-w-0" />
      </div>
    </PlaygroundFrame>
  );
}

/**
 * Code generator for the SDK playground: one framework × one feature → files.
 * Every snippet uses only the public API of `@nuulab/goflow` and `@nuulab/goflow/ui`.
 */

export type FrameworkId =
  | 'react'
  | 'next'
  | 'vue'
  | 'nuxt'
  | 'svelte'
  | 'sveltekit'
  | 'solid'
  | 'angular'
  | 'astro'
  | 'node'
  | 'vanilla';

export type FeatureId = 'chat' | 'monitor' | 'generate' | 'stream' | 'workflow' | 'queue';

export interface SnippetFile {
  name: string;
  lang: string;
  code: string;
}

export const frameworks: { id: FrameworkId; label: string; server: boolean }[] = [
  { id: 'react', label: 'React', server: false },
  { id: 'next', label: 'Next.js', server: true },
  { id: 'vue', label: 'Vue', server: false },
  { id: 'nuxt', label: 'Nuxt', server: true },
  { id: 'svelte', label: 'Svelte', server: false },
  { id: 'sveltekit', label: 'SvelteKit', server: true },
  { id: 'solid', label: 'Solid', server: false },
  { id: 'angular', label: 'Angular', server: false },
  { id: 'astro', label: 'Astro', server: true },
  { id: 'node', label: 'Node / Bun / Deno', server: true },
  { id: 'vanilla', label: 'Vanilla JS', server: false },
];

export const features: { id: FeatureId; label: string; description: string; reactive: boolean }[] = [
  { id: 'chat', label: 'Streaming chat', description: 'ChatSession store with stop/reload', reactive: true },
  { id: 'monitor', label: 'Live dashboard', description: 'PlatformMonitor polling + WebSocket', reactive: true },
  { id: 'generate', label: 'Generate text', description: 'client.ai.generateText', reactive: false },
  { id: 'stream', label: 'Stream text', description: 'client.ai.streamText (SSE)', reactive: false },
  { id: 'workflow', label: 'Run a workflow', description: 'start + stream step results', reactive: false },
  { id: 'queue', label: 'Enqueue a job', description: 'queue.enqueue + stats', reactive: false },
];

export interface SnippetOptions {
  model: string;
  baseUrl: string;
}

/* ───────────────────────── Shared pieces ───────────────────────── */

const browserClient = `import { GoFlowClient } from '@nuulab/goflow';

// '' = same-origin: proxy /api/* to your GoFlow server (keeps API keys server-side).
export const client = new GoFlowClient({ baseUrl: '' });`;

const serverClient = (o: SnippetOptions) => `import { GoFlowClient } from '@nuulab/goflow';

export const client = new GoFlowClient({
  baseUrl: process.env.GOFLOW_URL ?? '${o.baseUrl}',
  apiKey: process.env.GOFLOW_API_KEY,
});`;

function storeFactory(feature: FeatureId, o: SnippetOptions) {
  return feature === 'chat'
    ? `client.createChat({ model: '${o.model}', system: 'You are a helpful assistant.' })`
    : `client.createMonitor({ pollIntervalMs: 5000 })`;
}

/** The async body each imperative feature runs. `emit` receives incremental text. */
function action(feature: FeatureId, o: SnippetOptions): { signature: string; body: string } {
  switch (feature) {
    case 'generate':
      return {
        signature: 'run(prompt: string): Promise<string>',
        body: `const { text, usage } = await client.ai.generateText({ model: '${o.model}', prompt });
console.log('tokens', usage);
return text;`,
      };
    case 'stream':
      return {
        signature: 'run(prompt: string, emit: (text: string) => void, signal?: AbortSignal): Promise<void>',
        body: `for await (const part of client.ai.streamText({ model: '${o.model}', prompt }, { signal })) {
  // error parts are thrown as GoFlowError; break/return closes the request
  if (part.type === 'text-delta' && part.text) emit(part.text);
}`,
      };
    case 'workflow':
      return {
        signature: 'run(orderId: string, emit: (line: string) => void): Promise<void>',
        body: `const run = await client.workflow('order-fulfillment').start({ order_id: orderId });
emit(\`started \${run.id}\`);
for await (const chunk of client.workflow(run.id).stream()) {
  emit(JSON.stringify(chunk));
}`,
      };
    default:
      return {
        signature: 'run(to: string): Promise<string>',
        body: `const job = await client.queue.enqueue('send_email', { to, template: 'welcome' }, { priority: 5 });
const stats = await client.queue.stats();
return \`job \${job.id} queued (\${stats.pending} pending)\`;`,
      };
  }
}

const indent = (code: string, n: number) =>
  code
    .split('\n')
    .map((l) => (l ? ' '.repeat(n) + l : l))
    .join('\n');

const streams = (f: FeatureId) => f === 'stream' || f === 'workflow';

/** Library file defining `run` for imperative features. */
function actionFile(feature: FeatureId, o: SnippetOptions, path: string, server: boolean): SnippetFile {
  const { signature, body } = action(feature, o);
  return {
    name: path,
    lang: 'ts',
    code: `${server ? serverClient(o) : browserClient}

export async function ${signature} {
${indent(body, 2)}
}`,
  };
}

/* ───────────────────────── Reactive (chat / monitor) ───────────────────────── */

function reactiveView(feature: FeatureId, fw: FrameworkId): string {
  if (feature === 'chat') {
    switch (fw) {
      case 'vue':
      case 'nuxt':
        return `  <p v-for="m in state.messages" :key="m.id"><b>{{ m.role }}:</b> {{ m.content }}</p>
  <p v-if="state.error" class="error">{{ state.error }}</p>
  <form @submit.prevent="submit">
    <input v-model="input" placeholder="Ask anything" />
    <button v-if="state.status === 'streaming'" type="button" @click="chat.stop()">Stop</button>
    <button v-else>Send</button>
  </form>`;
      case 'svelte':
      case 'sveltekit':
        return `{#each $state.messages as m (m.id)}
  <p><b>{m.role}:</b> {m.content}</p>
{/each}
<form on:submit|preventDefault={submit}>
  <input bind:value={input} placeholder="Ask anything" />
  {#if $state.status === 'streaming'}
    <button type="button" on:click={() => chat.stop()}>Stop</button>
  {:else}
    <button>Send</button>
  {/if}
</form>`;
      default:
        return '';
    }
  }
  switch (fw) {
    case 'vue':
    case 'nuxt':
      return `  <p v-if="state.loading && !state.stats">Loading…</p>
  <dl v-if="state.stats">
    <dt>Pending</dt><dd>{{ state.stats.pending }}</dd>
    <dt>Failed</dt><dd>{{ state.stats.failed }}</dd>
    <dt>DLQ</dt><dd>{{ state.stats.dlq_size }}</dd>
  </dl>
  <ul><li v-for="p in state.gatewayProviders" :key="p.name">{{ p.name }}: {{ p.stats.successes }}/{{ p.stats.requests }} ok</li></ul>`;
    case 'svelte':
    case 'sveltekit':
      return `{#if $state.stats}
  <dl>
    <dt>Pending</dt><dd>{$state.stats.pending}</dd>
    <dt>Failed</dt><dd>{$state.stats.failed}</dd>
    <dt>DLQ</dt><dd>{$state.stats.dlq_size}</dd>
  </dl>
{/if}
<ul>
  {#each $state.gatewayProviders as p (p.name)}
    <li>{p.name}: {p.stats.successes}/{p.stats.requests} ok</li>
  {/each}
</ul>`;
    default:
      return '';
  }
}

function reactive(fw: FrameworkId, feature: FeatureId, o: SnippetOptions): SnippetFile[] {
  const chat = feature === 'chat';
  const store = chat ? 'chat' : 'monitor';
  const factory = storeFactory(feature, o);
  const lifecycleStart = chat ? '' : `${store}.start();`;
  const stopCall = chat ? `${store}.stop()` : `${store}.destroy()`;

  switch (fw) {
    case 'react':
    case 'next': {
      const jsx = chat
        ? `    <form onSubmit={(e) => { e.preventDefault(); void ${store}.send(input); setInput(''); }}>
      {state.messages.map((m) => (
        <p key={m.id}><b>{m.role}:</b> {m.content}</p>
      ))}
      {state.error && <p role="alert">{state.error}</p>}
      <input value={input} onChange={(e) => setInput(e.target.value)} placeholder="Ask anything" />
      {state.status === 'streaming'
        ? <button type="button" onClick={() => ${store}.stop()}>Stop</button>
        : <button>Send</button>}
    </form>`
        : `    <section>
      {state.error && <p role="alert">{state.error}</p>}
      {state.stats && (
        <dl>
          <dt>Pending</dt><dd>{state.stats.pending}</dd>
          <dt>Failed</dt><dd>{state.stats.failed}</dd>
          <dt>DLQ</dt><dd>{state.stats.dlq_size}</dd>
        </dl>
      )}
      <ul>
        {state.gatewayProviders.map((p) => (
          <li key={p.name}>{p.name}: {p.stats.successes}/{p.stats.requests} ok</li>
        ))}
      </ul>
    </section>`;
      const file = fw === 'next' ? `app/${chat ? 'chat' : 'ops'}/${chat ? 'chat' : 'dashboard'}.tsx` : `src/${chat ? 'Chat' : 'Dashboard'}.tsx`;
      const files: SnippetFile[] = [
        {
          name: file,
          lang: 'tsx',
          code: `${fw === 'next' ? "'use client';\n\n" : ''}import { useEffect, useState, useSyncExternalStore } from 'react';
import { client } from '${fw === 'next' ? '@/lib/goflow' : './goflow'}';

const ${store} = ${factory};

export function ${chat ? 'Chat' : 'Dashboard'}() {
  const state = useSyncExternalStore(${store}.subscribe, ${store}.getSnapshot, ${store}.getSnapshot);
${chat ? "  const [input, setInput] = useState('');\n" : ''}
  useEffect(() => {
    ${lifecycleStart ? `${lifecycleStart}\n    ` : ''}return () => ${stopCall};
  }, []);

  return (
${jsx}
  );
}`,
        },
        { name: fw === 'next' ? 'lib/goflow.ts' : 'src/goflow.ts', lang: 'ts', code: browserClient },
      ];
      if (fw === 'next') {
        files.push({
          name: 'next.config.ts',
          lang: 'ts',
          code: `import type { NextConfig } from 'next';

// Same-origin proxy: the browser calls /api/*, Next forwards it to GoFlow.
const config: NextConfig = {
  async rewrites() {
    return [{ source: '/api/:path*', destination: \`\${process.env.GOFLOW_URL ?? '${o.baseUrl}'}/api/:path*\` }];
  },
};

export default config;`,
        });
      }
      return files;
    }
    case 'vue':
    case 'nuxt':
      return [
        {
          name: fw === 'nuxt' ? `components/${chat ? 'Chat' : 'Dashboard'}.client.vue` : `src/${chat ? 'Chat' : 'Dashboard'}.vue`,
          lang: 'vue',
          code: `<script setup lang="ts">
import { onMounted, onUnmounted, ref, shallowRef } from 'vue';
import { client } from '${fw === 'nuxt' ? '~/utils/goflow' : './goflow'}';

const ${store} = ${factory};
const state = shallowRef(${store}.getSnapshot());
let unwatch = () => {};
${chat ? "const input = ref('');\nfunction submit() {\n  void chat.send(input.value);\n  input.value = '';\n}\n" : ''}
onMounted(() => {
  unwatch = ${store}.watch((s) => (state.value = s));${lifecycleStart ? `\n  ${lifecycleStart}` : ''}
});
onUnmounted(() => {
  unwatch();
  ${stopCall};
});
</script>

<template>
${reactiveView(feature, fw)}
</template>`,
        },
        { name: fw === 'nuxt' ? 'utils/goflow.ts' : 'src/goflow.ts', lang: 'ts', code: browserClient },
      ];
    case 'svelte':
    case 'sveltekit':
      return [
        {
          name: fw === 'sveltekit' ? `src/routes/${chat ? 'chat' : 'ops'}/+page.svelte` : `src/${chat ? 'Chat' : 'Dashboard'}.svelte`,
          lang: 'svelte',
          code: `<script lang="ts">
  import { onDestroy, onMount } from 'svelte';
  import { client } from '${fw === 'sveltekit' ? '$lib/goflow' : './goflow'}';

  const ${store} = ${factory};
  const state = ${store}.asSvelteStore(); // use as $state
${chat ? "  let input = '';\n  function submit() {\n    chat.send(input);\n    input = '';\n  }\n" : ''}${lifecycleStart ? `  onMount(() => ${store}.start());\n` : ''}  onDestroy(() => ${stopCall});
</script>

${reactiveView(feature, fw)}`,
        },
        { name: fw === 'sveltekit' ? 'src/lib/goflow.ts' : 'src/goflow.ts', lang: 'ts', code: browserClient },
      ];
    case 'solid':
      return [
        {
          name: `src/${chat ? 'Chat' : 'Dashboard'}.tsx`,
          lang: 'tsx',
          code: `import { createSignal, For, onCleanup, onMount, Show } from 'solid-js';
import { client } from './goflow';

export function ${chat ? 'Chat' : 'Dashboard'}() {
  const ${store} = ${factory};
  const [state, setState] = createSignal(${store}.getSnapshot());
${chat ? "  const [input, setInput] = createSignal('');\n" : ''}
  onMount(() => {
    const unwatch = ${store}.watch(setState);${lifecycleStart ? `\n    ${lifecycleStart}` : ''}
    onCleanup(() => {
      unwatch();
      ${stopCall};
    });
  });

  return ${
    chat
      ? `(
    <form onSubmit={(e) => { e.preventDefault(); void chat.send(input()); setInput(''); }}>
      <For each={state().messages}>{(m) => <p><b>{m.role}:</b> {m.content}</p>}</For>
      <input value={input()} onInput={(e) => setInput(e.currentTarget.value)} />
      <Show when={state().status === 'streaming'} fallback={<button>Send</button>}>
        <button type="button" onClick={() => chat.stop()}>Stop</button>
      </Show>
    </form>
  );`
      : `(
    <Show when={state().stats} fallback={<p>Loading…</p>}>
      {(stats) => <p>{stats().pending} pending · {stats().failed} failed · {stats().dlq_size} in DLQ</p>}
    </Show>
  );`
  }
}`,
        },
        { name: 'src/goflow.ts', lang: 'ts', code: browserClient },
      ];
    case 'angular':
      return [
        {
          name: `src/app/${chat ? 'chat' : 'dashboard'}.component.ts`,
          lang: 'ts',
          code: `import { Component, DestroyRef, inject, signal } from '@angular/core';
${chat ? "import { FormsModule } from '@angular/forms';\n" : ''}import { client } from './goflow';

@Component({
  selector: 'app-${chat ? 'chat' : 'dashboard'}',
  standalone: true,${chat ? '\n  imports: [FormsModule],' : ''}
  template: \`${
    chat
      ? `
    @for (m of state().messages; track m.id) {
      <p><b>{{ m.role }}:</b> {{ m.content }}</p>
    }
    <form (ngSubmit)="submit()">
      <input [(ngModel)]="input" name="input" />
      @if (state().status === 'streaming') {
        <button type="button" (click)="chat.stop()">Stop</button>
      } @else {
        <button>Send</button>
      }
    </form>`
      : `
    @if (state().stats; as stats) {
      <p>{{ stats.pending }} pending · {{ stats.failed }} failed · {{ stats.dlq_size }} in DLQ</p>
    }`
  }
  \`,
})
export class ${chat ? 'Chat' : 'Dashboard'}Component {
  readonly ${store} = ${factory};
  readonly state = signal(this.${store}.getSnapshot());
${chat ? "  input = '';\n" : ''}
  constructor() {
    const unwatch = this.${store}.watch((s) => this.state.set(s));${lifecycleStart ? `\n    this.${lifecycleStart}` : ''}
    inject(DestroyRef).onDestroy(() => {
      unwatch();
      this.${stopCall};
    });
  }
${chat ? "\n  submit() {\n    void this.chat.send(this.input);\n    this.input = '';\n  }\n" : ''}}`,
        },
        { name: 'src/app/goflow.ts', lang: 'ts', code: browserClient },
      ];
    case 'astro':
      return [
        {
          name: `src/pages/${chat ? 'chat' : 'ops'}.astro`,
          lang: 'astro',
          code: `---
// Static shell; the island below hydrates in the browser.
---
<${chat ? 'form id="chat"' : 'section id="ops"'}>
  <output id="out"></output>${chat ? '\n  <input name="q" placeholder="Ask anything" />\n  <button>Send</button>' : ''}
</${chat ? 'form' : 'section'}>

<script>
  import { client } from '../lib/goflow';

  const ${store} = ${factory};
  const out = document.getElementById('out')!;
  ${store}.watch((s) => {
    out.textContent = ${
      chat
        ? "s.messages.map((m) => `${m.role}: ${m.content}`).join('\\n')"
        : "s.stats ? `${s.stats.pending} pending · ${s.stats.failed} failed` : 'Loading…'"
    };
  });${lifecycleStart ? `\n  ${lifecycleStart}` : ''}${
    chat
      ? `
  document.getElementById('chat')!.addEventListener('submit', (e) => {
    e.preventDefault();
    const form = e.currentTarget as HTMLFormElement;
    void chat.send(new FormData(form).get('q') as string);
    form.reset();
  });`
      : ''
  }
</script>`,
        },
        { name: 'src/lib/goflow.ts', lang: 'ts', code: browserClient },
      ];
    case 'node':
      return [
        {
          name: chat ? 'chat.ts' : 'monitor.ts',
          lang: 'ts',
          code: `import { GoFlowClient } from '@nuulab/goflow';

const client = new GoFlowClient({ baseUrl: process.env.GOFLOW_URL ?? '${o.baseUrl}' });
const ${store} = ${factory};

${
  chat
    ? `let printed = 0;
chat.subscribe((s) => {
  const last = s.messages.at(-1);
  if (last?.role === 'assistant') {
    process.stdout.write(last.content.slice(printed));
    printed = last.content.length;
  }
});

await chat.send('Explain durable workflows in two sentences.');
console.log('\\n', chat.getSnapshot().usage);`
    : `monitor.subscribe((s) => {
  if (s.stats) console.log(new Date().toISOString(), s.stats.pending, 'pending', s.stats.failed, 'failed');
});
monitor.start();
process.on('SIGINT', () => {
  monitor.destroy();
  process.exit(0);
});`
}`,
        },
      ];
    default:
      return [
        {
          name: 'index.html',
          lang: 'html',
          code: `<${chat ? 'form id="chat"' : 'section id="ops"'}>
  <pre id="out"></pre>${chat ? '\n  <input name="q" placeholder="Ask anything" />\n  <button>Send</button>' : ''}
</${chat ? 'form' : 'section'}>

<script type="module">
  // Serve the SDK's ESM build yourself: node_modules/@nuulab/goflow/dist/index.mjs
  import { GoFlowClient } from '/vendor/goflow/index.mjs';

  const client = new GoFlowClient({ baseUrl: '${o.baseUrl}' });
  const ${store} = ${factory};
  const out = document.getElementById('out');

  ${store}.watch((s) => {
    out.textContent = ${
      chat
        ? "s.messages.map((m) => `${m.role}: ${m.content}`).join('\\n')"
        : "s.stats ? JSON.stringify(s.stats, null, 2) : 'Loading…'"
    };
  });${lifecycleStart ? `\n  ${lifecycleStart}` : ''}${
    chat
      ? `
  document.getElementById('chat').addEventListener('submit', (e) => {
    e.preventDefault();
    chat.send(new FormData(e.target).get('q'));
    e.target.reset();
  });`
      : ''
  }
</script>`,
        },
      ];
  }
}

/* ───────────────────────── Imperative (generate / stream / workflow / queue) ───────────────────────── */

const inputFor: Record<FeatureId, string> = {
  chat: '',
  monitor: '',
  generate: "'Write a haiku about goroutines'",
  stream: "'Explain backpressure in one paragraph'",
  workflow: "'ord_42'",
  queue: "'ada@example.com'",
};

function imperative(fw: FrameworkId, feature: FeatureId, o: SnippetOptions): SnippetFile[] {
  const s = streams(feature);
  const arg = inputFor[feature];
  const call = s ? `run(${arg}, (t) => ${feature === 'stream' ? 'setOut((o) => o + t)' : "setOut((o) => o + t + '\\n')"})` : `run(${arg}).then(setOut)`;

  switch (fw) {
    case 'react':
    case 'solid': {
      const solid = fw === 'solid';
      return [
        {
          name: 'src/Demo.tsx',
          lang: 'tsx',
          code: `import { ${solid ? 'createSignal' : 'useState'} } from '${solid ? 'solid-js' : 'react'}';
import { run } from './goflow';

export function Demo() {
  const [out, setOut] = ${solid ? "createSignal('')" : "useState('')"};
  return (
    <>
      <button onClick={() => { setOut(''); void ${call}; }}>Run</button>
      <pre>{out${solid ? '()' : ''}}</pre>
    </>
  );
}`,
        },
        actionFile(feature, o, 'src/goflow.ts', false),
      ];
    }
    case 'vue':
      return [
        {
          name: 'src/Demo.vue',
          lang: 'vue',
          code: `<script setup lang="ts">
import { ref } from 'vue';
import { run } from './goflow';

const out = ref('');
async function go() {
  out.value = '';
  ${s ? `await run(${arg}, (t) => (out.value += t${feature === 'workflow' ? " + '\\n'" : ''}));` : `out.value = await run(${arg});`}
}
</script>

<template>
  <button @click="go">Run</button>
  <pre>{{ out }}</pre>
</template>`,
        },
        actionFile(feature, o, 'src/goflow.ts', false),
      ];
    case 'svelte':
      return [
        {
          name: 'src/Demo.svelte',
          lang: 'svelte',
          code: `<script lang="ts">
  import { run } from './goflow';

  let out = '';
  async function go() {
    out = '';
    ${s ? `await run(${arg}, (t) => (out += t${feature === 'workflow' ? " + '\\n'" : ''}));` : `out = await run(${arg});`}
  }
</script>

<button on:click={go}>Run</button>
<pre>{out}</pre>`,
        },
        actionFile(feature, o, 'src/goflow.ts', false),
      ];
    case 'angular':
      return [
        {
          name: 'src/app/demo.component.ts',
          lang: 'ts',
          code: `import { Component, signal } from '@angular/core';
import { run } from './goflow';

@Component({
  selector: 'app-demo',
  standalone: true,
  template: \`<button (click)="go()">Run</button><pre>{{ out() }}</pre>\`,
})
export class DemoComponent {
  readonly out = signal('');

  async go() {
    this.out.set('');
    ${s ? `await run(${arg}, (t) => this.out.update((o) => o + t${feature === 'workflow' ? " + '\\n'" : ''}));` : `this.out.set(await run(${arg}));`}
  }
}`,
        },
        actionFile(feature, o, 'src/app/goflow.ts', false),
      ];
    case 'next':
      return s
        ? [
            {
              name: 'app/api/demo/route.ts',
              lang: 'ts',
              code: `import { run } from '@/lib/goflow';

// Pipe GoFlow's stream through a Route Handler; secrets never reach the browser.
export async function POST(req: Request) {
  const { input } = (await req.json()) as { input: string };
  const encoder = new TextEncoder();
  const body = new ReadableStream({
    async start(controller) {
      try {
        await run(input, (t) => controller.enqueue(encoder.encode(t${feature === 'workflow' ? " + '\\n'" : ''}))${feature === 'stream' ? ', req.signal' : ''});
      } catch (err) {
        controller.error(err);
        return;
      }
      controller.close();
    },
  });
  return new Response(body, { headers: { 'Content-Type': 'text/plain; charset=utf-8' } });
}`,
            },
            actionFile(feature, o, 'lib/goflow.ts', true),
          ]
        : [
            {
              name: 'app/demo/page.tsx',
              lang: 'tsx',
              code: `import { run } from '@/lib/goflow';

// Server Component: runs on the server at request time.
export default async function Page() {
  const out = await run(${arg});
  return <pre>{out}</pre>;
}`,
            },
            actionFile(feature, o, 'lib/goflow.ts', true),
          ];
    case 'nuxt':
      return [
        {
          name: 'server/api/demo.post.ts',
          lang: 'ts',
          code: s
            ? `import { run } from '../utils/goflow';

export default defineEventHandler(async (event) => {
  const { input } = await readBody<{ input: string }>(event);
  const encoder = new TextEncoder();
  return new ReadableStream({
    async start(controller) {
      await run(input, (t) => controller.enqueue(encoder.encode(t)));
      controller.close();
    },
  });
});`
            : `import { run } from '../utils/goflow';

export default defineEventHandler(async (event) => {
  const { input } = await readBody<{ input: string }>(event);
  return { output: await run(input) };
});`,
        },
        actionFile(feature, o, 'server/utils/goflow.ts', true),
      ];
    case 'sveltekit':
      return [
        {
          name: 'src/routes/demo/+page.server.ts',
          lang: 'ts',
          code: `import { GoFlowClient } from '@nuulab/goflow';
import { env } from '$env/dynamic/private';
import type { PageServerLoad } from './$types';

export const load: PageServerLoad = async ({ fetch }) => {
  // SvelteKit's fetch: inherits cookies and works during SSR.
  const client = new GoFlowClient({ baseUrl: env.GOFLOW_URL, apiKey: env.GOFLOW_API_KEY, fetch });
${indent(
  feature === 'generate'
    ? `const { text } = await client.ai.generateText({ model: '${o.model}', prompt: ${arg} });
return { text };`
    : feature === 'queue'
      ? `const job = await client.queue.enqueue('send_email', { to: ${arg} });
return { jobId: job.id, stats: await client.queue.stats() };`
      : feature === 'workflow'
        ? `const run = await client.workflow('order-fulfillment').start({ order_id: ${arg} });
return { runId: run.id }; // stream it from the browser with client.workflow(runId).stream()`
        : `let text = '';
for await (const part of client.ai.streamText({ model: '${o.model}', prompt: ${arg} })) {
  if (part.type === 'text-delta') text += part.text ?? '';
}
return { text }; // or stream to the browser from a +server.ts endpoint`,
  2,
)}
};`,
        },
      ];
    case 'astro':
      return [
        {
          name: 'src/pages/demo.astro',
          lang: 'astro',
          code: `---
import { run } from '../lib/goflow';

${s ? `let out = '';\nawait run(${arg}, (t) => (out += t${feature === 'workflow' ? " + '\\n'" : ''}));` : `const out = await run(${arg});`}
---
<pre>{out}</pre>`,
        },
        actionFile(feature, o, 'src/lib/goflow.ts', true),
      ];
    case 'node':
      return [
        {
          name: 'script.ts',
          lang: 'ts',
          code: `import { GoFlowClient } from '@nuulab/goflow';

const client = new GoFlowClient({
  baseUrl: process.env.GOFLOW_URL ?? '${o.baseUrl}',
  apiKey: process.env.GOFLOW_API_KEY,
});

${
  feature === 'generate'
    ? `const { text } = await client.ai.generateText({ model: '${o.model}', prompt: ${arg} });
console.log(text);`
    : feature === 'stream'
      ? `const controller = new AbortController();
process.on('SIGINT', () => controller.abort());

for await (const part of client.ai.streamText({ model: '${o.model}', prompt: ${arg} }, { signal: controller.signal })) {
  if (part.type === 'text-delta') process.stdout.write(part.text ?? '');
}`
      : feature === 'workflow'
        ? `const run = await client.workflow('order-fulfillment').start({ order_id: ${arg} });
for await (const chunk of client.workflow(run.id).stream()) {
  console.log(chunk);
}`
        : `const job = await client.queue.enqueue('send_email', { to: ${arg} }, { priority: 5 });
console.log(job.id, await client.queue.stats());`
}`,
        },
      ];
    default:
      return [
        {
          name: 'index.html',
          lang: 'html',
          code: `<button id="run">Run</button>
<pre id="out"></pre>

<script type="module">
  // Serve the SDK's ESM build yourself: node_modules/@nuulab/goflow/dist/index.mjs
  import { GoFlowClient } from '/vendor/goflow/index.mjs';

  const client = new GoFlowClient({ baseUrl: '${o.baseUrl}' });
  const out = document.getElementById('out');

  document.getElementById('run').addEventListener('click', async () => {
    out.textContent = '';
${indent(
  feature === 'generate'
    ? `const { text } = await client.ai.generateText({ model: '${o.model}', prompt: ${arg} });
out.textContent = text;`
    : feature === 'stream'
      ? `for await (const part of client.ai.streamText({ model: '${o.model}', prompt: ${arg} })) {
  if (part.type === 'text-delta') out.textContent += part.text ?? '';
}`
      : feature === 'workflow'
        ? `const run = await client.workflow('order-fulfillment').start({ order_id: ${arg} });
for await (const chunk of client.workflow(run.id).stream()) {
  out.textContent += JSON.stringify(chunk) + '\\n';
}`
        : `const job = await client.queue.enqueue('send_email', { to: ${arg} });
out.textContent = \`queued \${job.id}\`;`,
  4,
)}
  });
</script>`,
        },
      ];
  }
}

export function generateSnippet(fw: FrameworkId, feature: FeatureId, o: SnippetOptions): SnippetFile[] {
  const isReactive = features.find((f) => f.id === feature)?.reactive ?? false;
  return isReactive ? reactive(fw, feature, o) : imperative(fw, feature, o);
}

export function installCommand(fw: FrameworkId): string {
  const install = `# .npmrc: @nuulab:registry=https://npm.pkg.github.com
npm install @nuulab/goflow`;
  return fw === 'vanilla' ? `${install}\ncp node_modules/@nuulab/goflow/dist/index.mjs public/vendor/goflow/` : install;
}

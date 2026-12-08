// Framework-overhead benchmark for the Vercel AI SDK.
//
// Every task uses MockLanguageModelV4 from `ai/test`: no network, no real
// model, zero model latency. The mock decides its reply from the prompt it
// receives (how many tool results it already holds), exactly like the mocks of
// the other runners in ../, so every framework runs the same conversation.
//
// Usage: node bench.mjs [--iters N] [--warmup N] [--coldstart]
// Prints one JSON object on stdout (see ../README.md for the schema).
import { execFileSync } from 'node:child_process';
import { readFileSync } from 'node:fs';
import { performance } from 'node:perf_hooks';
import { generateText, isStepCount, tool } from 'ai';
import { MockLanguageModelV4 } from 'ai/test';
import { z } from 'zod';

const args = process.argv.slice(2);
const flag = (name, def) => {
  const i = args.indexOf(name);
  return i >= 0 ? Number(args[i + 1]) : def;
};
const ITERS = flag('--iters', 200);
const WARMUP = flag('--warmup', 50);
const COLDSTART = args.includes('--coldstart');

const AGENT_TOOL_CALLS = 10;
const FANOUT = 100;
const SLOW_TOOL_MS = 10;

const usage = {
  inputTokens: { total: 1, noCache: 1, cacheRead: 0, cacheWrite: 0 },
  outputTokens: { total: 1, text: 1, reasoning: 0 },
};

function countToolResults(prompt) {
  let n = 0;
  for (const m of prompt) {
    if (m.role !== 'tool') continue;
    for (const p of m.content) if (p.type === 'tool-result') n++;
  }
  return n;
}

function toolCall(id) {
  return { type: 'tool-call', toolCallId: `call_${id}`, toolName: 'echo', input: JSON.stringify({ i: id }) };
}

function textReply(text) {
  return { content: [{ type: 'text', text }], finishReason: { unified: 'stop', raw: 'stop' }, usage, warnings: [] };
}

// Agent loop model: one tool call per turn until it holds 10 results.
const loopModel = new MockLanguageModelV4({
  doGenerate: async ({ prompt }) => {
    const n = countToolResults(prompt);
    if (n >= AGENT_TOOL_CALLS) return textReply('done');
    return { content: [toolCall(n)], finishReason: { unified: 'tool-calls', raw: 'tool_calls' }, usage, warnings: [] };
  },
});

// Fan-out model: 100 tool calls in the first turn, then a final answer.
const fanoutModel = new MockLanguageModelV4({
  doGenerate: async ({ prompt }) => {
    if (countToolResults(prompt) > 0) return textReply('joined');
    const content = [];
    for (let i = 0; i < FANOUT; i++) content.push(toolCall(i));
    return { content, finishReason: { unified: 'tool-calls', raw: 'tool_calls' }, usage, warnings: [] };
  },
});

const echo = tool({
  description: 'Echo the input index',
  inputSchema: z.object({ i: z.number() }),
  execute: async ({ i }) => `ok ${i}`,
});
const sleep = (ms) => new Promise((r) => setTimeout(r, ms));
const slowEcho = tool({
  description: 'Echo the input index after a fixed delay',
  inputSchema: z.object({ i: z.number() }),
  execute: async ({ i }) => {
    await sleep(SLOW_TOOL_MS);
    return `ok ${i}`;
  },
});

async function agentLoop() {
  const r = await generateText({
    model: loopModel,
    prompt: 'run',
    tools: { echo },
    stopWhen: isStepCount(AGENT_TOOL_CALLS + 2),
  });
  if (r.text !== 'done' || r.steps.length !== AGENT_TOOL_CALLS + 1) throw new Error(`agent_loop: bad result (${r.steps.length} steps)`);
  return r;
}

async function fanout(t) {
  const r = await generateText({ model: fanoutModel, prompt: 'run', tools: { echo: t }, stopWhen: isStepCount(3) });
  if (r.text !== 'joined' || r.steps[0].toolResults.length !== FANOUT) throw new Error('fanout: bad result');
  return r;
}

function stats(samples) {
  const s = [...samples].sort((a, b) => a - b);
  const q = (p) => s[Math.min(s.length - 1, Math.floor(p * s.length))];
  const mean = s.reduce((a, b) => a + b, 0) / s.length;
  return { unit: 'us', n: s.length, median: q(0.5), p95: q(0.95), mean, min: s[0], max: s[s.length - 1] };
}

async function measure(fn, iters, warmup) {
  for (let i = 0; i < warmup; i++) await fn();
  const out = [];
  for (let i = 0; i < iters; i++) {
    const t0 = performance.now();
    await fn();
    out.push((performance.now() - t0) * 1000);
  }
  return stats(out);
}

function rssKB() {
  return Number(execFileSync('ps', ['-o', 'rss=', '-p', String(process.pid)]).toString().trim());
}

const aiVersion = JSON.parse(readFileSync(new URL('./node_modules/ai/package.json', import.meta.url))).version;
const meta = {
  framework: 'vercel-ai',
  name: 'Vercel AI SDK',
  version: aiVersion,
  runtime: `node ${process.versions.node}`,
};

if (COLDSTART) {
  await agentLoop();
  process.stdout.write(JSON.stringify({ ...meta, coldstart: true }) + '\n');
  process.exit(0);
}

const tasks = {};
tasks.agent_loop = await measure(agentLoop, ITERS, WARMUP);
const rssAfterWarmup = rssKB();
tasks.fanout_0ms = await measure(() => fanout(echo), ITERS, WARMUP);
tasks.fanout_10ms = await measure(() => fanout(slowEcho), Math.max(5, Math.floor(ITERS / 20)), 1);
tasks.workflow = { skipped: 'The AI SDK (`ai` package) has no workflow/pipeline primitive; Vercel ships durable workflows as a separate product (Workflow DevKit), which is not benchmarked here.' };
tasks.queue = { skipped: 'No in-process job queue in the AI SDK.' };

process.stdout.write(
  JSON.stringify({
    ...meta,
    tasks,
    memory: { rss_after_warmup_kb: rssAfterWarmup, peak_rss_kb: Math.round(process.resourceUsage().maxRSS) },
  }) + '\n',
);

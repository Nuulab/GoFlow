#!/usr/bin/env node
// Evaluates docs search on natural-language questions and pasted passages.
// Every case names the page(s) that answer it; a case passes when one of
// them is in the top 3 pages.
//
//   node scripts/eval-search.mjs                  new engine (and the old one, for comparison)
//   node scripts/eval-search.mjs --verbose        print the top 3 of every case
//   node scripts/eval-search.mjs --live <origin>  query a running site's /api/search instead
//   node scripts/eval-search.mjs --no-baseline    skip the old engine
//   node scripts/eval-search.mjs --query "<q>"    print the results for one query and exit
//
// Offline, pages are indexed exactly as the site does it: fumadocs'
// remark-structure gives the structured data, and the engine in
// components/search/engine.ts (imported directly; Node strips the types)
// builds the index. The baseline is fumadocs' default search
// (createSearchAPI('advanced')) over the same structured data.
// Exits 1 when any case misses.

import { readFileSync, readdirSync, statSync } from 'node:fs';
import { dirname, join, relative, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import * as nodeModule from 'node:module';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const contentDir = join(root, 'content/docs');
const args = process.argv.slice(2);
const verbose = args.includes('--verbose');
const liveIdx = args.indexOf('--live');
const live = liveIdx >= 0 ? args[liveIdx + 1] : null;
const baseline = !args.includes('--no-baseline') && !live;
const queryIdx = args.indexOf('--query');
const oneQuery = queryIdx >= 0 ? args[queryIdx + 1] : null;

/* ───────────────────────────────── Cases ───────────────────────────────── */

// [query, ...pages that answer it]  (page paths are relative to /docs/)
const CASES = [
  // Questions
  ['how do I retry a failed job?', 'cli/jobs', 'guide/queues', 'guide/console', 'sdk/queues', 'cli/ops'],
  ['how can my users build their own workflows', 'guide/workflow-kit', 'api/workflow-kit'],
  ['what env var protects the console', 'guide/console'],
  ['how do I schedule a workflow to run every night', 'guide/workflows', 'api/workflow', 'cli/service', 'playground/cron'],
  ['how do I follow one request across the worker and the workflow', 'guide/tracing'],
  ['can I use ollama or vllm instead of openai', 'guide/llms/openai'],
  ['how do I fall back to another LLM provider when one is down', 'guide/gateway', 'api/gateway', 'playground/gateway-simulator'],
  ['how do I give my agent long term memory about users', 'guide/memory', 'api/memory'],
  ['how do I verify webhook signatures', 'guide/webhooks', 'guide/connect'],
  ['what happens to jobs that keep failing', 'guide/queues', 'cli/ops', 'api/queue', 'cli/jobs'],
  ['how do I limit concurrent calls to an llm provider', 'guide/scaling', 'guide/queues'],
  ['how do I deploy goflow to kubernetes', 'guide/deployment'],
  ['how do I stream tokens into a react app', 'sdk/streaming', 'sdk/ui', 'sdk/ai', 'sdk/frameworks', 'playground/chat'],
  ['how do I cancel a stream from javascript', 'sdk/streaming', 'sdk/client'],
  ['how do I wait for a human to approve a workflow step', 'guide/workflows', 'guide/durable-workflows', 'api/workflow', 'examples/workflow'],
  ['how do I undo earlier steps when a workflow fails', 'guide/workflows', 'examples/workflow', 'api/workflow', 'playground/workflow-builder'],
  ['how do I connect claude desktop to goflow', 'guide/mcp', 'cli/mcp'],
  ['how do I run untrusted code safely', 'guide/sandbox', 'guide/integrations', 'guide/tool-hub', 'guide/tools'],
  ['how do I write my own tool for an agent', 'guide/tools', 'examples/custom-tools', 'api/tools'],
  ['how can several agents work together on one task', 'guide/multi-agent', 'examples/multi-agent'],
  ['how do I install the goflow cli', 'guide/installation', 'cli/index', 'guide/getting-started'],
  ['how do I verify a factory receipt offline', 'guide/factory', 'guide/factory-trusted-core', 'guide/factory-playbook', 'api/factory'],
  ['where do provider api keys live in the factory', 'guide/factory-model-plane', 'guide/factory-playbook', 'guide/factory-trusted-core'],
  ['how do I split my app into api, worker and scheduler processes', 'guide/microservice', 'cli/service'],
  ['how do I export traces to jaeger', 'guide/tracing'],
  ['does the server check the authorization header', 'sdk/client', 'guide/deployment'],
  ['how do I get typed json output from a model', 'guide/ai-sdk', 'sdk/ai', 'api/ai'],
  ['what cron syntax does goflow accept', 'playground/cron', 'guide/workflows', 'api/workflow', 'cli/service'],
  ['how do I back up the redis data', 'guide/deployment'],
  ['pause and resume a workflow run from the command line', 'cli/workflows'],
  ['how do I upgrade from 0.1', 'changelog/upgrade-0-2'],
  ['what are the stages of the factory playbook', 'guide/factory-playbook'],
  // Typos
  ['retyr faild jobs', 'cli/jobs', 'guide/queues', 'guide/console', 'sdk/queues', 'cli/ops'],
  ['kubernets deploymnet', 'guide/deployment'],
  ['semaphor for concurent llm calls', 'guide/scaling', 'guide/queues'],
  // Paraphrases
  ['agents forget everything between runs', 'guide/memory'],
  ['keep the api key off the browser for embedded workflow editors', 'guide/workflow-kit'],
  // Pasted sentences and paragraphs
  ['Dequeue always drains the priority set (highest priority first) before taking the oldest job from the FIFO list.', 'guide/queues'],
  ['With AI_GATEWAY_API_KEY set, every provider/model request also gets a Vercel AI Gateway candidate after the direct provider', 'guide/gateway'],
  ['The API key stays on your servers. The browser only ever holds a tenant token', 'guide/workflow-kit'],
  ['What the sandbox assumes: everything inside it is hostile.', 'guide/sandbox'],
  ['For each fact the engine finds similar existing memories in the same scope, by vector similarity', 'guide/memory'],
  ["The dotted edges cross a process boundary: the enqueue span's ids are stored on the job", 'guide/tracing'],
  ['A semaphore limits how many holders run at once across all processes', 'guide/scaling'],
  ['Reset a job to pending and re-enqueue it. Also removes it from the in-memory dead-letter list.', 'cli/jobs'],
  ['Missing or wrong signatures get 401. A per-webhook Secret takes precedence over SetGlobalSecret.', 'guide/webhooks'],
  [
    'The Workflow Kit turns GoFlow into the automation engine of your product. You define the actions (send an email, tag a contact, create an invoice); your users drag them into workflows in an editor you embed in your app; GoFlow runs those workflows durably, per user account, with full run history and tracing.',
    'guide/workflow-kit',
  ],
  [
    'DragonflyDB/Redis holds queued jobs, scheduled jobs, the DLQ, event streams, workflow snapshots (7-day TTL) and progress records. Back it up with the server snapshotting on the mounted data volume.',
    'guide/deployment',
  ],
];

/* ──────────────────────────────── Pages ───────────────────────────────── */

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    if (name.startsWith('._')) return [];
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : /\.mdx?$/.test(name) ? [p] : [];
  });
}

function urlOf(file) {
  const rel = relative(contentDir, file).replace(/\.mdx?$/, '').replace(/(^|\/)index$/, '');
  return '/docs' + (rel ? '/' + rel : '');
}

async function loadPages() {
  const { remark } = await import('remark');
  const { default: remarkMdx } = await import('remark-mdx');
  const { default: remarkGfm } = await import('remark-gfm');
  const { remarkHeading } = await import('fumadocs-core/mdx-plugins/remark-heading');
  const { remarkStructure } = await import('fumadocs-core/mdx-plugins/remark-structure');
  const { VFile } = await import('vfile');
  const { parse: parseYaml } = await import('yaml');
  const processor = remark().use(remarkMdx).use(remarkGfm).use(remarkHeading).use(remarkStructure);

  return walk(contentDir).map((file) => {
    const source = readFileSync(file, 'utf8');
    const fm = /^---\n([\s\S]*?)\n---\n/.exec(source);
    const meta = fm ? parseYaml(fm[1]) : {};
    const vfile = new VFile(fm ? source.slice(fm[0].length) : source);
    processor.runSync(processor.parse(vfile), vfile);
    return {
      url: urlOf(file),
      title: meta.title ?? urlOf(file),
      description: meta.description,
      structuredData: vfile.data.structuredData,
      source,
    };
  });
}

/* ──────────────────────────────── Engines ─────────────────────────────── */

async function newEngine(pages) {
  // Resolve the engine's extensionless relative imports to .ts files.
  const tsImport = (specifier, context) =>
    specifier.startsWith('.') && !/\.[cm]?[jt]sx?$/.test(specifier) && context.parentURL?.endsWith('.ts');
  if (nodeModule.registerHooks) {
    nodeModule.registerHooks({
      resolve: (specifier, context, next) => next(tsImport(specifier, context) ? specifier + '.ts' : specifier, context),
    });
  } else {
    nodeModule.register(
      'data:text/javascript,' +
        encodeURIComponent(`export async function resolve(s, c, next) {
          return next(s.startsWith('.') && !/\\.[cm]?[jt]sx?$/.test(s) && c.parentURL?.endsWith('.ts') ? s + '.ts' : s, c);
        }`),
      pathToFileURL(root + '/'),
    );
  }
  const { createSearchIndex } = await import(pathToFileURL(join(root, 'components/search/engine.ts')).href);
  const t0 = performance.now();
  const index = createSearchIndex(pages);
  const built = performance.now() - t0;
  return {
    index,
    name: 'new',
    info: `${index.stats.pages} pages, ${index.stats.records} records, ${index.stats.terms} terms, built in ${built.toFixed(0)} ms`,
    rank: async (q) => index.rank(q, 5).map((p) => p.url),
  };
}

async function oldEngine(pages) {
  const { createSearchAPI } = await import('fumadocs-core/search/server');
  const api = createSearchAPI('advanced', {
    indexes: pages.map((p) => ({ id: p.url, url: p.url, title: p.title, description: p.description, structuredData: p.structuredData })),
  });
  return {
    name: 'old',
    info: "fumadocs createSearchAPI('advanced') over the same structured data",
    rank: async (q) => pageOrder(await api.search(q)),
  };
}

function liveEngine(origin) {
  return {
    name: 'live',
    info: `${origin}/api/search`,
    rank: async (q) => {
      const res = await fetch(`${origin}/api/search?query=${encodeURIComponent(q)}`);
      if (!res.ok) throw new Error(`${res.status} ${await res.text()}`);
      return pageOrder(await res.json());
    },
  };
}

function pageOrder(results) {
  const out = [];
  for (const r of results) {
    const url = r.url.split('#')[0];
    if (!out.includes(url)) out.push(url);
  }
  return out;
}

/* ──────────────────────────────── Run ─────────────────────────────────── */

async function evaluate(engine) {
  let hits = 0;
  let rr = 0;
  const misses = [];
  const ms = [];
  for (const [query, ...expected] of CASES) {
    const want = expected.map((p) => '/docs/' + p);
    const t0 = performance.now();
    const top = await engine.rank(query);
    ms.push(performance.now() - t0);
    const rank = top.findIndex((u) => want.includes(u));
    if (rank >= 0 && rank < 3) hits++;
    if (rank >= 0) rr += 1 / (rank + 1);
    if (rank < 0 || rank >= 3) misses.push({ query, want: expected, top: top.slice(0, 3) });
    if (verbose) console.log(`${rank >= 0 && rank < 3 ? '✓' : '✗'} [${engine.name}] ${query.slice(0, 70)}\n    ${top.slice(0, 3).join('  ')}`);
  }
  ms.sort((a, b) => a - b);
  return { hits, total: CASES.length, mrr: rr / CASES.length, misses, p50: ms[Math.floor(ms.length / 2)], max: ms.at(-1) };
}

function report(engine, r) {
  const pct = ((100 * r.hits) / r.total).toFixed(1);
  console.log(`\n${engine.name.padEnd(4)}  top-3 hit rate ${r.hits}/${r.total} (${pct}%)  MRR ${r.mrr.toFixed(3)}  p50 ${r.p50.toFixed(1)} ms  max ${r.max.toFixed(1)} ms`);
  console.log(`      ${engine.info}`);
  for (const m of r.misses) console.log(`  ✗ ${m.query.slice(0, 90)}\n      want ${m.want.join(' | ')}\n      got  ${m.top.join('  ') || '(nothing)'}`);
}

const pages = live ? null : await loadPages();
if (oneQuery) {
  const { index } = await newEngine(pages);
  for (const r of index.search(oneQuery)) console.log(`${r.type.padEnd(7)} ${r.url}\n        ${r.content.replace(/\n/g, '\n        ')}`);
  console.log(index.rank(oneQuery, 6).map((p) => `${p.score.toFixed(2)} ${p.url}`).join('\n'));
  process.exit(0);
}
const engines = live ? [liveEngine(live.replace(/\/$/, ''))] : [...(baseline ? [await oldEngine(pages)] : []), await newEngine(pages)];
console.log(`${CASES.length} cases${pages ? `, ${pages.length} pages` : ''}`);
let last;
for (const engine of engines) {
  last = await evaluate(engine);
  report(engine, last);
}
process.exit(last.misses.length === 0 ? 0 : 1);

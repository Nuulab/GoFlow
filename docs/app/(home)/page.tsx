import Image from 'next/image';
import Link from 'next/link';
import type { ReactNode } from 'react';
import {
  ArrowRight,
  Activity,
  Bot,
  Braces,
  Brain,
  Factory,
  FlaskConical,
  Layers,
  Network,
  Route,
  Terminal,
  Workflow,
  Wrench,
  type LucideIcon,
} from 'lucide-react';
import { PlaygroundGrid } from '@/components/mdx/blocks';
import { CodeShowcase } from '@/components/home/code-showcase';
import { Comparison } from '@/components/home/comparison';
import { IntegrationStrip, NuulabLogo } from '@/components/home/brand';
import { CopyCommand } from '@/components/home/copy-command';
import { HeroStage } from '@/components/home/hero-stage';
import { SystemExplorer } from '@/components/home/system-explorer';
import { HOME_FAQS, HomeJsonLd } from '@/components/seo/json-ld';
import { cn } from '@/lib/cn';
import { githubUrl } from '@/lib/shared';

export default function HomePage() {
  return (
    <main className="relative flex flex-1 flex-col overflow-x-clip">
      <HomeJsonLd />
      <Hero />
      <Integrations />
      <SystemExplorer />
      <Bento />
      <CodeSection />
      <Comparison />
      <PlaygroundSection />
      <FaqSection />
      <ClosingCta />
      <Footer />
    </main>
  );
}

/* ───────────────────────── Hero ───────────────────────── */

function Hero() {
  return (
    <section className="relative isolate px-6 pt-14 pb-6 sm:pt-20 lg:flex lg:min-h-[min(50rem,calc(100svh-3.5rem))] lg:items-center lg:pt-10 lg:pb-16">
      <div aria-hidden className="bg-grid mask-radial absolute inset-0 -z-10" />
      <div
        aria-hidden
        className="absolute top-[-14rem] left-[30%] -z-10 h-[36rem] w-[60rem] -translate-x-1/2 rounded-full opacity-50 blur-3xl"
        style={{
          background:
            'radial-gradient(closest-side, oklch(0.64 0.19 258 / 0.3), oklch(0.62 0.21 293 / 0.14) 55%, transparent)',
        }}
      />
      <div className="relative z-20 mx-auto w-full max-w-6xl lg:pointer-events-none">
        <div className="animate-fade-up max-w-[36rem] lg:pointer-events-auto">
          <Link
            href="/docs/guide/harness"
            className="group mb-7 inline-flex max-w-full items-center gap-2 rounded-full border bg-fd-card/70 py-1 pr-3 pl-1 text-xs backdrop-blur transition hover:border-fd-primary/40"
          >
            <span className="bg-flow shrink-0 rounded-full px-2 py-0.5 font-medium text-white">New in 0.4</span>
            <span className="truncate text-fd-muted-foreground">Coding Agent Harness (goflow code), 10 Factory modes &amp; multi-DB stores</span>
            <ArrowRight className="size-3 shrink-0 text-fd-muted-foreground transition group-hover:translate-x-0.5" />
          </Link>
          <h1 className="text-[2.7rem] leading-[1.02] font-semibold tracking-[-0.045em] text-balance sm:text-6xl lg:text-[4.4rem]">
            Production AI systems, <span className="text-flow animate-flow-pan">in plain Go.</span>
          </h1>
          <p className="mt-6 max-w-xl text-lg leading-relaxed text-pretty text-fd-muted-foreground">
            Tool-using agents, a multi-provider AI gateway, durable workflows and Redis-backed queues in one binary,
            with a JavaScript SDK that drops into any framework.
          </p>
          <div className="mt-8 flex flex-wrap items-center gap-3">
            <Link
              href="/docs/guide/getting-started"
              className="inline-flex items-center gap-2 rounded-full bg-fd-primary px-5 py-2.5 text-sm font-medium text-fd-primary-foreground shadow-[0_8px_24px_-8px_var(--glow)] transition hover:opacity-90"
            >
              Get started <ArrowRight className="size-4" />
            </Link>
            <Link
              href="/docs/playground"
              className="inline-flex items-center gap-2 rounded-full border bg-fd-card/60 px-5 py-2.5 text-sm font-medium backdrop-blur transition hover:bg-fd-accent"
            >
              <FlaskConical className="size-4" /> Open the playground
            </Link>
          </div>
          <div className="mt-6">
            <CopyCommand command="go get github.com/nuulab/goflow" />
          </div>
          <a
            href="https://nuulab.com"
            className="mt-6 inline-flex items-center gap-2 text-xs text-fd-muted-foreground transition-colors hover:text-fd-foreground"
          >
            Open source, built by <NuulabLogo className="h-3.5" />
          </a>
        </div>
      </div>
      <HeroStage />
    </section>
  );
}

function Integrations() {
  return (
    <section aria-label="Integrations" className="border-y bg-fd-card/30 px-6 py-8">
      <p className="mb-5 text-center text-xs font-medium tracking-wider text-fd-muted-foreground uppercase">Works with</p>
      <div className="mx-auto max-w-6xl">
        <IntegrationStrip />
      </div>
      <p className="mt-5 text-center text-[11px] text-fd-muted-foreground/70">
        Trademarks belong to their respective owners and are shown to indicate compatibility.
      </p>
    </section>
  );
}

/* ───────────────────────── Bento ───────────────────────── */

function Bento() {
  return (
    <section className="border-t px-6 py-24 sm:py-28">
      <SectionHeading
        eyebrow="Platform"
        title="Everything an AI backend needs, nothing it doesn't."
        body="Each capability is a plain Go package you can use alone, or together behind one server with REST, SSE, WebSocket and MCP APIs."
      />
      <div className="mx-auto mt-12 grid max-w-6xl gap-4 md:grid-cols-6">
        <Cell
          className="md:col-span-6"
          icon={Terminal}
          badge="Featured · goflow code"
          title="Minimalist Coding Agent Harness"
          body="Zero-bloat coding agent built on four sharp tools (read, write, edit, bash), tree-structured JSONL sessions with in-place branching, mid-session model hot-swapping, and hot-reloadable .goflow/extensions/*.js — via interactive TUI, headless JSON-RPC 2.0, HTTP+SSE, or inside GoFlow Factory."
          href="/docs/guide/harness"
        >
          <div className="grid gap-3 md:grid-cols-2">
            <div className="space-y-2 rounded-2xl border bg-fd-background/70 p-3.5 font-mono text-[11.5px]">
              <div className="flex items-center justify-between gap-2 text-[10.5px] text-fd-muted-foreground">
                <span>$ goflow code --profile safe</span>
                <span className="rounded-full border border-emerald-500/40 bg-emerald-500/10 px-2 py-0.5 text-emerald-600 dark:text-emerald-400">
                  4 core tools
                </span>
              </div>
              <div className="flex flex-wrap gap-1.5">
                {['read', 'write', 'edit', 'bash'].map((tool) => (
                  <span key={tool} className="rounded-md border bg-fd-card px-2 py-0.5 text-fd-foreground">
                    {tool}
                  </span>
                ))}
                <span className="rounded-md border border-sky-500/30 bg-sky-500/10 px-2 py-0.5 text-sky-600 dark:text-sky-400">
                  /model
                </span>
                <span className="rounded-md border border-violet-500/30 bg-violet-500/10 px-2 py-0.5 text-violet-600 dark:text-violet-400">
                  /reload
                </span>
              </div>
              <div className="flex flex-wrap items-center gap-1.5 pt-1 text-[10.5px] text-fd-muted-foreground">
                <span className="rounded-full bg-fd-muted px-2 py-0.5">Interactive TUI</span>
                <span className="rounded-full bg-fd-muted px-2 py-0.5">Print (-p)</span>
                <span className="rounded-full bg-fd-muted px-2 py-0.5">JSON-RPC 2.0 (--rpc)</span>
                <span className="rounded-full bg-fd-muted px-2 py-0.5">/api/harness SSE</span>
              </div>
            </div>
            <div className="space-y-1.5 rounded-2xl border bg-fd-background/70 p-3.5 font-mono text-[11.5px]">
              <div className="flex items-center justify-between text-[10.5px] text-fd-muted-foreground">
                <span>.goflow/sessions/feature.jsonl</span>
                <span>tree branching</span>
              </div>
              <div className="space-y-1 text-[11px]">
                <div className="truncate text-fd-muted-foreground">e1  user  &quot;fix flaky auth retry test&quot;</div>
                <div className="truncate text-sky-600 dark:text-sky-400">├─ e2  edit  pkg/auth/retry.go (+4/-2)</div>
                <div className="truncate text-emerald-600 dark:text-emerald-400">│  └─ * e3 [green]  bash  go test -race ./...</div>
                <div className="truncate text-violet-600 dark:text-violet-400">└─ e4  /branch e1 → /model openai/gpt-6.2-sol</div>
              </div>
            </div>
          </div>
        </Cell>
        <Cell
          className="md:col-span-4"
          icon={Bot}
          title="Agents that use tools safely"
          body="Think/act loops with sandboxed file and shell toolkits, pluggable memory and lifecycle hooks."
          href="/docs/guide/agents"
        >
          <div className="space-y-1.5 font-mono text-[12px]">
            <TraceRow tag="think" text="Need last week's error rate" />
            <TraceRow tag="tool" text='read_file {"path":"./reports/w48.md"}' accent />
            <TraceRow tag="tool" text='statistics {"op":"mean","values":[…]}' accent />
            <TraceRow tag="answer" text="Error rate fell 38% week over week." ok />
          </div>
        </Cell>
        <Cell
          className="md:col-span-2"
          icon={Route}
          title="AI Gateway"
          body="provider/model specs with fallbacks, cooldowns and cost, latency or uptime routing."
          href="/docs/guide/gateway"
        >
          <div className="space-y-2">
            {[
              ['google', 92, 'bg-emerald-500'],
              ['openai', 74, 'bg-sky-500'],
              ['anthropic', 41, 'bg-violet-500'],
            ].map(([name, pct, color]) => (
              <div key={name as string} className="flex items-center gap-2 font-mono text-[11px]">
                <span className="w-16 text-fd-muted-foreground">{name}</span>
                <span className="h-1.5 flex-1 overflow-hidden rounded-full bg-fd-muted">
                  <span className={cn('block h-full rounded-full', color as string)} style={{ width: `${pct}%` }} />
                </span>
              </div>
            ))}
          </div>
        </Cell>
        <Cell
          className="md:col-span-2"
          icon={Wrench}
          title="MCP platform"
          body="Serve GoFlow to Claude, ChatGPT, Cursor and Codex, and put every tool behind four meta-tools."
          href="/docs/guide/mcp"
        >
          <div className="grid grid-cols-2 gap-1.5 font-mono text-[10.5px]">
            {['search_tools', 'describe_tools', 'call_tools', 'run_code'].map((t) => (
              <span key={t} className="truncate rounded-md border bg-fd-background px-1.5 py-1 text-fd-muted-foreground">
                {t}
              </span>
            ))}
          </div>
        </Cell>
        <Cell
          className="md:col-span-2"
          icon={Workflow}
          title="Durable workflows"
          body="Retries, timeouts, sagas, signals, human approvals, hooks and cron."
          href="/docs/guide/workflows"
        >
          <div className="flex items-center gap-1.5">
            {['charge', 'approve', 'refund', 'notify'].map((st, i) => (
              <span key={st} className="flex items-center gap-1.5">
                {i > 0 && <span className="h-px w-2.5 bg-fd-border" />}
                <span
                  className={cn(
                    'rounded-md border px-1.5 py-0.5 font-mono text-[10px]',
                    i < 2 ? 'border-emerald-500/40 text-emerald-600 dark:text-emerald-400' : i === 2 ? 'border-sky-500/50 text-sky-500' : 'text-fd-muted-foreground',
                  )}
                >
                  {st}
                </span>
              </span>
            ))}
          </div>
        </Cell>
        <Cell
          className="md:col-span-2"
          icon={Layers}
          title="Queues & workers"
          body="Priorities, delayed jobs, retries and a dead-letter queue on Redis, DragonflyDB or PostgreSQL."
          href="/docs/guide/queues"
        >
          <div className="flex h-12 items-end gap-1" aria-hidden>
            {[30, 52, 41, 68, 59, 80, 64, 92, 71, 85, 60, 77].map((h, i) => (
              <span key={i} className="bg-flow flex-1 rounded-sm opacity-80" style={{ height: `${h}%` }} />
            ))}
          </div>
        </Cell>
        <Cell
          className="md:col-span-3"
          icon={Network}
          title="Workflow Kit"
          body="Let your users build their own workflows from actions you define, with an editor that ships as Web Components."
          href="/docs/guide/workflow-kit"
        >
          <div className="flex flex-wrap items-center gap-1.5 font-mono text-[11px]">
            {[
              ['on', 'order.created'],
              ['if', 'total > 100'],
              ['do', 'slack.notify'],
              ['wait', '1 day'],
              ['do', 'email.send'],
            ].map(([k, v], i) => (
              <span key={v} className="flex items-center gap-1.5">
                {i > 0 && <ArrowRight className="size-3 text-fd-muted-foreground/60" aria-hidden />}
                <span className="rounded-md border bg-fd-background px-1.5 py-0.5">
                  <span className="text-fd-muted-foreground">{k} </span>
                  {v}
                </span>
              </span>
            ))}
          </div>
        </Cell>
        <Cell
          className="md:col-span-3"
          icon={Factory}
          title="GoFlow Factory"
          body="Work orders become missions that plan, build, validate, review and QA a change, then merge by risk tier with a signed QA receipt."
          href="/docs/guide/factory"
        >
          <div className="flex flex-wrap items-center gap-1 font-mono text-[11px]">
            {['plan', 'build', 'validate', 'review', 'qa', 'merge'].map((st, i) => (
              <span
                key={st}
                className={cn(
                  'rounded-md border px-1.5 py-0.5',
                  i < 5 ? 'border-emerald-500/40 text-emerald-600 dark:text-emerald-400' : 'border-violet-500/50 text-violet-600 dark:text-violet-400',
                )}
              >
                {st}
              </span>
            ))}
            <span className="ml-1 rounded-full bg-fd-muted px-2 py-0.5 text-fd-muted-foreground">t0–t3</span>
          </div>
        </Cell>
        <Cell
          className="md:col-span-2"
          icon={Activity}
          title="Tracing & console"
          body="One span tree across requests, jobs, runs, agents, tools and model calls, in a built-in console."
          href="/docs/guide/tracing"
        >
          <div className="space-y-1" aria-hidden>
            {[
              [0, 100, 'bg-sky-500'],
              [4, 44, 'bg-violet-500'],
              [8, 12, 'bg-rose-500'],
              [22, 22, 'bg-violet-400'],
              [52, 40, 'bg-pink-500'],
              [90, 9, 'bg-emerald-500'],
            ].map(([l, w, c], i) => (
              <div key={i} className="h-1.5 rounded-full bg-fd-muted">
                <div className={cn('h-full rounded-full', c as string)} style={{ marginLeft: `${l}%`, width: `${w}%` }} />
              </div>
            ))}
          </div>
        </Cell>
        <Cell
          className="md:col-span-2"
          icon={Brain}
          title="Workspace, memory & Connect"
          body="Durable sessions, skills, long-term memory, and managed connectors with scoped tokens."
          href="/docs/guide/workspace"
        >
          <div className="grid grid-cols-3 gap-1.5 font-mono text-[10.5px]">
            {[
              ['session', 'sess_42'],
              ['memory', 'metric units'],
              ['connect', 'github'],
            ].map(([k, v]) => (
              <div key={k} className="rounded-lg border bg-fd-background/60 px-2 py-1.5">
                <div className="text-fd-muted-foreground">{k}</div>
                <div className="truncate">{v}</div>
              </div>
            ))}
          </div>
        </Cell>
        <Cell
          className="md:col-span-2"
          icon={Braces}
          title="One SDK, every framework"
          body="Zero-dependency TypeScript client with reactive stores for React, Vue, Svelte, Solid, Angular and plain JS."
          href="/docs/sdk"
        >
          <div className="flex flex-wrap gap-1.5">
            {['React', 'Next.js', 'Vue', 'Svelte', 'Solid', 'Angular', 'Node', 'Bun'].map((f) => (
              <span key={f} className="rounded-full border px-2 py-0.5 text-[11px] text-fd-muted-foreground">
                {f}
              </span>
            ))}
          </div>
        </Cell>
      </div>
    </section>
  );
}

function Cell({
  icon: Icon,
  badge,
  title,
  body,
  href,
  className,
  children,
}: {
  icon: LucideIcon;
  badge?: string;
  title: string;
  body: string;
  href: string;
  className?: string;
  children?: ReactNode;
}) {
  return (
    <Link
      href={href}
      className={cn(
        'group relative flex flex-col justify-between gap-6 overflow-hidden rounded-3xl border bg-fd-card p-6 transition hover:border-fd-primary/40 hover:shadow-[0_20px_50px_-30px_var(--glow)]',
        className,
      )}
    >
      <span aria-hidden className="bg-flow absolute inset-x-6 top-0 h-px opacity-0 transition group-hover:opacity-100" />
      <div>
        <div className="mb-4 flex items-center justify-between gap-3">
          <span className="grid size-9 place-items-center rounded-xl border bg-fd-background text-fd-primary">
            <Icon className="size-4" />
          </span>
          {badge && (
            <span className="bg-flow rounded-full px-2.5 py-0.5 text-[11px] font-medium text-white">
              {badge}
            </span>
          )}
        </div>
        <h3 className="font-semibold tracking-tight">{title}</h3>
        <p className={cn('mt-1.5 text-sm leading-relaxed text-fd-muted-foreground', badge ? 'max-w-3xl' : 'max-w-md')}>{body}</p>
      </div>
      {children}
    </Link>
  );
}

function TraceRow({ tag, text, accent, ok }: { tag: string; text: string; accent?: boolean; ok?: boolean }) {
  return (
    <div className="flex gap-3 rounded-lg border bg-fd-background/60 px-3 py-1.5">
      <span className="w-12 shrink-0 text-fd-muted-foreground">{tag}</span>
      <span className={cn('truncate', accent && 'text-sky-600 dark:text-sky-400', ok && 'text-emerald-600 dark:text-emerald-400')}>
        {text}
      </span>
    </div>
  );
}

/* ───────────────────────── Code + playground ───────────────────────── */

function CodeSection() {
  return (
    <section className="border-t bg-fd-card/20 px-6 py-24">
      <div className="mx-auto grid max-w-6xl items-start gap-12 *:min-w-0 lg:grid-cols-[0.8fr_1.2fr]">
        <div className="lg:sticky lg:top-24">
          <SectionHeading
            align="left"
            eyebrow="Developer experience"
            title="Small APIs. Real types. No magic."
            body="Fluent builders where they help, plain structs where they don't. Any core.LLM works with any agent, workflow or gateway route."
          />
          <ul className="mt-8 space-y-3 text-sm text-fd-muted-foreground">
            {[
              'Single static binary: server, worker and scheduler modes',
              'SSE streaming for text, agents and workflow steps',
              'Machine-readable docs: append .md to any page, or use /llms.txt',
            ].map((t) => (
              <li key={t} className="flex gap-2.5">
                <span className="bg-flow mt-2 size-1.5 shrink-0 rounded-full" />
                {t}
              </li>
            ))}
          </ul>
        </div>
        <CodeShowcase />
      </div>
    </section>
  );
}

function PlaygroundSection() {
  return (
    <section className="px-6 py-24">
      <SectionHeading
        eyebrow="Playground"
        title="Learn it by running it."
        body="Seven interactive tools run real GoFlow logic in your browser, or call a server you point them at."
      />
      <div className="mx-auto mt-10 max-w-6xl">
        <PlaygroundGrid wide />
      </div>
    </section>
  );
}

function FaqSection() {
  return (
    <section id="faq" aria-label="Frequently asked questions" className="px-6 pb-24">
      <div className="mx-auto max-w-4xl">
        <SectionHeading
          eyebrow="FAQ"
          title="Common questions about GoFlow"
          body="Direct answers on GoFlow's architecture, GoFlow Factory modes, supported databases, MCP, and frontend SDKs."
        />
        <dl className="mt-10 grid gap-4 sm:grid-cols-2">
          {HOME_FAQS.map((item) => (
            <div key={item.question} className="rounded-2xl border bg-fd-card/70 p-5">
              <dt className="text-sm font-semibold text-fd-foreground">{item.question}</dt>
              <dd className="mt-2 text-sm leading-relaxed text-fd-muted-foreground">{item.answer}</dd>
            </div>
          ))}
        </dl>
      </div>
    </section>
  );
}

function ClosingCta() {
  return (
    <section className="px-6 pb-24">
      <div className="border-flow relative mx-auto max-w-5xl overflow-hidden rounded-3xl px-8 py-14 text-center">
        <div aria-hidden className="bg-grid mask-radial absolute inset-0 opacity-70" />
        <div className="relative">
          <span aria-hidden className="pixel-gopher mx-auto mb-5 block size-16" />
          <h2 className="text-3xl font-semibold tracking-tight text-balance sm:text-4xl">Ship your first agent in five minutes.</h2>
          <p className="mx-auto mt-3 max-w-xl text-fd-muted-foreground">
            Install the module, set one API key, and run. Scale to workers and Redis when you need to.
          </p>
          <div className="mt-8 flex flex-wrap justify-center gap-3">
            <Link
              href="/docs/guide/getting-started"
              className="inline-flex items-center gap-2 rounded-full bg-fd-primary px-5 py-2.5 text-sm font-medium text-fd-primary-foreground transition hover:opacity-90"
            >
              Read the quick start <ArrowRight className="size-4" />
            </Link>
            <a
              href={githubUrl}
              className="inline-flex items-center gap-2 rounded-full border bg-fd-card px-5 py-2.5 text-sm font-medium transition hover:bg-fd-accent"
            >
              Star on GitHub
            </a>
          </div>
        </div>
      </div>
    </section>
  );
}

function Footer() {
  return (
    <footer className="border-t px-6 py-12 text-sm text-fd-muted-foreground">
      <div className="mx-auto grid max-w-6xl gap-10 sm:grid-cols-[1.4fr_1fr_1fr_1fr]">
        <div className="flex flex-col gap-3">
          <span className="flex items-center gap-2 font-semibold text-fd-foreground">
            <Image src="/gopher-pixel-64.png" alt="" width={64} height={64} className="size-7 [image-rendering:pixelated]" unoptimized />
            GoFlow
          </span>
          <p className="max-w-xs leading-relaxed">AI agents, durable workflows, queues and an AI gateway for Go. MIT licensed.</p>
          <a href="https://nuulab.com" className="mt-1 inline-flex w-fit items-center gap-2 transition-colors hover:text-fd-foreground">
            <span className="text-xs">A project by</span>
            <NuulabLogo className="h-4" />
          </a>
        </div>
        <FooterColumn
          title="Docs"
          links={[
            ['Quick start', '/docs/guide/getting-started'],
            ['Playground', '/docs/playground'],
            ['JavaScript SDK', '/docs/sdk'],
            ['REST API', '/docs/api/rest'],
          ]}
        />
        <FooterColumn
          title="Platform"
          links={[
            ['GoFlow Factory', '/docs/guide/factory'],
            ['Factory Modes', '/docs/guide/factory-modes'],
            ['MCP', '/docs/guide/mcp'],
            ['llms.txt', '/llms.txt'],
            ['llms-full.txt', '/llms-full.txt'],
            ['Sitemap', '/sitemap.xml'],
          ]}
        />
        <FooterColumn
          title="Company"
          links={[
            ['Nuulab', 'https://nuulab.com'],
            ['GitHub', githubUrl],
            ['License (MIT)', `${githubUrl}/blob/main/LICENSE`],
          ]}
        />
      </div>
      <div className="mx-auto mt-10 flex max-w-6xl flex-col gap-2 border-t pt-6 text-xs sm:flex-row sm:justify-between">
        <span>© {new Date().getFullYear()} Nuulab Systems LLC</span>
        <span>GoFlow is open-source software released under the MIT License.</span>
      </div>
    </footer>
  );
}

function FooterColumn({ title, links }: { title: string; links: [string, string][] }) {
  return (
    <nav aria-label={title} className="flex flex-col gap-2.5">
      <p className="text-xs font-semibold tracking-wider text-fd-foreground uppercase">{title}</p>
      {links.map(([label, href]) =>
        href.startsWith('http') ? (
          <a key={label} href={href} className="transition-colors hover:text-fd-foreground">
            {label}
          </a>
        ) : (
          <Link key={label} href={href} className="transition-colors hover:text-fd-foreground">
            {label}
          </Link>
        ),
      )}
    </nav>
  );
}

function SectionHeading({
  eyebrow,
  title,
  body,
  align = 'center',
}: {
  eyebrow: string;
  title: string;
  body: string;
  align?: 'center' | 'left';
}) {
  return (
    <div className={cn('mx-auto max-w-2xl', align === 'center' ? 'text-center' : 'mx-0')}>
      <p className="text-flow font-mono text-xs font-medium tracking-wider uppercase">{eyebrow}</p>
      <h2 className="mt-3 text-3xl font-semibold tracking-[-0.03em] text-balance sm:text-5xl">{title}</h2>
      <p className="mt-4 leading-relaxed text-pretty text-fd-muted-foreground">{body}</p>
    </div>
  );
}

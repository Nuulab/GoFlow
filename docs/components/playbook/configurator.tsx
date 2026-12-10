'use client';

import { useMemo, useState } from 'react';
import {
  Check,
  Copy,
  Cpu,
  Database,
  GitBranch,
  Layers,
  ShieldAlert,
  Sparkles,
  Terminal,
} from 'lucide-react';
import { cn } from '@/lib/cn';

type ExecMode = 'pipeline' | 'loop' | 'swarm' | 'foreman';
type DeliveryMode = 'tiered' | 'pr' | 'release' | 'fleet' | 'dark';
type DbChoice = 'file' | 'memory' | 'sqlite' | 'postgres' | 'mysql' | 'redis';
type BundleChoice = 'default' | 'trace' | 'all';

interface OptionItem<T extends string> {
  id: T;
  label: string;
  badge?: string;
  desc: string;
}

const EXEC_MODES: OptionItem<ExecMode>[] = [
  {
    id: 'pipeline',
    label: 'Pipeline',
    badge: 'default',
    desc: 'Structured plan → implement → validate → critic → QA gate.',
  },
  {
    id: 'loop',
    label: 'Agentic Loop',
    badge: 'ralph / dark',
    desc: 'Single-thread continuous plan → act → observe loop against back-pressure checks.',
  },
  {
    id: 'swarm',
    label: 'Agent Swarm',
    badge: 'peer-to-peer',
    desc: 'Dynamic SwarmBoard where peers debate proposals, vote, and spawn specialists.',
  },
  {
    id: 'foreman',
    label: 'Foreman DAG',
    badge: 'orchestrator',
    desc: 'Tech Lead decomposes a spec into a specialist DAG (triage, dev, QA, security, critic).',
  },
];

const DELIVERY_MODES: OptionItem<DeliveryMode>[] = [
  {
    id: 'tiered',
    label: 'Tiered Auto-Merge',
    badge: 'default',
    desc: 'Auto-merge t0–t2 on a passing signed receipt; one human reviews t3.',
  },
  {
    id: 'pr',
    label: 'PR Factory',
    badge: 'human per PR',
    desc: 'Always open a PR with a signed receipt; require human approval on every PR.',
  },
  {
    id: 'release',
    label: 'Release Factory',
    badge: 'batched',
    desc: 'Stage multiple missions on release/<key>, verify together, promote on one approval.',
  },
  {
    id: 'fleet',
    label: 'Fleet Factory',
    badge: 'bounded auto',
    desc: 'Zero-human merge only within strict diff, label, and path blast-radius limits.',
  },
  {
    id: 'dark',
    label: 'Dark Factory',
    badge: 'autonomous',
    desc: 'Ship verified receipts straight to main while tracking comprehension debt.',
  },
];

const DATABASES: OptionItem<DbChoice>[] = [
  { id: 'file', label: 'File Store', badge: 'zero setup', desc: 'JSON files under .goflow/factory/store.' },
  { id: 'sqlite', label: 'SQLite / Turso', badge: 'sqlstore', desc: 'Single-file SQL or libSQL via database/sql.' },
  { id: 'postgres', label: 'PostgreSQL', badge: 'pgstore', desc: 'Native pgx/v5 pool with schema migrations.' },
  { id: 'mysql', label: 'MySQL / MariaDB', badge: 'sqlstore', desc: 'MySQL 8, MariaDB, TiDB, or PlanetScale.' },
  { id: 'redis', label: 'Redis / Dragonfly', badge: 'redisstore', desc: 'Redis, DragonflyDB, or Valkey store.' },
  { id: 'memory', label: 'In-Memory', badge: 'ephemeral', desc: 'Fast RAM store for CI tests and demos.' },
];

const FEATURE_LIST = [
  { id: 'harness', label: 'Agent Harness', desc: 'Back-pressure checks, token/time budgets, stall detection, denied paths.' },
  { id: 'self-healing', label: 'Self-Healing CI', desc: 'Event triggers for CI failures, error logs, security alerts, and Sentinel.' },
  { id: 'self-improving', label: 'Self-Improving', desc: 'Telemetry analysis + meta-agent optimization proposals with rollback.' },
] as const;

interface Preset {
  name: string;
  exec: ExecMode;
  delivery: DeliveryMode;
  db: DbChoice;
  features: string[];
  simulated: boolean;
  bundle: BundleChoice;
}

const PRESETS: Preset[] = [
  {
    name: 'Starter PR Factory',
    exec: 'pipeline',
    delivery: 'pr',
    db: 'file',
    features: ['harness'],
    simulated: true,
    bundle: 'default',
  },
  {
    name: 'Self-Healing CI Loop',
    exec: 'loop',
    delivery: 'tiered',
    db: 'sqlite',
    features: ['harness', 'self-healing'],
    simulated: false,
    bundle: 'trace',
  },
  {
    name: 'Swarm + Release Train',
    exec: 'swarm',
    delivery: 'release',
    db: 'postgres',
    features: ['harness', 'self-improving'],
    simulated: false,
    bundle: 'trace',
  },
  {
    name: 'Foreman Fleet',
    exec: 'foreman',
    delivery: 'fleet',
    db: 'redis',
    features: ['harness', 'self-improving'],
    simulated: false,
    bundle: 'trace',
  },
  {
    name: 'Dark Factory',
    exec: 'loop',
    delivery: 'dark',
    db: 'postgres',
    features: ['harness', 'self-healing', 'self-improving', 'dark-ack'],
    simulated: false,
    bundle: 'all',
  },
];

export function FactoryConfigurator() {
  const [exec, setExec] = useState<ExecMode>('pipeline');
  const [delivery, setDelivery] = useState<DeliveryMode>('tiered');
  const [db, setDb] = useState<DbChoice>('file');
  const [features, setFeatures] = useState<string[]>(['harness', 'self-healing']);
  const [simulated, setSimulated] = useState(true);
  const [bundle, setBundle] = useState<BundleChoice>('default');
  const [dirName, setDirName] = useState('my-factory');
  const [tab, setTab] = useState<'cli' | 'json'>('cli');
  const [copied, setCopied] = useState(false);

  const toggleFeature = (id: string) => {
    setFeatures((prev) => (prev.includes(id) ? prev.filter((x) => x !== id) : [...prev, id]));
  };

  const applyPreset = (p: Preset) => {
    setExec(p.exec);
    setDelivery(p.delivery);
    setDb(p.db);
    setFeatures(p.features);
    setSimulated(p.simulated);
    setBundle(p.bundle);
  };

  const activeFeatures = useMemo(() => {
    const out = features.filter((f) => {
      if ((f === 'dark-ack' || f === 'dark-t3') && delivery !== 'dark') return false;
      if (f === 'skip-review-stages' && exec !== 'loop') return false;
      return true;
    });
    if (delivery === 'dark' && !out.includes('dark-ack')) {
      out.push('dark-ack');
    }
    return out;
  }, [features, delivery, exec]);

  const cliScript = useMemo(() => {
    const dir = dirName.trim() || 'my-factory';
    const flags: string[] = [];
    if (exec !== 'pipeline') flags.push(`--execution-mode ${exec}`);
    if (delivery !== 'tiered') flags.push(`--delivery-mode ${delivery}`);
    if (activeFeatures.length > 0) flags.push(`--features ${activeFeatures.join(',')}`);
    if (db !== 'file') flags.push(`--db ${db}`);
    if (bundle === 'trace') flags.push('--with core,sandbox,console,trace');
    if (bundle === 'all') flags.push('--with all');
    if (simulated) flags.push('--simulated');

    const lines = [
      `goflow factory init ${dir}${flags.length ? ' \\\n  ' + flags.join(' \\\n  ') : ''}`,
      `cd ${dir}`,
      `go get github.com/nuulab/goflow@latest && go mod tidy`,
    ];

    if (db === 'postgres') {
      lines.push(`export GOFLOW_FACTORY_DATABASE_URL='postgres://goflow:goflow@localhost:5432/goflow?sslmode=disable'`);
    } else if (db === 'sqlite') {
      lines.push(`export GOFLOW_FACTORY_SQL_DRIVER=sqlite`);
      lines.push(`export GOFLOW_FACTORY_SQL_DSN='file:factory.db?_pragma=busy_timeout(5000)&_pragma=journal_mode(WAL)'`);
    } else if (db === 'mysql') {
      lines.push(`export GOFLOW_FACTORY_SQL_DRIVER=mysql`);
      lines.push(`export GOFLOW_FACTORY_SQL_DSN='goflow:goflow@tcp(127.0.0.1:3306)/goflow?parseTime=true'`);
    } else if (db === 'redis') {
      lines.push(`export GOFLOW_FACTORY_REDIS_URL='redis://localhost:6379/0'`);
    } else if (db === 'memory') {
      lines.push(`export GOFLOW_FACTORY_STORE=memory`);
    }

    lines.push(`go run . &`);
    lines.push(`goflow factory project create --file factory/project.json`);

    if (activeFeatures.includes('self-healing')) {
      lines.push(`goflow factory trigger add -p GF --name "Heal CI" --kind ci_failure --mode ${exec === 'pipeline' ? 'loop' : exec}`);
    }
    if (delivery === 'release') {
      lines.push(`goflow factory release create -p GF --name "v0.1.0" --work-orders GF-1,GF-2`);
    }
    if (activeFeatures.includes('self-improving')) {
      lines.push(`goflow factory optimize propose -p GF`);
    }

    return lines.join('\n');
  }, [dirName, exec, delivery, activeFeatures, db, bundle, simulated]);

  const projectJson = useMemo(() => {
    const settings: Record<string, unknown> = {
      checks: [{ name: 'test', command: 'go test ./...', timeout_seconds: 600 }],
      auto_merge_tiers: ['t0', 't1', 't2'],
      shell_allow: ['go'],
      simulated,
    };
    if (exec !== 'pipeline') settings.execution_mode = exec;
    if (delivery !== 'tiered') settings.delivery_mode = delivery;
    if (activeFeatures.includes('harness')) {
      settings.harness = { max_iterations: 10, stall_limit: 3, require_checks: true };
    }
    if (exec === 'loop') {
      settings.loop = {
        max_iterations: 15,
        stall_window: 3,
        auto_commit_each_step: true,
        ...(activeFeatures.includes('skip-review-stages') ? { skip_review_stages: true } : {}),
      };
    }
    if (exec === 'swarm') {
      settings.swarm = {
        initial_roles: ['explorer', 'architect', 'implementer'],
        max_peers: 6,
        max_rounds: 4,
        consensus_threshold: 0.5,
      };
    }
    if (exec === 'foreman') {
      settings.foreman = {
        specialists: ['triage', 'dev', 'qa_engineer', 'security', 'critic'],
        max_subtasks: 8,
        max_reassignments: 2,
        parallel_read_only: true,
      };
    }
    if (delivery === 'fleet') {
      settings.fleet = {
        allowed_labels: ['dependency-upgrade', 'migration', 'refactor', 'chore'],
        max_files_changed: 20,
        max_lines_changed: 500,
        max_tier: 't2',
      };
    }
    if (delivery === 'dark') {
      settings.dark = {
        acknowledge_risk: true,
        allow_t3_auto_merge: activeFeatures.includes('dark-t3'),
        max_debt_lines: 2000,
        pause_on_debt_threshold: true,
      };
    }
    if (activeFeatures.includes('self-improving')) {
      settings.self_improvement = {
        enabled: true,
        min_missions: 3,
        failure_rate_threshold: 0.25,
      };
    }
    return JSON.stringify(
      {
        key: 'GF',
        name: dirName.trim() || 'my-factory',
        repo: { provider: 'local', path: '/tmp/goflow-factory-demo', default_branch: 'main' },
        settings,
      },
      null,
      2,
    );
  }, [dirName, exec, delivery, activeFeatures, simulated]);

  const activeText = tab === 'cli' ? cliScript : projectJson;

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(activeText);
      setCopied(true);
      setTimeout(() => setCopied(false), 1800);
    } catch {
      // clipboard unavailable in restricted contexts
    }
  };

  return (
    <div className="not-prose my-6 overflow-hidden rounded-2xl border bg-fd-card shadow-sm">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b bg-fd-muted/40 px-5 py-4">
        <div>
          <p className="font-mono text-[11px] font-medium uppercase tracking-wider text-fd-primary">
            Interactive Playbook Configurator
          </p>
          <h3 className="mt-0.5 text-base font-semibold text-fd-foreground">
            Choose your factory model, features, and database
          </h3>
        </div>
        <div className="flex flex-wrap gap-1.5">
          {PRESETS.map((p) => (
            <button
              key={p.name}
              type="button"
              onClick={() => applyPreset(p)}
              className="rounded-full border bg-fd-background px-2.5 py-1 text-xs font-medium text-fd-muted-foreground transition-colors hover:border-fd-primary/50 hover:text-fd-foreground"
            >
              {p.name}
            </button>
          ))}
        </div>
      </div>

      <div className="grid gap-6 p-5 lg:grid-cols-12">
        <div className="flex flex-col gap-5 lg:col-span-7">
          <div>
            <p className="mb-2 flex items-center gap-1.5 font-mono text-[11px] font-medium uppercase tracking-wider text-fd-muted-foreground">
              <Cpu className="size-3.5" aria-hidden /> 1. Execution Model
            </p>
            <div className="grid gap-2 sm:grid-cols-2">
              {EXEC_MODES.map((m) => {
                const on = exec === m.id;
                return (
                  <button
                    key={m.id}
                    type="button"
                    onClick={() => setExec(m.id)}
                    className={cn(
                      'flex flex-col gap-1 rounded-xl border p-3 text-left transition-colors',
                      on
                        ? 'border-fd-primary bg-fd-primary/8 text-fd-foreground'
                        : 'border-fd-border bg-fd-background/60 text-fd-muted-foreground hover:border-fd-primary/40 hover:text-fd-foreground',
                    )}
                  >
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-sm font-semibold text-fd-foreground">{m.label}</span>
                      {m.badge ? (
                        <span className="rounded-full border px-1.5 py-0.5 font-mono text-[10px] text-fd-muted-foreground">
                          {m.badge}
                        </span>
                      ) : null}
                    </div>
                    <span className="text-xs leading-snug">{m.desc}</span>
                  </button>
                );
              })}
            </div>
          </div>

          <div>
            <p className="mb-2 flex items-center gap-1.5 font-mono text-[11px] font-medium uppercase tracking-wider text-fd-muted-foreground">
              <GitBranch className="size-3.5" aria-hidden /> 2. Delivery &amp; Autonomy Mode
            </p>
            <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
              {DELIVERY_MODES.map((m) => {
                const on = delivery === m.id;
                return (
                  <button
                    key={m.id}
                    type="button"
                    onClick={() => setDelivery(m.id)}
                    className={cn(
                      'flex flex-col gap-1 rounded-xl border p-3 text-left transition-colors',
                      on
                        ? 'border-fd-primary bg-fd-primary/8 text-fd-foreground'
                        : 'border-fd-border bg-fd-background/60 text-fd-muted-foreground hover:border-fd-primary/40 hover:text-fd-foreground',
                    )}
                  >
                    <div className="flex items-center justify-between gap-1.5">
                      <span className="text-sm font-semibold text-fd-foreground">{m.label}</span>
                    </div>
                    <span className="text-xs leading-snug">{m.desc}</span>
                  </button>
                );
              })}
            </div>
            {delivery === 'dark' ? (
              <p className="mt-2 flex items-center gap-2 rounded-lg border border-amber-500/40 bg-amber-500/10 px-3 py-2 text-xs text-fd-foreground">
                <ShieldAlert className="size-4 shrink-0 text-amber-500" aria-hidden />
                Dark Factory automatically tracks comprehension debt and pauses when unreviewed lines exceed your threshold.
              </p>
            ) : null}
          </div>

          <div>
            <p className="mb-2 flex items-center gap-1.5 font-mono text-[11px] font-medium uppercase tracking-wider text-fd-muted-foreground">
              <Sparkles className="size-3.5" aria-hidden /> 3. Capabilities &amp; Features
            </p>
            <div className="grid gap-2 sm:grid-cols-3">
              {FEATURE_LIST.map((f) => {
                const on = activeFeatures.includes(f.id);
                return (
                  <button
                    key={f.id}
                    type="button"
                    onClick={() => toggleFeature(f.id)}
                    className={cn(
                      'flex flex-col gap-1 rounded-xl border p-3 text-left transition-colors',
                      on
                        ? 'border-fd-primary bg-fd-primary/8 text-fd-foreground'
                        : 'border-fd-border bg-fd-background/60 text-fd-muted-foreground hover:border-fd-primary/40',
                    )}
                  >
                    <span className="flex items-center justify-between text-xs font-semibold text-fd-foreground">
                      {f.label}
                      <span className={cn('size-2 rounded-full', on ? 'bg-fd-primary' : 'bg-fd-border')} />
                    </span>
                    <span className="text-[11px] leading-snug">{f.desc}</span>
                  </button>
                );
              })}
            </div>
            <div className="mt-2.5 flex flex-wrap items-center gap-3 text-xs text-fd-muted-foreground">
              <label className="inline-flex cursor-pointer items-center gap-2">
                <input
                  type="checkbox"
                  checked={simulated}
                  onChange={(e) => setSimulated(e.target.checked)}
                  className="accent-fd-primary"
                />
                Simulated model (no API key needed)
              </label>
              {exec === 'loop' ? (
                <label className="inline-flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={activeFeatures.includes('skip-review-stages')}
                    onChange={() => toggleFeature('skip-review-stages')}
                    className="accent-fd-primary"
                  />
                  Skip separate validate/critic stages
                </label>
              ) : null}
              {delivery === 'dark' ? (
                <label className="inline-flex cursor-pointer items-center gap-2">
                  <input
                    type="checkbox"
                    checked={activeFeatures.includes('dark-t3')}
                    onChange={() => toggleFeature('dark-t3')}
                    className="accent-fd-primary"
                  />
                  Allow T3 auto-merge on passing receipt
                </label>
              ) : null}
            </div>
          </div>

          <div>
            <p className="mb-2 flex items-center gap-1.5 font-mono text-[11px] font-medium uppercase tracking-wider text-fd-muted-foreground">
              <Database className="size-3.5" aria-hidden /> 4. State Database
            </p>
            <div className="grid gap-2 sm:grid-cols-3">
              {DATABASES.map((d) => {
                const on = db === d.id;
                return (
                  <button
                    key={d.id}
                    type="button"
                    onClick={() => setDb(d.id)}
                    className={cn(
                      'flex flex-col gap-0.5 rounded-xl border p-2.5 text-left transition-colors',
                      on
                        ? 'border-fd-primary bg-fd-primary/8 text-fd-foreground'
                        : 'border-fd-border bg-fd-background/60 text-fd-muted-foreground hover:border-fd-primary/40',
                    )}
                  >
                    <div className="flex items-center justify-between gap-1">
                      <span className="text-xs font-semibold text-fd-foreground">{d.label}</span>
                      <span className="font-mono text-[10px] text-fd-muted-foreground">{d.badge}</span>
                    </div>
                    <span className="text-[11px] leading-snug">{d.desc}</span>
                  </button>
                );
              })}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-4">
            <div className="flex items-center gap-2">
              <Layers className="size-3.5 text-fd-muted-foreground" aria-hidden />
              <span className="font-mono text-[11px] uppercase tracking-wider text-fd-muted-foreground">Bundle</span>
              <div className="inline-flex rounded-lg border bg-fd-background p-0.5 text-xs">
                {(
                  [
                    ['default', 'Default'],
                    ['trace', '+ Tracing'],
                    ['all', 'Full (--with all)'],
                  ] as const
                ).map(([id, label]) => (
                  <button
                    key={id}
                    type="button"
                    onClick={() => setBundle(id)}
                    className={cn(
                      'rounded-md px-2.5 py-1 font-medium transition-colors',
                      bundle === id ? 'bg-fd-primary text-fd-primary-foreground' : 'text-fd-muted-foreground hover:text-fd-foreground',
                    )}
                  >
                    {label}
                  </button>
                ))}
              </div>
            </div>
            <label className="flex items-center gap-2 text-xs text-fd-muted-foreground">
              <span className="font-mono text-[11px] uppercase tracking-wider">Directory</span>
              <input
                type="text"
                value={dirName}
                onChange={(e) => setDirName(e.target.value)}
                className="w-36 rounded-lg border bg-fd-background px-2.5 py-1 font-mono text-xs text-fd-foreground"
              />
            </label>
          </div>
        </div>

        <div className="flex flex-col overflow-hidden rounded-xl border bg-zinc-950 text-zinc-100 lg:col-span-5">
          <div className="flex items-center justify-between border-b border-zinc-800 px-3.5 py-2.5">
            <div className="flex items-center gap-1.5">
              <Terminal className="size-3.5 text-zinc-400" aria-hidden />
              <button
                type="button"
                onClick={() => setTab('cli')}
                className={cn(
                  'rounded-md px-2 py-0.5 font-mono text-xs transition-colors',
                  tab === 'cli' ? 'bg-zinc-800 text-white' : 'text-zinc-400 hover:text-zinc-200',
                )}
              >
                goflow factory init
              </button>
              <button
                type="button"
                onClick={() => setTab('json')}
                className={cn(
                  'rounded-md px-2 py-0.5 font-mono text-xs transition-colors',
                  tab === 'json' ? 'bg-zinc-800 text-white' : 'text-zinc-400 hover:text-zinc-200',
                )}
              >
                factory/project.json
              </button>
            </div>
            <button
              type="button"
              onClick={copy}
              className="inline-flex items-center gap-1 rounded-md border border-zinc-800 bg-zinc-900 px-2 py-1 font-mono text-[11px] text-zinc-300 transition-colors hover:border-zinc-700 hover:text-white"
            >
              {copied ? <Check className="size-3 text-emerald-400" /> : <Copy className="size-3" />}
              {copied ? 'Copied' : 'Copy'}
            </button>
          </div>
          <pre className="flex-1 overflow-auto p-4 font-mono text-xs leading-relaxed text-zinc-200">
            <code>{activeText}</code>
          </pre>
        </div>
      </div>
    </div>
  );
}

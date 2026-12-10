/**
 * The playbook's stages and the factory packages they add, for the
 * playbook page's components. Mirrors playbooks/factory/components.go (the
 * `Stage` of each component) and the stage headings of
 * content/docs/guide/factory-playbook.mdx, whose ids are `stage-<n>`.
 */

export interface StageInfo {
  n: number;
  title: string;
  /** what the stage adds, in a few words */
  adds: string;
}

export const STAGES: StageInfo[] = [
  { n: 0, title: 'Scaffold and verify', adds: 'A factory project that builds' },
  { n: 1, title: 'The mission loop', adds: 'Work orders → receipts → merges' },
  { n: 2, title: 'Policy, receipts and audit', adds: 'Pure decisions, a hash chain' },
  { n: 3, title: 'Platform services', adds: 'Postgres / SQL / Redis, queue, identity, secrets' },
  { n: 4, title: "The agents' boundary", adds: 'Model gateway, MCP, trackers' },
  { n: 5, title: 'The runner plane', adds: 'Sandboxes, runners, egress' },
  { n: 6, title: 'Gates, evidence and previews', adds: 'Deterministic QA, recordings' },
  { n: 7, title: 'Operate', adds: 'Sentinel, deploys, mission zero' },
  { n: 8, title: 'The desktop', adds: 'Console app, keychain token' },
];

export const stageId = (n: number) => `stage-${n}`;

export interface PackageInfo {
  /** the id `goflow factory init --with` takes */
  id: string;
  /** Go package or directory */
  pkg: string;
  binary?: string;
  href: string;
}

const core = '/docs/guide/factory-trusted-core';
const integrations = '/docs/guide/factory-integrations';
const modelPlane = '/docs/guide/factory-model-plane';
const runnerPlane = '/docs/guide/factory-runner-plane';

export const PACKAGES: Record<string, PackageInfo> = {
  core: { id: 'core', pkg: 'pkg/factory', binary: 'goflow-server', href: '/docs/guide/factory' },
  gateway: { id: 'gateway', pkg: 'pkg/gateway', href: '/docs/guide/gateway' },
  trace: { id: 'trace', pkg: 'pkg/trace', href: '/docs/guide/tracing' },
  console: { id: 'console', pkg: 'pkg/console', href: '/docs/guide/console' },
  cli: { id: 'cli', pkg: 'cmd/goflow', binary: 'goflow', href: '/docs/guide/factory#quick-start-simulated-mode' },
  policy: { id: 'policy', pkg: 'pkg/factory/policy', href: `${core}#policy` },
  receipt: { id: 'receipt', pkg: 'pkg/factory/receipt', href: `${core}#receipt` },
  audit: { id: 'audit', pkg: 'pkg/factory/audit', href: `${core}#audit` },
  pgstore: { id: 'pgstore', pkg: 'pkg/factory/pgstore', href: `${integrations}#postgresql-store` },
  sqlstore: { id: 'sqlstore', pkg: 'pkg/factory/sqlstore', href: `${integrations}#multi-database-storage` },
  redisstore: { id: 'redisstore', pkg: 'pkg/factory/redisstore', href: `${integrations}#multi-database-storage` },
  pgqueue: { id: 'pgqueue', pkg: 'pkg/queue/pgqueue', href: `${integrations}#postgresql-job-queue` },
  identity: { id: 'identity', pkg: 'pkg/factory/identity', href: `${integrations}#identity` },
  secrets: { id: 'secrets', pkg: 'pkg/factory/secrets', href: `${core}#secrets` },
  ca: { id: 'ca', pkg: 'pkg/factory/ca', href: `${core}#ca` },
  blob: { id: 'blob', pkg: 'pkg/factory/blob', href: `${integrations}#object-storage` },
  modelgw: { id: 'modelgw', pkg: 'pkg/factory/modelgw', binary: 'goflow-modelgw', href: `${modelPlane}#model-gateway` },
  gatekeeper: { id: 'gatekeeper', pkg: 'pkg/factory/gatekeeper', href: `${core}#gatekeeper` },
  integrations: { id: 'integrations', pkg: 'pkg/factory/integrations', href: integrations },
  sandbox: { id: 'sandbox', pkg: 'pkg/factory/sandbox', binary: 'goflow-sandboxd', href: '/docs/guide/sandbox' },
  runner: { id: 'runner', pkg: 'pkg/factory/runner', binary: 'goflow-runner', href: `${runnerPlane}#runner` },
  agenthost: { id: 'agenthost', pkg: 'pkg/factory/agenthost', binary: 'goflow-agent-host', href: `${runnerPlane}#agent-host` },
  hooks: { id: 'hooks', pkg: 'pkg/factory/hooks', href: `${runnerPlane}#hooks` },
  egress: { id: 'egress', pkg: 'pkg/factory/egress', binary: 'goflow-egress', href: `${runnerPlane}#egress` },
  gate: { id: 'gate', pkg: 'pkg/factory/gate', href: `${runnerPlane}#gate` },
  recorder: { id: 'recorder', pkg: 'pkg/factory/recorder', href: `${modelPlane}#qa-recorder` },
  laya: { id: 'laya', pkg: 'pkg/factory/laya', binary: 'goflow-laya', href: `${modelPlane}#laya-decision-service` },
  extract: { id: 'extract', pkg: 'pkg/factory/extract', href: `${modelPlane}#document-extraction` },
  preview: { id: 'preview', pkg: 'pkg/factory/preview', href: `${runnerPlane}#previews` },
  previewproxy: { id: 'previewproxy', pkg: 'pkg/factory/previewproxy', href: `${runnerPlane}#previews` },
  sentinel: { id: 'sentinel', pkg: 'pkg/factory/sentinel', binary: 'goflow-sentinel', href: `${core}#sentinel` },
  deploy: { id: 'deploy', pkg: 'pkg/factory/deploy', href: `${integrations}#deploy-targets` },
  desktop: { id: 'desktop', pkg: 'desktop/', href: '/docs/guide/factory-components#interface' },
};

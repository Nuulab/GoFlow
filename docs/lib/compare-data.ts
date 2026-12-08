/**
 * Feature comparison data for the "How GoFlow compares" homepage section.
 *
 * Every competitor cell was checked against the framework's official docs or
 * repository on `verifiedOn` (sources listed per framework). GoFlow cells were
 * checked against this repository's code (pkg/**). "partial" always carries a
 * note saying what is missing or where the feature lives. Corrections welcome:
 * open an issue or PR with a link to the source.
 */

export type Support = 'yes' | 'partial' | 'no' | 'unverified';

export interface Cell {
  value: Support;
  /** Short qualifier, shown under the mark. Required for "partial". */
  note?: string;
}

export interface Source {
  label: string;
  url: string;
}

export const featureIds = [
  'agents',
  'failover',
  'durable',
  'queue',
  'cron',
  'mcp',
  'codeMode',
  'memory',
  'tracing',
  'visualBuilder',
  'singleBinary',
  'jsSdk',
] as const;

export type FeatureId = (typeof featureIds)[number];

export interface Feature {
  id: FeatureId;
  label: string;
  description: string;
}

export interface Framework {
  id: string;
  name: string;
  /** What kind of tool it is, in a few words. */
  kind: string;
  language: string;
  license: string;
  /** Latest stable release checked on `verifiedOn`. */
  version: string;
  verifiedOn: string;
  sources: Source[];
  cells: Record<FeatureId, Cell>;
  highlight?: boolean;
}

export const features: Feature[] = [
  { id: 'agents', label: 'Agents with tool calling', description: 'A built-in model → tool → model loop.' },
  {
    id: 'failover',
    label: 'Provider gateway with failover',
    description: 'Many LLM providers behind one API, with automatic fallback when one fails.',
  },
  {
    id: 'durable',
    label: 'Durable workflows',
    description: 'Persisted runs that survive restarts, with signals, human approvals and sagas (compensation).',
  },
  { id: 'queue', label: 'Job queue + dead-letter queue', description: 'Background jobs with retries and a DLQ.' },
  { id: 'cron', label: 'Cron / scheduled runs', description: 'Built-in schedules, no external scheduler needed.' },
  { id: 'mcp', label: 'MCP server + client', description: 'Expose tools over MCP and consume MCP servers.' },
  {
    id: 'codeMode',
    label: 'Tool batching / code mode',
    description: 'The model writes one script that calls many tools, instead of one round trip per call.',
  },
  { id: 'memory', label: 'Long-term memory', description: 'Built-in memory that persists across sessions.' },
  { id: 'tracing', label: 'Tracing UI', description: 'Run/trace views that ship with the open-source project.' },
  { id: 'visualBuilder', label: 'Visual builder', description: 'Drag-and-drop or graph editor for flows.' },
  {
    id: 'singleBinary',
    label: 'Single-binary deploy',
    description: 'Ships as, or compiles to, one self-contained executable.',
  },
  { id: 'jsSdk', label: 'JS SDK for any framework', description: 'Callable from any JavaScript/TypeScript app.' },
];

const VERIFIED = '2026-12-07';

const y = (note?: string): Cell => ({ value: 'yes', note });
const p = (note: string): Cell => ({ value: 'partial', note });
const n = (note?: string): Cell => ({ value: 'no', note });

export const frameworks: Framework[] = [
  {
    id: 'goflow',
    name: 'GoFlow',
    kind: 'AI backend framework',
    language: 'Go (+ TypeScript SDK)',
    license: 'MIT',
    version: 'main',
    verifiedOn: VERIFIED,
    highlight: true,
    sources: [{ label: 'nuulab/goflow (pkg/)', url: 'https://github.com/nuulab/goflow/tree/main/pkg' }],
    cells: {
      agents: y('pkg/ai ToolLoopAgent, pkg/agent'),
      failover: y('pkg/gateway: routing, fallbacks, BYOK'),
      durable: y('Signals, approvals, compensation; Redis or memory store'),
      queue: y('Redis/Dragonfly + in-memory; DLQ'),
      cron: y('workflow.Cron'),
      mcp: y('Both (pkg/mcp)'),
      codeMode: y('pkg/mcp/codemode (sandboxed JS)'),
      memory: y('pkg/memory: hybrid search, file/memory stores'),
      tracing: y('Built-in console: trace waterfall, workflow step timeline, LLM call view; OTLP export'),
      visualBuilder: y('Workflow Kit: embeddable canvas editor for end-user workflows (Web Components)'),
      singleBinary: y('Server + embedded console'),
      jsSdk: y('@nuulab/goflow'),
    },
  },
  {
    id: 'vercel-ai',
    name: 'Vercel AI SDK',
    kind: 'TypeScript AI toolkit',
    language: 'TypeScript',
    license: 'Apache-2.0',
    version: 'ai 7.1.1',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'vercel/ai', url: 'https://github.com/vercel/ai' },
      { label: 'MCP tools', url: 'https://ai-sdk.dev/docs/ai-sdk-core/mcp-tools' },
      { label: 'Code mode', url: 'https://ai-sdk.dev/docs/ai-sdk-core/code-mode' },
      { label: 'Memory', url: 'https://ai-sdk.dev/docs/agents/memory' },
      { label: 'DevTools', url: 'https://ai-sdk.dev/docs/ai-sdk-core/devtools' },
      { label: 'AI Gateway provider options', url: 'https://vercel.com/docs/ai-gateway/models-and-providers/provider-options' },
      { label: 'Workflow SDK + AI', url: 'https://workflow-sdk.dev/docs/ai' },
    ],
    cells: {
      agents: y('ToolLoopAgent'),
      failover: p('Failover via the hosted Vercel AI Gateway'),
      durable: p('Separate Workflow SDK; sagas are a cookbook pattern'),
      queue: n('No DLQ documented'),
      cron: n(),
      mcp: p('Client only'),
      codeMode: y('@ai-sdk/code-mode (experimental)'),
      memory: n('Points to provider tools / third parties'),
      tracing: p('Local DevTools; production via Vercel / OTel'),
      visualBuilder: n(),
      singleBinary: n('npm library'),
      jsSdk: y(),
    },
  },
  {
    id: 'langchain',
    name: 'LangChain + LangGraph',
    kind: 'Agent framework + graph runtime',
    language: 'Python, TypeScript',
    license: 'MIT (LangSmith is commercial)',
    version: 'langgraph 1.2.25, langchain 1.5.2',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'langchain-ai/langgraph', url: 'https://github.com/langchain-ai/langgraph' },
      { label: 'Built-in middleware', url: 'https://docs.langchain.com/oss/python/langchain/middleware/built-in' },
      { label: 'Durable execution', url: 'https://docs.langchain.com/oss/python/langgraph/durable-execution' },
      { label: 'Interrupts', url: 'https://docs.langchain.com/oss/python/langgraph/interrupts' },
      { label: 'MCP', url: 'https://docs.langchain.com/oss/python/langchain/mcp' },
      { label: 'Agent Server', url: 'https://docs.langchain.com/langsmith/agent-server' },
      { label: 'Cron jobs', url: 'https://docs.langchain.com/langsmith/cron-jobs' },
    ],
    cells: {
      agents: y('create_agent'),
      failover: y('ModelFallbackMiddleware, with_fallbacks'),
      durable: p('Checkpoints + interrupts; no sagas'),
      queue: p('Commercial Agent Server only; no DLQ'),
      cron: p('Commercial Agent Server only'),
      mcp: p('OSS client; server via commercial Agent Server'),
      codeMode: p('Deep Agents interpreter middleware (opt-in)'),
      memory: y('LangGraph Store'),
      tracing: p('LangSmith (separate hosted product)'),
      visualBuilder: p('LangSmith Agent Builder (form-based)'),
      singleBinary: n('pip/npm; server ships as Docker'),
      jsSdk: y('LangChain.js / LangGraph.js'),
    },
  },
  {
    id: 'langflow',
    name: 'Langflow',
    kind: 'Visual flow builder',
    language: 'Python (+ React UI)',
    license: 'MIT',
    version: '1.13.5',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'langflow-ai/langflow', url: 'https://github.com/langflow-ai/langflow' },
      { label: 'MCP server', url: 'https://docs.langflow.org/mcp-server' },
      { label: 'Human-in-the-loop', url: 'https://docs.langflow.org/human-in-the-loop' },
      { label: 'Memory bases', url: 'https://docs.langflow.org/memory-bases' },
      { label: 'Traces', url: 'https://docs.langflow.org/traces' },
      { label: 'Code agents', url: 'https://docs.langflow.org/bundles-codeagents' },
    ],
    cells: {
      agents: y('Agent component'),
      failover: p('Many providers; no error-driven failover'),
      durable: p('HITL pause/resume; no signals or sagas'),
      queue: p('Background jobs; DLQ not documented'),
      cron: p('Schedule trigger in code, not yet documented'),
      mcp: y('Both'),
      codeMode: p('Code Agents bundle (beta)'),
      memory: y('Memory bases'),
      tracing: y('Built-in traces'),
      visualBuilder: y('Drag-and-drop canvas'),
      singleBinary: n('pip/uv/Docker'),
      jsSdk: p('REST API; JS client not maintained since 2025'),
    },
  },
  {
    id: 'langchaingo',
    name: 'langchaingo',
    kind: 'Go LLM library',
    language: 'Go',
    license: 'MIT',
    version: 'v0.1.16',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'tmc/langchaingo', url: 'https://github.com/tmc/langchaingo' },
      { label: 'agents package', url: 'https://pkg.go.dev/github.com/tmc/langchaingo/agents' },
    ],
    cells: {
      agents: y('agents.Executor'),
      failover: p('~20 providers; no fallback'),
      durable: n(),
      queue: n(),
      cron: n(),
      mcp: n('Third-party adapters only'),
      codeMode: n(),
      memory: p('Persisted chat history; no semantic memory'),
      tracing: n('Callbacks only'),
      visualBuilder: n(),
      singleBinary: y('Compiles into your binary'),
      jsSdk: n(),
    },
  },
  {
    id: 'eino',
    name: 'Eino',
    kind: 'Go LLM framework (CloudWeGo)',
    language: 'Go',
    license: 'Apache-2.0',
    version: 'v0.9.23',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'cloudwego/eino', url: 'https://github.com/cloudwego/eino' },
      { label: 'Overview', url: 'https://www.cloudwego.io/docs/eino/overview/' },
      { label: 'Agent HITL', url: 'https://www.cloudwego.io/docs/eino/core_modules/eino_adk/agent_hitl/' },
      {
        label: 'Checkpoint / interrupt',
        url: 'https://www.cloudwego.io/docs/eino/core_modules/chain_and_graph_orchestration/checkpoint_interrupt',
      },
      {
        label: 'Visual orchestration plugin',
        url: 'https://www.cloudwego.io/docs/eino/core_modules/devops/visual_orchestration_plugin_guide/',
      },
    ],
    cells: {
      agents: y('ADK ChatModelAgent, ReAct'),
      failover: y('ADK model failover across models you supply'),
      durable: p('Interrupt/resume with checkpoints; no signals or sagas'),
      queue: n(),
      cron: n(),
      mcp: p('Client (eino-ext)'),
      codeMode: p('Parallel tool calls; no code mode'),
      memory: n('Cookbook examples only'),
      tracing: p('Callbacks to external tools'),
      visualBuilder: y('Eino Dev IDE plugin'),
      singleBinary: y('Compiles into your binary'),
      jsSdk: n(),
    },
  },
  {
    id: 'genkit',
    name: 'Genkit',
    kind: 'AI framework (Google)',
    language: 'TypeScript, Go, Python (beta)',
    license: 'Apache-2.0',
    version: 'JS 1.44.0, Go v1.14.0',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'genkit-ai/genkit', url: 'https://github.com/genkit-ai/genkit' },
      { label: 'Middleware', url: 'https://genkit.dev/docs/js/middleware/' },
      { label: 'MCP', url: 'https://genkit.dev/docs/js/model-context-protocol/' },
      { label: 'Agents', url: 'https://genkit.dev/docs/js/agents/overview/' },
      { label: 'Interrupts', url: 'https://genkit.dev/docs/js/agents/interrupts/' },
      { label: 'Developer tools', url: 'https://genkit.dev/docs/js/devtools/' },
    ],
    cells: {
      agents: y('Tool loop; Agents API in beta'),
      failover: y('fallback() middleware'),
      durable: p('Interrupts from session snapshots; no signals or sagas'),
      queue: p('Background agents (beta); no queue or DLQ'),
      cron: n('External scheduler'),
      mcp: y('Both'),
      codeMode: n(),
      memory: p('Session stores; no semantic memory'),
      tracing: y('Local Developer UI'),
      visualBuilder: n(),
      singleBinary: y('Go SDK'),
      jsSdk: y(),
    },
  },
  {
    id: 'mastra',
    name: 'Mastra',
    kind: 'TypeScript agent framework',
    language: 'TypeScript',
    license: 'Apache-2.0 (ee/ source-available)',
    version: '@mastra/core 1.87.0',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'mastra-ai/mastra', url: 'https://github.com/mastra-ai/mastra' },
      { label: 'Scheduled workflows', url: 'https://mastra.ai/docs/workflows/scheduled-workflows' },
      { label: 'Suspend and resume', url: 'https://mastra.ai/docs/workflows/suspend-and-resume' },
      { label: 'Code mode', url: 'https://mastra.ai/docs/agents/code-mode' },
      { label: 'MCP', url: 'https://mastra.ai/docs/connections/mcp' },
      { label: 'Studio', url: 'https://mastra.ai/docs/studio/overview' },
    ],
    cells: {
      agents: y(),
      failover: y('Model fallback list'),
      durable: p('Snapshots, suspend/resume, signals; no built-in sagas'),
      queue: p('Background tasks retry; no DLQ'),
      cron: y('Workflow schedules'),
      mcp: y('Both'),
      codeMode: y('createCodeMode()'),
      memory: y('@mastra/memory'),
      tracing: y('Local Studio'),
      visualBuilder: p('Graph view + form editor; no drag-and-drop'),
      singleBinary: n('Node bundle'),
      jsSdk: y('@mastra/client-js'),
    },
  },
  {
    id: 'temporal',
    name: 'Temporal',
    kind: 'Durable execution platform',
    language: 'Go server; SDKs in 7 languages',
    license: 'MIT (Temporal Cloud is commercial)',
    version: 'server v1.32.2',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'temporalio/temporal', url: 'https://github.com/temporalio/temporal' },
      { label: 'AI', url: 'https://docs.temporal.io/ai' },
      { label: 'Message passing', url: 'https://docs.temporal.io/encyclopedia/workflow-message-passing' },
      { label: 'Schedules', url: 'https://docs.temporal.io/schedule' },
      { label: 'Saga pattern', url: 'https://docs.temporal.io/design-patterns/saga-pattern' },
      { label: 'Dev server', url: 'https://docs.temporal.io/cli/server' },
    ],
    cells: {
      agents: p('Via integrations (AI SDK, OpenAI Agents, …)'),
      failover: n('Activity retries only'),
      durable: y('Signals, updates, saga pattern'),
      queue: p('Task queues + retries; no user-facing DLQ'),
      cron: y('Schedules'),
      mcp: p('Pre-release client'),
      codeMode: n(),
      memory: n(),
      tracing: y('Web UI'),
      visualBuilder: n(),
      singleBinary: p('Dev server only'),
      jsSdk: y('@temporalio/client'),
    },
  },
  {
    id: 'inngest',
    name: 'Inngest',
    kind: 'Durable functions platform',
    language: 'Go server; TS/Go/Python SDKs',
    license: 'SSPL-1.0 server (→ Apache-2.0 after 3 yrs); Apache-2.0 SDKs',
    version: 'server v1.53.0, inngest 4.27.0',
    verifiedOn: VERIFIED,
    sources: [
      { label: 'inngest/inngest', url: 'https://github.com/inngest/inngest' },
      { label: 'License', url: 'https://github.com/inngest/inngest/blob/main/LICENSE.md' },
      { label: 'AgentKit', url: 'https://github.com/inngest/agent-kit' },
      { label: 'Self-hosting', url: 'https://www.inngest.com/docs-markdown/platform-and-operations/self-host-inngest' },
      {
        label: 'Failure handlers',
        url: 'https://www.inngest.com/docs-markdown/durable-execution/guides-and-advanced/error-handling/failure-handlers',
      },
      { label: 'MCP', url: 'https://www.inngest.com/docs-markdown/ai-dev-tools/mcp' },
    ],
    cells: {
      agents: y('AgentKit'),
      failover: p('Many providers; no cross-provider failover'),
      durable: y('waitForEvent/signal, rollbacks, onFailure'),
      queue: p('Retries + replay; no named DLQ'),
      cron: y('Cron triggers'),
      mcp: p('Server operates Inngest itself'),
      codeMode: p('Labs prerelease'),
      memory: p('Labs prerelease'),
      tracing: y('Dev server / self-hosted dashboard'),
      visualBuilder: p('Workflow Kit for end-user workflows'),
      singleBinary: y('Self-host binary'),
      jsSdk: y(),
    },
  },
];

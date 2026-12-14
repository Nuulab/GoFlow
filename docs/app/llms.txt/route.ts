import { appDescription, appName, githubUrl, siteUrl } from '@/lib/shared';
import { source } from '@/lib/source';
import { BUILD_VERSION, STABLE_VERSION } from '@/lib/version';

export const revalidate = false;

const SECTION_ORDER: [string, string][] = [
  ['guide', 'Guides'],
  ['api', 'API Reference'],
  ['sdk', 'JavaScript & TypeScript SDK'],
  ['examples', 'Examples'],
  ['playground', 'Interactive Playgrounds'],
  ['changelog', 'Changelog & Versioning'],
];

export async function GET() {
  const groups = new Map<string, { title: string; url: string; description?: string }[]>();

  for (const page of source.getPages()) {
    const section = page.slugs[0] ?? 'guide';
    const list = groups.get(section) ?? [];
    list.push({
      title: page.data.title,
      url: page.url,
      description: page.data.description,
    });
    groups.set(section, list);
  }

  const lines: string[] = [
    `# ${appName}`,
    '',
    `> ${appDescription}`,
    '',
    `- Version: v${BUILD_VERSION}`,
    `- License: MIT`,
    `- Homepage: ${siteUrl}/`,
    `- Documentation: ${siteUrl}/docs`,
    `- Full LLM Context (all docs in one Markdown file): ${siteUrl}/llms-full.txt`,
    `- XML Sitemap: ${siteUrl}/sitemap.xml`,
    `- GitHub Repository: ${githubUrl}`,
    `- Go Module: \`go get github.com/nuulab/goflow@v${STABLE_VERSION}\``,
    `- CLI Install: \`go install github.com/nuulab/goflow/cmd/goflow@v${STABLE_VERSION}\``,
    `- JS/TS Packages: \`@nuulab/goflow@${STABLE_VERSION}\`, \`@nuulab/workflow-kit@${STABLE_VERSION}\``,
    '',
    '## Key Capabilities',
    '',
    '- **AI SDK & Agents (`pkg/ai`, `pkg/agent`):** `GenerateText`, `StreamText`, `GenerateObject`, embeddings, parallel tool execution, and structured multi-agent orchestration.',
    '- **Coding Agent Harness (`pkg/harness`, `goflow code`):** Minimalist coding-agent runtime with 4 core tools (`read`, `write`, `edit`, `bash`), tree-structured JSONL sessions with in-place branching and compaction, mid-session model hot-swapping, hot-reloadable `.goflow/extensions/*.js` extensions, interactive ANSI TUI, JSON-RPC 2.0 (`--rpc`), and opt-in `/api/harness` HTTP+SSE API.',
    '- **Model Gateway (`pkg/gateway`):** Unified OpenAI, Anthropic, Gemini, and Ollama routing with automatic failover, health checks, and cost/latency metrics.',
    '- **Durable Workflows & Queues (`pkg/workflow`, `pkg/queue`, `pkg/queue/pgqueue`):** Checkpointable workflows with retries, sleep, webhook hooks, and Redis/Dragonfly/PostgreSQL queues.',
    '- **MCP Platform (`pkg/mcp`):** Streamable HTTP and stdio MCP server, gateway mode (`search_tools`, `describe_tools`, `call_tools`, `run_code`), custom tools, and upstream MCP aggregation.',
    '- **Workflow Kit (`pkg/workflowkit`, `@nuulab/workflow-kit`):** Embeddable Web Components & React editor for end-user automations.',
    '- **GoFlow Factory (`pkg/factory`, `playbooks/factory`):** Software factory supporting all 10 execution and delivery models (Pipeline, Agentic Loops, Agent Harnesses, Agent Swarms, Foreman DAGs, Self-Healing CI, PR Factory, Release Factory, Fleet Factory, Dark Factory + Comprehension Debt, and Self-Improving Telemetry) with File, Memory, PostgreSQL (`pgstore`), SQLite/MySQL/Turso (`sqlstore`), and Redis/DragonflyDB (`redisstore`) backends.',
    '- **Tracing & Console (`pkg/trace`, `pkg/console`):** OpenTelemetry-compatible tracing and an embedded operational Console UI at `/console/`.',
    '',
    'Tip for AI agents: Append `.md` to any documentation URL (or send `Accept: text/markdown`) to fetch clean raw Markdown for that page.',
    '',
  ];

  const handled = new Set<string>();
  for (const [key, heading] of SECTION_ORDER) {
    const pages = groups.get(key);
    if (!pages?.length) continue;
    handled.add(key);
    lines.push(`## ${heading}`, '');
    for (const p of pages) {
      const desc = p.description ? `: ${p.description}` : '';
      lines.push(`- [${p.title}](${siteUrl}${p.url}.md)${desc}`);
    }
    lines.push('');
  }

  for (const [key, pages] of groups.entries()) {
    if (handled.has(key) || !pages.length) continue;
    lines.push(`## ${key}`, '');
    for (const p of pages) {
      const desc = p.description ? `: ${p.description}` : '';
      lines.push(`- [${p.title}](${siteUrl}${p.url}.md)${desc}`);
    }
    lines.push('');
  }

  return new Response(lines.join('\n'), {
    headers: {
      'Content-Type': 'text/plain; charset=utf-8',
      'Cache-Control': 'public, max-age=3600, s-maxage=86400, stale-while-revalidate=86400',
    },
  });
}

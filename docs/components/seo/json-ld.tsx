import { headers } from 'next/headers';
import {
  appDescription,
  appName,
  appTagline,
  githubUrl,
  organizationName,
  organizationUrl,
  siteUrl,
} from '@/lib/shared';
import { BUILD_VERSION, STABLE_VERSION } from '@/lib/version';

export interface FaqItem {
  question: string;
  answer: string;
}

/** Shared source of truth for both the visible homepage FAQ and FAQPage JSON-LD (AEO). */
export const HOME_FAQS: FaqItem[] = [
  {
    question: 'What is GoFlow?',
    answer:
      'GoFlow is an open-source (MIT) Go framework by Nuulab for building production AI backends. One Go module includes an AI SDK (GenerateText, StreamText, GenerateObject), tool-using agents, a multi-provider model gateway with failover, durable workflows, Redis/Dragonfly and PostgreSQL job queues, a Model Context Protocol (MCP) server, OpenTelemetry tracing with an embedded Console UI, Workflow Kit, and GoFlow Factory.',
  },
  {
    question: 'What is GoFlow Harness (goflow code)?',
    answer:
      'GoFlow Harness (pkg/harness and the goflow code CLI) is a minimalist, zero-bloat coding agent runtime built natively on GoFlow. It exposes four core tools (read, write, edit, bash), tree-structured JSONL sessions with in-place branching and compaction, mid-session model hot-swapping over pkg/gateway, hot-reloadable .goflow/extensions/*.js extensions, an interactive ANSI TUI, headless JSON-RPC 2.0 (--rpc), an opt-in /api/harness HTTP+SSE API, and optional integration into GoFlow Factory stages.',
  },
  {
    question: 'What execution and delivery models does GoFlow Factory support?',
    answer:
      'GoFlow Factory supports all 10 execution and delivery models: Structured Pipelines, Agentic Loops (Ralph/dark loops), Agent Harnesses, Dynamic Peer-to-Peer Agent Swarms, Foreman DAG orchestrators, Event-Driven Self-Healing CI loops, PR Factory, Release Factory (batched release branches), Fleet Factory (bounded blast-radius auto-merge), Dark Factory with comprehension debt tracking, and Self-Improving Telemetry with rollbackable meta-agent proposals.',
  },
  {
    question: 'Does GoFlow Factory only work with PostgreSQL?',
    answer:
      'No. GoFlow Factory ships with five persistence backends out of the box: built-in FileStore (zero setup) and MemoryStore, native PostgreSQL via pkg/factory/pgstore (pgx/v5), universal SQL via pkg/factory/sqlstore (supporting SQLite, Turso/libSQL, MySQL, MariaDB, TiDB, PlanetScale, PostgreSQL, and CockroachDB), and Redis/DragonflyDB/Valkey via pkg/factory/redisstore.',
  },
  {
    question: 'Can I use GoFlow with React, Vue, Svelte, or plain TypeScript?',
    answer:
      'Yes. @nuulab/goflow is a framework-agnostic TypeScript SDK with typed controllers for agents, workflows, queues, gateway, MCP tools, traces, and the Factory API, plus a reactive UI session layer that works with React, Vue, Svelte, Solid, or vanilla JS. @nuulab/workflow-kit also ships standard Web Components and React wrappers for embeddable end-user workflow editors.',
  },
  {
    question: 'How does GoFlow support Model Context Protocol (MCP)?',
    answer:
      'GoFlow includes a built-in MCP server over Streamable HTTP (/mcp) and stdio (goflow mcp serve), a gateway mode that exposes search_tools, describe_tools, call_tools, and run_code to keep LLM schema overhead flat, runtime custom HTTP/script tools, and upstream MCP server aggregation.',
  },
  {
    question: 'How is GoFlow licensed and how do I install it?',
    answer:
      `GoFlow is open-source under the MIT License. Install the Go module with "go get github.com/nuulab/goflow@v${STABLE_VERSION}", install the CLI with "go install github.com/nuulab/goflow/cmd/goflow@v${STABLE_VERSION}", or scaffold a custom software factory with "goflow factory init".`,
  },
];

async function JsonLdScript({ data }: { data: Record<string, unknown> }) {
  const nonce = (await headers()).get('x-nonce') ?? undefined;
  const json = JSON.stringify(data).replace(/</g, '\\u003c');
  return <script nonce={nonce} type="application/ld+json" dangerouslySetInnerHTML={{ __html: json }} />;
}

export function HomeJsonLd() {
  const data = {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'Organization',
        '@id': `${siteUrl}/#organization`,
        name: organizationName,
        url: organizationUrl,
        sameAs: [githubUrl, organizationUrl],
        logo: {
          '@type': 'ImageObject',
          url: `${siteUrl}/icon.png`,
        },
      },
      {
        '@type': 'WebSite',
        '@id': `${siteUrl}/#website`,
        name: appName,
        url: `${siteUrl}/`,
        description: appDescription,
        publisher: { '@id': `${siteUrl}/#organization` },
        inLanguage: 'en-US',
        potentialAction: {
          '@type': 'SearchAction',
          target: {
            '@type': 'EntryPoint',
            urlTemplate: `${siteUrl}/docs?q={search_term_string}`,
          },
          'query-input': 'required name=search_term_string',
        },
      },
      {
        '@type': 'SoftwareApplication',
        '@id': `${siteUrl}/#software`,
        name: appName,
        headline: `${appName} — ${appTagline}`,
        description: appDescription,
        applicationCategory: 'DeveloperApplication',
        operatingSystem: 'Linux, macOS, Windows',
        softwareVersion: STABLE_VERSION,
        url: `${siteUrl}/`,
        downloadUrl: `${githubUrl}/releases/tag/v${STABLE_VERSION}`,
        codeRepository: githubUrl,
        license: `${githubUrl}/blob/main/LICENSE`,
        programmingLanguage: ['Go', 'TypeScript'],
        author: { '@id': `${siteUrl}/#organization` },
        offers: {
          '@type': 'Offer',
          price: '0',
          priceCurrency: 'USD',
        },
      },
      {
        '@type': 'FAQPage',
        '@id': `${siteUrl}/#faq`,
        mainEntity: HOME_FAQS.map((item) => ({
          '@type': 'Question',
          name: item.question,
          acceptedAnswer: {
            '@type': 'Answer',
            text: item.answer,
          },
        })),
      },
    ],
  };

  return <JsonLdScript data={data} />;
}

export function DocPageJsonLd({
  title,
  description,
  url,
  imageUrl,
  slugs,
}: {
  title: string;
  description?: string;
  url: string;
  imageUrl: string;
  slugs: string[];
}) {
  const fullUrl = `${siteUrl}${url}`;
  const fullImageUrl = imageUrl.startsWith('http') ? imageUrl : `${siteUrl}${imageUrl}`;

  const breadcrumbs = [
    { name: 'Home', item: `${siteUrl}/` },
    { name: 'Docs', item: `${siteUrl}/docs` },
    ...slugs.map((slug, idx) => ({
      name:
        idx === slugs.length - 1
          ? title
          : slug
              .split('-')
              .map((w) => w.charAt(0).toUpperCase() + w.slice(1))
              .join(' '),
      item: `${siteUrl}/docs/${slugs.slice(0, idx + 1).join('/')}`,
    })),
  ];

  const data = {
    '@context': 'https://schema.org',
    '@graph': [
      {
        '@type': 'TechArticle',
        '@id': `${fullUrl}#article`,
        headline: title,
        description: description ?? appDescription,
        url: fullUrl,
        image: fullImageUrl,
        version: BUILD_VERSION,
        inLanguage: 'en-US',
        author: {
          '@type': 'Organization',
          name: organizationName,
          url: organizationUrl,
        },
        publisher: {
          '@type': 'Organization',
          name: organizationName,
          url: organizationUrl,
          logo: {
            '@type': 'ImageObject',
            url: `${siteUrl}/icon.png`,
          },
        },
        isPartOf: {
          '@type': 'WebSite',
          name: appName,
          url: `${siteUrl}/`,
        },
        mainEntityOfPage: fullUrl,
      },
      {
        '@type': 'BreadcrumbList',
        '@id': `${fullUrl}#breadcrumb`,
        itemListElement: breadcrumbs.map((b, i) => ({
          '@type': 'ListItem',
          position: i + 1,
          name: b.name,
          item: b.item,
        })),
      },
    ],
  };

  return <JsonLdScript data={data} />;
}

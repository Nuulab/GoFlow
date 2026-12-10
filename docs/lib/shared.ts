import { createGetUrl } from 'fumadocs-core/source';

export const appName = 'GoFlow';
export const appTagline = 'AI agents, durable workflows and job queues for Go.';
export const appDescription =
  'Open-source Go framework for production AI agents, durable workflows, multi-provider AI gateway, MCP server, Workflow Kit, and multi-mode GoFlow Factory with SQLite, PostgreSQL, MySQL, and Redis stores.';
export const siteUrl = (process.env.NEXT_PUBLIC_SITE_URL || 'https://www.goflowai.dev').replace(/\/$/, '');
export const organizationName = 'Nuulab';
export const organizationUrl = 'https://nuulab.com';
export const docsRoute = '/docs';
export const docsImageRoute = '/og/docs';

export const appKeywords = [
  'GoFlow',
  'Go AI framework',
  'Golang AI agents',
  'durable workflows Go',
  'GoFlow Factory',
  'AI software factory',
  'agentic loops',
  'agent swarms',
  'Model Context Protocol Go',
  'MCP server Go',
  'AI gateway Go',
  'Workflow Kit',
  'Redis job queue Go',
  'PostgreSQL job queue Go',
  'OpenTelemetry AI tracing',
  'TypeScript AI SDK',
];

export const gitConfig = {
  user: 'nuulab',
  repo: 'goflow',
  branch: 'main',
};

export const githubUrl = `https://github.com/${gitConfig.user}/${gitConfig.repo}`;

const getImageUrl = createGetUrl(docsImageRoute);

export function getPageImageUrl(page: { slugs: string[]; locale?: string }) {
  const segments = [...page.slugs, 'image.png'];
  return { segments, url: getImageUrl(segments, page.locale) };
}

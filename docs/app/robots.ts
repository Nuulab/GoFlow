import type { MetadataRoute } from 'next';
import { siteUrl } from '@/lib/shared';

export const revalidate = false;

const AI_CRAWLERS = [
  'GPTBot',
  'OAI-SearchBot',
  'ChatGPT-User',
  'ClaudeBot',
  'Claude-Web',
  'Anthropic-AI',
  'PerplexityBot',
  'Google-Extended',
  'Applebot-Extended',
  'CCBot',
];

export default function robots(): MetadataRoute.Robots {
  return {
    rules: [
      {
        userAgent: '*',
        allow: ['/', '/docs/', '/llms.txt', '/llms-full.txt', '/llms.mdx/'],
        disallow: ['/api/search'],
      },
      ...AI_CRAWLERS.map((userAgent) => ({
        userAgent,
        allow: ['/', '/docs/', '/llms.txt', '/llms-full.txt', '/llms.mdx/'],
        disallow: ['/api/search'],
      })),
    ],
    sitemap: `${siteUrl}/sitemap.xml`,
    host: siteUrl,
  };
}

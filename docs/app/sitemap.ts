import type { MetadataRoute } from 'next';
import { siteUrl } from '@/lib/shared';
import { source } from '@/lib/source';

export const revalidate = false;

const HIGH_PRIORITY_SLUGS = new Set([
  'guide/getting-started',
  'guide/what-is-goflow',
  'guide/installation',
  'guide/agents',
  'guide/workflows',
  'guide/durable-workflows',
  'guide/gateway',
  'guide/mcp',
  'guide/workflow-kit',
  'guide/factory',
  'guide/factory-modes',
  'guide/factory-playbook',
  'guide/factory-integrations',
  'sdk',
  'api/factory',
  'api/rest',
]);

export default function sitemap(): MetadataRoute.Sitemap {
  const now = new Date();
  const entries: MetadataRoute.Sitemap = [
    {
      url: `${siteUrl}/`,
      lastModified: now,
      changeFrequency: 'weekly',
      priority: 1.0,
    },
    {
      url: `${siteUrl}/docs`,
      lastModified: now,
      changeFrequency: 'weekly',
      priority: 0.95,
    },
  ];

  const seen = new Set<string>(['/', '/docs']);

  for (const page of source.getPages()) {
    if (seen.has(page.url)) continue;
    seen.add(page.url);

    const key = page.slugs.join('/');
    let priority = 0.75;
    let changeFrequency: MetadataRoute.Sitemap[number]['changeFrequency'] = 'weekly';

    if (HIGH_PRIORITY_SLUGS.has(key)) {
      priority = 0.9;
    } else if (key.startsWith('guide/') || key.startsWith('api/')) {
      priority = 0.8;
    } else if (key.startsWith('changelog')) {
      priority = 0.7;
      changeFrequency = 'monthly';
    }

    entries.push({
      url: `${siteUrl}${page.url}`,
      lastModified: now,
      changeFrequency,
      priority,
    });
  }

  entries.push(
    {
      url: `${siteUrl}/llms.txt`,
      lastModified: now,
      changeFrequency: 'weekly',
      priority: 0.65,
    },
    {
      url: `${siteUrl}/llms-full.txt`,
      lastModified: now,
      changeFrequency: 'weekly',
      priority: 0.6,
    },
  );

  return entries;
}

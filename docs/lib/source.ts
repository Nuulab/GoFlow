import { llms, loader } from 'fumadocs-core/source';
import { lucideIconsPlugin } from 'fumadocs-core/source/lucide-icons';
import { metaSchema, pageSchema } from 'fumadocs-core/source/schema';
import { defineDocs } from 'fumadocs-mdx/macro';
import { docsRoute, siteUrl } from './shared';

// `._*` excludes macOS AppleDouble files, which appear on exFAT and network volumes.
const docs = defineDocs({
  dir: 'content/docs',
  docs: {
    files: ['**/*.{mdx,md}', '!**/._*'],
    schema: pageSchema,
    postprocess: { includeProcessedMarkdown: true },
  },
  meta: { files: ['**/*.json', '!**/._*'], schema: metaSchema },
});

export const source = loader({
  baseUrl: docsRoute,
  source: docs.toFumadocsSource(),
  plugins: [lucideIconsPlugin()],
});

export const docsLlms = llms(source, {
  renderPage: async (page) => `# ${page.data.title}

URL: ${siteUrl}${page.url}
Markdown: ${siteUrl}${page.url}.md
${page.data.description ? `Summary: ${page.data.description}\n` : ''}
${await page.data.getText('processed')}`,
});

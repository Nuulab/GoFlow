import type { Folder, Root } from 'fumadocs-core/page-tree';
import { createSearchIndex, type SearchIndex, type SearchPageInput, type StructuredData } from '@/components/search/engine';
import { source } from '@/lib/source';

// Search that answers questions and pasted passages without a language
// model: BM25 over every paragraph, table row, heading and code block, with
// stemming, stop words, synonyms and typo tolerance. The response is
// fumadocs' SortedResult[], so the search dialog reads it unchanged; matched
// words come back wrapped in <mark>. See components/search/engine.ts.
//
//   GET /api/search?query=how+do+I+retry+a+failed+job&limit=40

type Loader = typeof source;
const cache = new WeakMap<Loader, Promise<SearchIndex>>();

function getIndex(loader: Loader): Promise<SearchIndex> {
  let index = cache.get(loader);
  if (!index) {
    index = buildIndex(loader);
    index.catch(() => cache.delete(loader));
    cache.set(loader, index);
  }
  return index;
}

async function buildIndex(loader: Loader): Promise<SearchIndex> {
  const breadcrumbs = collectBreadcrumbs(loader.getPageTree(), [], new Map());
  const pages = await Promise.all(
    loader.getPages().map(async (page): Promise<SearchPageInput> => {
      const data = page.data as typeof page.data & {
        structuredData?: StructuredData | (() => Promise<StructuredData>);
        load?: () => Promise<{ structuredData: StructuredData }>;
        getText?: (type: 'raw' | 'processed') => Promise<string>;
      };
      let structuredData: StructuredData | undefined =
        typeof data.structuredData === 'function' ? await data.structuredData() : data.structuredData;
      if (!structuredData && data.load) structuredData = (await data.load()).structuredData;
      // The source adds code blocks and component props (TypeTable rows) to
      // what structured data has. Raw MDX when the files are on disk,
      // processed Markdown otherwise.
      let text: string | undefined;
      try {
        text = await data.getText?.('raw');
      } catch {
        text = await data.getText?.('processed').catch(() => undefined);
      }
      return {
        url: page.url,
        title: page.data.title ?? page.url,
        description: page.data.description,
        breadcrumbs: breadcrumbs.get(page.url),
        structuredData: structuredData ?? { headings: [], contents: [] },
        source: text,
      };
    }),
  );
  return createSearchIndex(pages);
}

/** Folder and separator names above each page, like fumadocs' own search. */
function collectBreadcrumbs(folder: Root | Folder, parents: string[], out: Map<string, string[]>): Map<string, string[]> {
  const path = typeof folder.name === 'string' && folder.name ? [...parents, folder.name] : parents;
  if (folder.type === 'folder' && folder.index && !out.has(folder.index.url)) out.set(folder.index.url, path);
  let current = path;
  for (const node of folder.children) {
    if (node.type === 'separator') current = typeof node.name === 'string' && node.name ? [...path, node.name] : path;
    else if (node.type === 'folder') collectBreadcrumbs(node, current, out);
    else if (node.type === 'page' && !out.has(node.url)) out.set(node.url, current);
  }
  return out;
}

export async function GET(request: Request) {
  const params = new URL(request.url).searchParams;
  const query = params.get('query')?.trim().slice(0, 4000);
  if (!query) return Response.json([]);
  const limit = Number(params.get('limit'));
  const index = await getIndex(source);
  return Response.json(index.search(query, Number.isInteger(limit) && limit > 0 ? { limit } : {}));
}

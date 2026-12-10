import { appDescription, appName, githubUrl, siteUrl } from '@/lib/shared';
import { docsLlms } from '@/lib/source';
import { GOFLOW_VERSION } from '@/lib/version';

export const revalidate = false;

export async function GET() {
  const base = (await docsLlms.serve('/llms-full.txt'))!;
  const body = await base.text();
  const header = [
    `# ${appName} — Complete Documentation (v${GOFLOW_VERSION})`,
    '',
    `> ${appDescription}`,
    '',
    `Source: ${siteUrl}/docs`,
    `Index: ${siteUrl}/llms.txt`,
    `Repository: ${githubUrl}`,
    '',
    '---',
    '',
  ].join('\n');

  return new Response(header + body, {
    headers: {
      'Content-Type': 'text/plain; charset=utf-8',
      'Cache-Control': 'public, max-age=3600, s-maxage=86400, stale-while-revalidate=86400',
    },
  });
}

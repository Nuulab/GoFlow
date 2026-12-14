// Exercise the production build so the test includes Next's hydration scripts.
import assert from 'node:assert/strict';
import { once } from 'node:events';
import { createServer } from 'node:http';
import next from 'next';

// Keep the test client independent of Next's server-side fetch wrapper.
const request = globalThis.fetch;
const hostname = '127.0.0.1';
const server = createServer().listen(0, hostname);
await once(server, 'listening');
const { port } = server.address();
const base = `http://${hostname}:${port}`;
const app = next({ dev: false, hostname, port });

async function get(path, headers) {
  const response = await request(base + path, { signal: AbortSignal.timeout(30000), headers });
  assert.equal(response.status, 200, path);
  return response;
}

async function checkPage(path) {
  const response = await get(path, { 'x-nonce': 'untrusted' });
  assert.match(response.headers.get('cache-control') ?? '', /no-store/, path);
  const policy = response.headers.get('content-security-policy') ?? '';
  const scripts = policy.split('; ').find((rule) => rule.startsWith('script-src '));
  assert.ok(scripts, `Missing script policy on ${path}`);
  assert.doesNotMatch(scripts, /unsafe-inline|unsafe-eval/);
  assert.match(policy, /frame-ancestors 'none'/);
  const nonce = scripts.match(/'nonce-([^']+)'/)?.[1];
  assert.ok(nonce && nonce !== 'untrusted', `Missing server nonce on ${path}`);
  const html = await response.text();
  const tags = [...html.matchAll(/<script\b[^>]*>/gi)];
  assert.ok(tags.length, `Missing scripts on ${path}`);
  for (const [tag] of tags) {
    if (!tag.includes(' src=')) {
      assert.ok(tag.includes(`nonce="${nonce}"`), `Blocked script on ${path}: ${tag}`);
    }
  }
  return nonce;
}

try {
  await app.prepare();
  server.on('request', app.getRequestHandler());
  const sitemap = await (await get('/sitemap.xml')).text();
  const paths = [...sitemap.matchAll(/<loc>([^<]+)<\/loc>/g)]
    .map(([, url]) => new URL(url).pathname)
    .filter((path) => path === '/' || path.startsWith('/docs'));
  assert.ok(paths.includes('/') && paths.includes('/docs/guide/workflow-kit'));
  const nonces = new Set([await checkPage('/')]);
  for (const path of paths) {
    const nonce = await checkPage(path);
    assert.ok(!nonces.has(nonce), `Reused nonce on ${path}`);
    nonces.add(nonce);
  }
  const raw = await get('/docs/guide/workflow-kit', { accept: 'text/markdown' });
  assert.match(raw.headers.get('content-type'), /text\/markdown/);
  await raw.text();
  console.log(`CSP and script nonces passed on ${paths.length} pages. Markdown negotiation passed.`);
} finally {
  server.close();
  await app.close();
}

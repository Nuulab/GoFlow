import { createMDX } from 'fumadocs-mdx/next';

const withMDX = createMDX();

// Turbopack's on-disk cache breaks on exFAT and network volumes: macOS writes
// `._*` AppleDouble files next to the cache files, and Turbopack then fails to
// open its database ("invalid digit found in string") or serves stale module
// graphs. Keep the cache where the disk is local (Vercel, CI) and turn it off
// for local runs; set NEXT_TURBOPACK_CACHE=1 to opt back in.
const persistentCache = Boolean(process.env.VERCEL || process.env.CI || process.env.NEXT_TURBOPACK_CACHE === '1');

/** @type {import('next').NextConfig} */
const config = {
  reactStrictMode: true,
  experimental: {
    turbopackFileSystemCacheForDev: persistentCache,
    turbopackFileSystemCacheForBuild: persistentCache,
  },
  async rewrites() {
    return [
      { source: '/.well-known/llms.txt', destination: '/llms.txt' },
      { source: '/docs/:path*.md', destination: '/llms.mdx/docs/:path*.md' },
      { source: '/docs/:path*.txt', destination: '/llms.mdx/docs/:path*.txt' },
    ];
  },
  async headers() {
    return [
      {
        source: '/(|docs.*)',
        headers: [
          {
            key: 'Link',
            value: '<https://www.goflowai.dev/llms.txt>; rel="llms-txt", <https://www.goflowai.dev/sitemap.xml>; rel="sitemap"',
          },
        ],
      },
    ];
  },
};

export default withMDX(config);

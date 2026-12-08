import Image from 'next/image';
import Link from 'next/link';
import type { BaseLayoutProps } from 'fumadocs-ui/layouts/shared';
import { appName, githubUrl } from './shared';
import { GOFLOW_VERSION, GOFLOW_VERSION_RELEASED } from './version';

export function Logo() {
  return (
    <span className="flex items-center gap-2">
      <Image src="/gopher-pixel-64.png" alt="" width={64} height={64} className="h-7 w-auto [image-rendering:pixelated]" unoptimized priority />
      <span className="text-[15px] font-semibold tracking-tight">{appName}</span>
    </span>
  );
}

/** The release these docs describe, linking to the changelog. */
export function VersionBadge() {
  return (
    <Link
      href="/docs/changelog"
      title={GOFLOW_VERSION_RELEASED ? `GoFlow v${GOFLOW_VERSION}: changelog` : `GoFlow v${GOFLOW_VERSION} (unreleased): changelog`}
      className="inline-flex items-center gap-1.5 rounded-full border bg-fd-card/60 px-2.5 py-0.5 font-mono text-xs text-fd-muted-foreground transition hover:bg-fd-accent hover:text-fd-accent-foreground"
    >
      v{GOFLOW_VERSION}
      {!GOFLOW_VERSION_RELEASED && <span className="font-sans text-[10px] tracking-wide uppercase opacity-80">next</span>}
    </Link>
  );
}

export function baseOptions(): BaseLayoutProps {
  return {
    nav: { title: <Logo /> },
    githubUrl,
    links: [
      { text: 'Docs', url: '/docs', active: 'nested-url', on: 'nav' },
      { text: 'Playground', url: '/docs/playground', active: 'nested-url', on: 'nav' },
      { text: 'SDK', url: '/docs/sdk', active: 'nested-url', on: 'nav' },
      { text: 'Changelog', url: '/docs/changelog', active: 'nested-url', on: 'menu' },
      { type: 'custom', on: 'nav', children: <VersionBadge /> },
      { text: 'Nuulab', url: 'https://nuulab.com', external: true, on: 'menu' },
    ],
  };
}

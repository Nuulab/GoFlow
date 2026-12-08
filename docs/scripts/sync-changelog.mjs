#!/usr/bin/env node
// Copies the repository's CHANGELOG.md into generated/CHANGELOG.md for the
// docs' Changelog page (<include>), because Turbopack won't read files
// outside the docs folder. It drops the file's own title and intro (the page
// has its own) and turns GitHub links to docs pages into site links.
// Runs before `next dev` and `next build`.
import { mkdirSync, readFileSync, writeFileSync, existsSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const src = join(root, '..', 'CHANGELOG.md');
const out = join(root, 'generated', 'CHANGELOG.md');

if (!existsSync(src)) {
  console.error(`sync-changelog: ${src} not found`);
  process.exit(1);
}
let text = readFileSync(src, 'utf8');
const first = text.search(/^## /m);
if (first > 0) text = text.slice(first);
text = text.replace(
  /https:\/\/github\.com\/nuulab\/goflow\/blob\/main\/docs\/content\/docs\/([\w/-]+?)(?:\/index)?\.mdx/g,
  '/docs/$1',
);
// Links to the public docs site become site-relative on the site itself.
text = text.replace(/https:\/\/(?:www\.)?goflowai\.dev(\/docs[\w/#-]*)/g, '$1');
// Keep a Changelog headings are reference links ("## [0.2.0] - 2026-…").
// The docs wrap every heading in an anchor, and a link inside it would nest
// <a> in <a>, so drop the link from the heading and put it on its own line.
const refs = new Map();
text = text.replace(/^\[([^\]]+)\]:\s*(\S+)\s*$/gm, (_, label, url) => {
  refs.set(label, url);
  return '';
});
text = text.replace(/^## \[([^\]]+)\](.*)$/gm, (_, label, rest) => {
  const url = refs.get(label);
  const heading = `## ${label}${rest}`;
  if (!url) return heading;
  const what = url.includes('/compare/') ? 'Compare changes' : 'Release';
  return `${heading}\n\n[${what}](${url})`;
});
text = text.replace(/\n{3,}/g, '\n\n').trimEnd() + '\n';
mkdirSync(dirname(out), { recursive: true });
const next = text;
if (!existsSync(out) || readFileSync(out, 'utf8') !== next) writeFileSync(out, next);
console.log(`sync-changelog: ${out}`);

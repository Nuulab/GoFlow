#!/usr/bin/env node
// Validates docs content: MDX compiles, only registered components are used,
// frontmatter is valid YAML with title + description, and internal /docs links resolve.
// Usage: node scripts/check-mdx.mjs [files...]   (defaults to all of content/docs)
import { compile } from '@mdx-js/mdx';
import remarkGfm from 'remark-gfm';
import { rehypeCode } from 'fumadocs-core/mdx-plugins';
import { readFileSync, readdirSync, statSync, existsSync } from 'node:fs';
import { join, relative, resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

// fumadocs parses frontmatter with the `yaml` package (a dependency of
// fumadocs-mdx); use the same parser so a page that would 500 fails here.
const { parse: parseYaml } = await import('yaml').catch(() => ({ parse: null }));
// Page and folder icons are resolved by lucideIconsPlugin against this map;
// an unknown name only logs a warning at runtime, so catch it here.
const { icons: lucideIcons } = await import('lucide-react').catch(() => ({ icons: null }));
const badIcon = (name) => lucideIcons && name && !lucideIcons[name];

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const contentDir = join(root, 'content/docs');

// Keep in sync with components/mdx.tsx
const allowed = new Set([
  'Callout', 'Cards', 'Card', 'Tabs', 'Tab', 'Steps', 'Step', 'Accordions', 'Accordion',
  'Files', 'Folder', 'File', 'TypeTable', 'ImageZoom', 'Mermaid', 'Badge', 'FeatureGrid', 'Feature',
  'ApiPlayground', 'ApiExplorer', 'ChatPlayground', 'AgentBuilder', 'WorkflowBuilder',
  'GatewaySimulator', 'SdkPlayground', 'CronPlayground', 'PlaygroundGrid', 'WorkflowKitPlayground',
  'FactoryConfigurator', 'PlaybookProgress', 'PlaybookStage', 'StageField', 'StagePackages',
]);

function walk(dir) {
  return readdirSync(dir).flatMap((name) => {
    if (name.startsWith('._')) return [];
    const p = join(dir, name);
    return statSync(p).isDirectory() ? walk(p) : /\.mdx?$/.test(name) ? [p] : [];
  });
}

function routeExists(url) {
  const path = url.replace(/^\/docs\/?/, '').split('#')[0].replace(/\/$/, '');
  const base = join(contentDir, path);
  return ['.mdx', '.md', '/index.mdx', '/index.md'].some((ext) => existsSync(base + ext)) ||
    (path === '' && existsSync(join(contentDir, 'index.mdx')));
}

const files = process.argv.slice(2).length
  ? process.argv.slice(2).map((f) => resolve(f))
  : walk(contentDir);

let failures = 0;
for (const file of files) {
  const rel = relative(root, file);
  const src = readFileSync(file, 'utf8');
  const problems = [];

  const fm = src.match(/^---\n([\s\S]*?)\n---/);
  if (!fm) problems.push('missing frontmatter');
  else {
    if (parseYaml) {
      try {
        parseYaml(fm[1]);
      } catch (e) {
        problems.push(`frontmatter: invalid YAML (${String(e.message).split('\n')[0]}); quote values that contain ": "`);
      }
    }
    const icon = fm[1].match(/^icon:\s*['"]?([\w-]+)/m)?.[1];
    if (badIcon(icon)) problems.push(`frontmatter: unknown lucide icon "${icon}"`);
    if (!/^title:/m.test(fm[1])) problems.push('frontmatter: missing title');
    if (!/^description:/m.test(fm[1])) problems.push('frontmatter: missing description');
  }
  const body = fm ? src.slice(fm[0].length) : src;

  try {
    // rehypeCode highlights code blocks the way the site does, so a block that
    // hangs or breaks the highlighter fails here instead of in `next build`.
    await compile(body, { remarkPlugins: [remarkGfm], rehypePlugins: [rehypeCode], format: file.endsWith('.md') ? 'md' : 'mdx' });
  } catch (e) {
    problems.push(`compile: ${e.message}${e.line ? ` (line ${e.line + (fm ? fm[0].split('\n').length - 1 : 0)})` : ''}`);
  }

  if (file.endsWith('.mdx')) {
    const prose = body.replace(/```[\s\S]*?```/g, '').replace(/`[^`\n]*`/g, '');
    for (const [, name] of prose.matchAll(/<([A-Z][A-Za-z0-9]*)/g)) {
      if (!allowed.has(name)) problems.push(`unknown component <${name}>`);
    }
    if (/^import\s/m.test(prose)) problems.push('remove import statements (components are global)');
  }

  const noCode = body.replace(/```[\s\S]*?```/g, '');
  for (const [, url] of noCode.matchAll(/(?:\]\(|href=["'{]`?)(\/docs[^)"'`\s]*)/g)) {
    if (!routeExists(url)) problems.push(`broken link ${url}`);
  }

  if (problems.length) {
    failures++;
    console.log(`✗ ${rel}\n  - ${[...new Set(problems)].join('\n  - ')}`);
  }
}
// meta.json icons (folders in the sidebar and the section tabs).
function metaFiles(dir) {
  return readdirSync(dir).flatMap((name) => {
    if (name.startsWith('._')) return [];
    const p = join(dir, name);
    return statSync(p).isDirectory() ? metaFiles(p) : name === 'meta.json' ? [p] : [];
  });
}
for (const meta of metaFiles(contentDir)) {
  try {
    const icon = JSON.parse(readFileSync(meta, 'utf8')).icon;
    if (badIcon(icon)) {
      failures++;
      console.log(`✗ ${relative(root, meta)}\n  - unknown lucide icon "${icon}"`);
    }
  } catch (e) {
    failures++;
    console.log(`✗ ${relative(root, meta)}\n  - invalid JSON: ${e.message}`);
  }
}
console.log(failures ? `\n${failures} file(s) with problems` : `✓ ${files.length} file(s) OK`);
process.exit(failures ? 1 : 0);

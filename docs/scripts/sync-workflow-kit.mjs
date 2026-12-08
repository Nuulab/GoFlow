#!/usr/bin/env node
// Copies the Workflow Kit standalone bundle (sdk/workflow-kit/dist/workflow-kit.js)
// to public/workflow-kit/ for the <WorkflowKitPlayground> MDX component.
// A no-op when the SDK hasn't been built (the committed copy is kept).
import { copyFileSync, existsSync, mkdirSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const src = join(root, '..', 'sdk', 'workflow-kit', 'dist', 'workflow-kit.js');
const dest = join(root, 'public', 'workflow-kit', 'workflow-kit.js');
if (!existsSync(src)) {
  console.log('sync-workflow-kit: sdk/workflow-kit/dist not built; keeping public/workflow-kit/workflow-kit.js');
  process.exit(0);
}
mkdirSync(dirname(dest), { recursive: true });
copyFileSync(src, dest);
console.log(`sync-workflow-kit: copied ${src} → ${dest}`);

#!/usr/bin/env node
// macOS writes `._*` AppleDouble files on non-APFS volumes (exFAT, network shares).
// They are binary metadata and break MDX/TS tooling, so remove them before dev/build.
import { readdirSync, rmSync, statSync } from 'node:fs';
import { join, resolve, dirname } from 'node:path';
import { fileURLToPath } from 'node:url';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '..');
const skip = new Set(['node_modules', '.next', '.git']);
let removed = 0;

function walk(dir) {
  for (const name of readdirSync(dir)) {
    const path = join(dir, name);
    if (name.startsWith('._')) {
      rmSync(path, { force: true });
      removed++;
    } else if (!skip.has(name) && statSync(path).isDirectory()) {
      walk(path);
    }
  }
}

walk(root);
if (removed) console.log(`removed ${removed} AppleDouble file(s)`);

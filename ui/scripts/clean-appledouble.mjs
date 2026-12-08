// Deletes macOS AppleDouble files ("._name") under the given directories.
// The repository lives on an exFAT volume, where macOS writes one next to every
// file; they break TypeScript globs and must never be embedded in the Go binary.
import { readdirSync, rmSync, existsSync } from 'node:fs';
import { join } from 'node:path';

export function cleanAppleDouble(dir) {
  if (!existsSync(dir)) return 0;
  let removed = 0;
  for (const entry of readdirSync(dir, { withFileTypes: true })) {
    const full = join(dir, entry.name);
    if (entry.name.startsWith('._')) {
      rmSync(full, { force: true, recursive: true });
      removed++;
    } else if (entry.isDirectory() && entry.name !== 'node_modules' && entry.name !== '.git') {
      removed += cleanAppleDouble(full);
    }
  }
  return removed;
}

if (import.meta.url === `file://${process.argv[1]}`) {
  const dirs = process.argv.slice(2);
  let total = 0;
  for (const d of dirs.length ? dirs : ['.']) total += cleanAppleDouble(d);
  if (total) console.log(`clean-appledouble: removed ${total} AppleDouble file(s)`);
}

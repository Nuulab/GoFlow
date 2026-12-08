// Prints raw and gzip sizes of the built bundles (documented in README).
import { readFileSync, readdirSync } from 'node:fs';
import { gzipSync } from 'node:zlib';
const files = readdirSync('dist').filter((f) => /\.(js|cjs)$/.test(f) && !f.startsWith('._'));
for (const f of files.sort()) {
  const buf = readFileSync(`dist/${f}`);
  console.log(`${f.padEnd(22)} ${(buf.length / 1024).toFixed(1).padStart(7)} KiB  gzip ${(gzipSync(buf).length / 1024).toFixed(1).padStart(6)} KiB`);
}

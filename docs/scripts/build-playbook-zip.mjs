#!/usr/bin/env node
// Packs playbooks/factory into public/downloads/goflow-factory-playbook.zip
// for the docs' download button. Node only, no dependencies: a minimal zip
// writer (stored or deflate entries through zlib, CRC-32, one central
// directory). Platform litter (._* AppleDouble files, .DS_Store) is skipped.
//
//   node scripts/build-playbook-zip.mjs            build the archive
//   node scripts/build-playbook-zip.mjs --list     list the archive's entries
//
// Entries are sorted and dated SOURCE_DATE_EPOCH (or 2026-01-01), so the same
// tree always gives the same bytes.

import { readdirSync, readFileSync, statSync, mkdirSync, writeFileSync, existsSync } from 'node:fs';
import { dirname, join, relative, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import { deflateRawSync, inflateRawSync } from 'node:zlib';

const here = dirname(fileURLToPath(import.meta.url));
const docsDir = join(here, '..');
const srcDir = join(docsDir, '..', 'playbooks', 'factory');
const outFile = join(docsDir, 'public', 'downloads', 'goflow-factory-playbook.zip');
const root = 'goflow-factory-playbook/';

const junk = (name) => name.startsWith('._') || name === '.DS_Store';

/* ───────────── CRC-32 (IEEE 802.3, the zip polynomial) ───────────── */

const crcTable = (() => {
  const t = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    t[n] = c >>> 0;
  }
  return t;
})();

function crc32(buf) {
  let c = 0xffffffff;
  for (let i = 0; i < buf.length; i++) c = crcTable[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}

/* ───────────── zip writer ───────────── */

function dosDateTime(date) {
  const time = (date.getUTCHours() << 11) | (date.getUTCMinutes() << 5) | (date.getUTCSeconds() >> 1);
  const day = ((date.getUTCFullYear() - 1980) << 9) | ((date.getUTCMonth() + 1) << 5) | date.getUTCDate();
  return { time, day };
}

function walk(dir) {
  const out = [];
  for (const e of readdirSync(dir, { withFileTypes: true })) {
    if (junk(e.name)) continue;
    const full = join(dir, e.name);
    if (e.isDirectory()) out.push(...walk(full));
    else if (e.isFile()) out.push(full);
  }
  return out;
}

function buildZip(files, when) {
  const { time, day } = dosDateTime(when);
  const locals = [];
  const centrals = [];
  let offset = 0;
  for (const { name, data, mode } of files) {
    const nameBuf = Buffer.from(name, 'utf8');
    const crc = crc32(data);
    const deflated = deflateRawSync(data, { level: 9 });
    const useDeflate = deflated.length < data.length;
    const body = useDeflate ? deflated : data;
    const method = useDeflate ? 8 : 0;
    if (body.length >= 0xffffffff || data.length >= 0xffffffff || offset >= 0xffffffff) {
      throw new Error(`${name}: zip64 is not supported`);
    }

    const local = Buffer.alloc(30);
    local.writeUInt32LE(0x04034b50, 0); // local file header signature
    local.writeUInt16LE(20, 4); // version needed: 2.0
    local.writeUInt16LE(0x0800, 6); // flags: UTF-8 names
    local.writeUInt16LE(method, 8);
    local.writeUInt16LE(time, 10);
    local.writeUInt16LE(day, 12);
    local.writeUInt32LE(crc, 14);
    local.writeUInt32LE(body.length, 18);
    local.writeUInt32LE(data.length, 22);
    local.writeUInt16LE(nameBuf.length, 26);
    local.writeUInt16LE(0, 28); // extra length
    locals.push(local, nameBuf, body);

    const central = Buffer.alloc(46);
    central.writeUInt32LE(0x02014b50, 0); // central directory signature
    central.writeUInt16LE((3 << 8) | 20, 4); // made by: Unix, 2.0
    central.writeUInt16LE(20, 6);
    central.writeUInt16LE(0x0800, 8);
    central.writeUInt16LE(method, 10);
    central.writeUInt16LE(time, 12);
    central.writeUInt16LE(day, 14);
    central.writeUInt32LE(crc, 16);
    central.writeUInt32LE(body.length, 20);
    central.writeUInt32LE(data.length, 24);
    central.writeUInt16LE(nameBuf.length, 28);
    central.writeUInt16LE(0, 30); // extra
    central.writeUInt16LE(0, 32); // comment
    central.writeUInt16LE(0, 34); // disk
    central.writeUInt16LE(0, 36); // internal attributes
    central.writeUInt32LE(((0o100000 | mode) << 16) >>> 0, 38); // external: regular file + mode
    central.writeUInt32LE(offset, 42);
    centrals.push(central, nameBuf);

    offset += local.length + nameBuf.length + body.length;
  }
  const cd = Buffer.concat(centrals);
  if (files.length > 0xffff) throw new Error('too many entries for a non-zip64 archive');
  const end = Buffer.alloc(22);
  end.writeUInt32LE(0x06054b50, 0); // end of central directory
  end.writeUInt16LE(0, 4);
  end.writeUInt16LE(0, 6);
  end.writeUInt16LE(files.length, 8);
  end.writeUInt16LE(files.length, 10);
  end.writeUInt32LE(cd.length, 12);
  end.writeUInt32LE(offset, 16);
  end.writeUInt16LE(0, 20);
  return Buffer.concat([...locals, cd, end]);
}

/* ───────────── reader (for --list and the self-check) ───────────── */

function readZip(buf) {
  const eocd = buf.lastIndexOf(Buffer.from([0x50, 0x4b, 0x05, 0x06]));
  if (eocd < 0) throw new Error('no end of central directory');
  const count = buf.readUInt16LE(eocd + 10);
  let p = buf.readUInt32LE(eocd + 16);
  const entries = [];
  for (let i = 0; i < count; i++) {
    if (buf.readUInt32LE(p) !== 0x02014b50) throw new Error(`bad central header at ${p}`);
    const method = buf.readUInt16LE(p + 10);
    const crc = buf.readUInt32LE(p + 16);
    const csize = buf.readUInt32LE(p + 20);
    const size = buf.readUInt32LE(p + 24);
    const nlen = buf.readUInt16LE(p + 28);
    const xlen = buf.readUInt16LE(p + 30);
    const clen = buf.readUInt16LE(p + 32);
    const off = buf.readUInt32LE(p + 42);
    const name = buf.toString('utf8', p + 46, p + 46 + nlen);
    const lnlen = buf.readUInt16LE(off + 26);
    const lxlen = buf.readUInt16LE(off + 28);
    const start = off + 30 + lnlen + lxlen;
    const raw = buf.subarray(start, start + csize);
    const data = method === 8 ? inflateRawSync(raw) : raw;
    if (data.length !== size || crc32(data) !== crc) throw new Error(`${name}: CRC or size mismatch`);
    entries.push({ name, size, csize, method });
    p += 46 + nlen + xlen + clen;
  }
  return entries;
}

/* ───────────── main ───────────── */

if (process.argv.includes('--list')) {
  for (const e of readZip(readFileSync(outFile))) {
    console.log(`${String(e.size).padStart(8)}  ${e.method === 8 ? 'deflate' : 'stored '}  ${e.name}`);
  }
  process.exit(0);
}

if (!existsSync(srcDir)) {
  console.error(`build-playbook-zip: ${srcDir} not found`);
  process.exit(1);
}

const epoch = Number(process.env.SOURCE_DATE_EPOCH);
const when = Number.isFinite(epoch) && epoch > 315532800 ? new Date(epoch * 1000) : new Date(Date.UTC(2026, 0, 1));

const files = walk(srcDir)
  .map((full) => {
    const rel = relative(srcDir, full).split(sep).join('/');
    const mode = statSync(full).mode & 0o111 ? 0o755 : 0o644;
    return { name: root + rel, data: readFileSync(full), mode };
  })
  .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));

const zip = buildZip(files, when);
const entries = readZip(zip); // self-check: every entry inflates to its CRC
mkdirSync(dirname(outFile), { recursive: true });
writeFileSync(outFile, zip);

const total = files.reduce((n, f) => n + f.data.length, 0);
console.log(
  `build-playbook-zip: ${entries.length} files, ${(total / 1024).toFixed(1)} KiB → ${(zip.length / 1024).toFixed(1)} KiB at ${relative(docsDir, outFile)}`,
);

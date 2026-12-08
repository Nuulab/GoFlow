#!/usr/bin/env node
/**
 * Renders the 2D pixel gopher from the same voxel model the 3D hero uses
 * (docs/components/three/gopher-model.ts). No dependencies: Node ≥ 23 strips
 * the TypeScript types itself, and PNGs are encoded with node:zlib.
 *
 *   node .github/assets/src/render-gopher.mjs
 *
 * Writes:
 *   docs/public/gopher-run.png        8-frame run sprite sheet, 1 px per voxel (CSS steps())
 *   docs/public/gopher-pixel.png      one frame at 8×, for previews
 *   docs/public/gopher-pixel-64.png   small square icon
 *   .github/assets/gopher-run.svg     animated pixel gopher for the README
 */
import { writeFileSync } from 'node:fs';
import { deflateSync } from 'node:zlib';
import { dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';
import { buildGopher, GOPHER_PALETTE } from '../../../docs/components/three/gopher-model.ts';

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
const FRAMES = 8;
const OUTLINE = '#1a1d45';

const model = buildGopher(1.5);

// Per part: front-most voxel per (x, y) column, in model coordinates.
const columns = model.parts.map((p) => {
  const map = new Map();
  for (const v of p.voxels) {
    const ax = v.x + p.pivot[0];
    const ay = v.y + p.pivot[1];
    const az = v.z + p.pivot[2];
    const k = `${ax},${ay}`;
    const cur = map.get(k);
    if (!cur || az > cur.z) map.set(k, { z: az, color: v.color });
  }
  return { part: p, map };
});

/** The sprite's run cycle: limbs swing in the picture plane, like the mascot art. */
function pose2d(phase) {
  const s = Math.sin(phase);
  return {
    bob: Math.round(Math.abs(Math.sin(phase)) * 1.6),
    angle: {
      body: 0,
      eyes: 0,
      pupils: 0,
      earL: Math.sin(phase - 1.1) * 0.3,
      earR: -Math.sin(phase - 1.4) * 0.3,
      armL: -0.3 - s * 0.45,
      armR: 0.3 - s * 0.45,
      legL: -0.12 + s * 0.6,
      legR: 0.12 + s * 0.6,
    },
  };
}

function rasterFrame(phase, bounds) {
  const { bob, angle } = pose2d(phase);
  const { x0, y0, w, h } = bounds;
  const px = new Array(w * h).fill(null);
  for (let j = 0; j < h; j++) {
    for (let i = 0; i < w; i++) {
      const wx = x0 + i + 0.5;
      const wy = y0 - j;
      let best = null;
      for (const { part, map } of columns) {
        const a = -(angle[part.name] ?? 0);
        const dx = wx - part.pivot[0];
        const dy = wy - bob - part.pivot[1];
        const lx = part.pivot[0] + dx * Math.cos(a) - dy * Math.sin(a);
        const ly = part.pivot[1] + dx * Math.sin(a) + dy * Math.cos(a);
        const hit = map.get(`${Math.round(lx - 0.5) + 0.5},${Math.round(ly)}`);
        if (hit && (!best || hit.z > best.z)) best = hit;
      }
      if (best) px[j * w + i] = best.color;
    }
  }
  // 1 px outline around the silhouette.
  const out = px.slice();
  for (let j = 0; j < h; j++) {
    for (let i = 0; i < w; i++) {
      if (px[j * w + i]) continue;
      const n = [
        [1, 0],
        [-1, 0],
        [0, 1],
        [0, -1],
      ].some(([a, b]) => {
        const x = i + a;
        const y = j + b;
        return x >= 0 && y >= 0 && x < w && y < h && px[y * w + x];
      });
      if (n) out[j * w + i] = OUTLINE;
    }
  }
  return out;
}

// Frame bounds: rest-pose bounds plus room for swinging limbs, bob and outline.
const pad = 4;
const bounds = {
  x0: Math.floor(model.min[0]) - pad,
  y0: Math.ceil(model.max[1]) + pad,
  w: Math.ceil(model.max[0] - model.min[0]) + pad * 2,
  h: Math.ceil(model.max[1] - model.min[1]) + pad * 2,
};
let frames = Array.from({ length: FRAMES }, (_, f) => rasterFrame((f / FRAMES) * Math.PI * 2, bounds));

// Trim empty borders shared by all frames.
const { w, h } = bounds;
let minX = w, minY = h, maxX = 0, maxY = 0;
for (const fr of frames) {
  for (let j = 0; j < h; j++) {
    for (let i = 0; i < w; i++) {
      if (fr[j * w + i]) {
        minX = Math.min(minX, i);
        maxX = Math.max(maxX, i);
        minY = Math.min(minY, j);
        maxY = Math.max(maxY, j);
      }
    }
  }
}
const FW = maxX - minX + 1;
const FH = maxY - minY + 1;
frames = frames.map((fr) => {
  const o = [];
  for (let j = minY; j <= maxY; j++) for (let i = minX; i <= maxX; i++) o.push(fr[j * w + i]);
  return o;
});

/* ───────────────────────── PNG ───────────────────────── */

const crcTable = Array.from({ length: 256 }, (_, n) => {
  let c = n;
  for (let k = 0; k < 8; k++) c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
  return c >>> 0;
});
function crc32(buf) {
  let c = 0xffffffff;
  for (const b of buf) c = crcTable[(c ^ b) & 0xff] ^ (c >>> 8);
  return (c ^ 0xffffffff) >>> 0;
}
function chunk(type, data) {
  const len = Buffer.alloc(4);
  len.writeUInt32BE(data.length);
  const td = Buffer.concat([Buffer.from(type), data]);
  const crc = Buffer.alloc(4);
  crc.writeUInt32BE(crc32(td));
  return Buffer.concat([len, td, crc]);
}
function png(width, height, rgbaAt) {
  const raw = Buffer.alloc((width * 4 + 1) * height);
  for (let y = 0; y < height; y++) {
    raw[y * (width * 4 + 1)] = 0;
    for (let x = 0; x < width; x++) {
      const [r, g, b, a] = rgbaAt(x, y);
      const o = y * (width * 4 + 1) + 1 + x * 4;
      raw[o] = r;
      raw[o + 1] = g;
      raw[o + 2] = b;
      raw[o + 3] = a;
    }
  }
  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8;
  ihdr[9] = 6;
  return Buffer.concat([
    Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
    chunk('IHDR', ihdr),
    chunk('IDAT', deflateSync(raw, { level: 9 })),
    chunk('IEND', Buffer.alloc(0)),
  ]);
}
const rgba = (hex) => (hex ? [parseInt(hex.slice(1, 3), 16), parseInt(hex.slice(3, 5), 16), parseInt(hex.slice(5, 7), 16), 255] : [0, 0, 0, 0]);

// Sprite sheet, 1 px per voxel.
writeFileSync(
  resolve(root, 'docs/public/gopher-run.png'),
  png(FW * FRAMES, FH, (x, y) => rgba(frames[Math.floor(x / FW)][y * FW + (x % FW)])),
);

// One still frame at 8×.
const STILL = 1;
const S8 = 8;
writeFileSync(
  resolve(root, 'docs/public/gopher-pixel.png'),
  png(FW * S8, FH * S8, (x, y) => rgba(frames[STILL][Math.floor(y / S8) * FW + Math.floor(x / S8)])),
);

// Square 64 px icon: scale the still frame by an integer to fit, centred.
{
  const scale = Math.max(1, Math.floor(64 / Math.max(FW, FH)));
  const ox = Math.floor((64 - FW * scale) / 2);
  const oy = Math.floor((64 - FH * scale) / 2);
  writeFileSync(
    resolve(root, 'docs/public/gopher-pixel-64.png'),
    png(64, 64, (x, y) => {
      const fx = Math.floor((x - ox) / scale);
      const fy = Math.floor((y - oy) / scale);
      if (fx < 0 || fy < 0 || fx >= FW || fy >= FH) return [0, 0, 0, 0];
      return rgba(frames[STILL][fy * FW + fx]);
    }),
  );
}

/* ───────────────────────── animated SVG ───────────────────────── */

function framePaths(fr) {
  // One path per colour, made of horizontal runs.
  const byColor = new Map();
  for (let y = 0; y < FH; y++) {
    let x = 0;
    while (x < FW) {
      const c = fr[y * FW + x];
      if (!c) {
        x++;
        continue;
      }
      let e = x;
      while (e + 1 < FW && fr[y * FW + e + 1] === c) e++;
      const d = byColor.get(c) ?? [];
      d.push(`M${x} ${y}h${e - x + 1}v1h-${e - x + 1}z`);
      byColor.set(c, d);
      x = e + 1;
    }
  }
  return [...byColor].map(([c, d]) => `<path fill="${c}" d="${d.join('')}"/>`).join('');
}
const DUR = 0.64;
const svg = `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 ${FW} ${FH + 3}" width="${FW * 6}" height="${(FH + 3) * 6}" shape-rendering="crispEdges">
<title>The GoFlow pixel gopher, running</title>
<style>
.f{visibility:hidden;animation:run ${DUR}s steps(1,end) infinite}
${frames.map((_, i) => `.f${i}{animation-delay:-${((FRAMES - i) * DUR) / FRAMES}s}`).join('')}
@keyframes run{0%{visibility:visible}${(100 / FRAMES).toFixed(3)}%{visibility:hidden}100%{visibility:hidden}}
@media (prefers-reduced-motion:reduce){.f{animation:none}.f${STILL}{visibility:visible}}
</style>
<ellipse cx="${FW / 2}" cy="${FH + 1}" rx="${FW * 0.32}" ry="1.2" fill="${GOPHER_PALETTE.bottom}" opacity=".28"/>
${frames.map((fr, i) => `<g class="f f${i}">${framePaths(fr)}</g>`).join('\n')}
</svg>
`;
writeFileSync(resolve(root, '.github/assets/gopher-run.svg'), svg);

console.log(`frame ${FW}×${FH}, ${FRAMES} frames; svg ${(svg.length / 1024).toFixed(1)} KB`);

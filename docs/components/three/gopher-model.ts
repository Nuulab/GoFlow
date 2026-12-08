/**
 * The GoFlow pixel gopher as voxel data, derived from the mascot art
 * (public/gopher.png): a blue-to-violet bean with big eyes, a peach muzzle,
 * two teeth and circuit-like streaks.
 *
 * Pure data, no three.js: the 3D hero voxelises it into cubes, and
 * .github/assets/src/render-gopher.mjs projects it into the 2D sprite sheet,
 * so the 3D and 2D gophers are the same character.
 *
 * Units are voxels. x points right, y up, z toward the viewer (the face).
 * x uses half-integer centres so the body is symmetric and has an even width.
 */

export type PartName = 'body' | 'eyes' | 'pupils' | 'earL' | 'earR' | 'armL' | 'armR' | 'legL' | 'legR';

export interface Voxel {
  /** Position relative to the part's pivot. */
  x: number;
  y: number;
  z: number;
  color: string;
}

export interface Part {
  name: PartName;
  /** Pivot in model space; animation rotates the part around it. */
  pivot: [number, number, number];
  voxels: Voxel[];
}

export interface GopherModel {
  parts: Part[];
  /** Model-space bounds of the rest pose. */
  min: [number, number, number];
  max: [number, number, number];
}

export const GOPHER_PALETTE = {
  top: '#7fdcfb',
  upper: '#4fb6f0',
  mid: '#3f8fe6',
  low: '#5470dc',
  bottom: '#6c55d4',
  streak: '#bdf3ff',
  streakViolet: '#a58bfa',
  spark: '#f2fdff',
  limb: '#5368d8',
  limbDark: '#4a4cc2',
  eye: '#f6f9ff',
  eyeShade: '#d3e0f4',
  pupil: '#141a33',
  glint: '#ffffff',
  muzzle: '#f4caa6',
  muzzleShade: '#dba584',
  nose: '#232742',
  tooth: '#ffffff',
  toothShade: '#e3e7f0',
  earInner: '#3c55b4',
} as const;

const P = GOPHER_PALETTE;

/* ───────────────────────── colour helpers ───────────────────────── */

function hexToRgb(hex: string): [number, number, number] {
  const n = parseInt(hex.slice(1), 16);
  return [(n >> 16) & 255, (n >> 8) & 255, n & 255];
}
function rgbToHex([r, g, b]: [number, number, number]) {
  return '#' + [r, g, b].map((v) => Math.round(Math.max(0, Math.min(255, v))).toString(16).padStart(2, '0')).join('');
}
function mix(a: string, b: string, t: number) {
  const A = hexToRgb(a);
  const B = hexToRgb(b);
  return rgbToHex([A[0] + (B[0] - A[0]) * t, A[1] + (B[1] - A[1]) * t, A[2] + (B[2] - A[2]) * t]);
}
function ramp(stops: string[], t: number) {
  const c = Math.max(0, Math.min(1, t)) * (stops.length - 1);
  const i = Math.min(stops.length - 2, Math.floor(c));
  return mix(stops[i]!, stops[i + 1]!, c - i);
}

/** Deterministic hash in [0, 1) so the texture is identical on every build. */
function hash(x: number, y: number, z: number) {
  const s = Math.sin(x * 127.1 + y * 311.7 + z * 74.7) * 43758.5453;
  return s - Math.floor(s);
}

/* ───────────────────────── shapes ───────────────────────── */

type Occ = Map<string, string>;
const key = (x: number, y: number, z: number) => `${x},${y},${z}`;

/** Visit voxel centres inside an ellipsoid (x on half-integers, y and z on integers). */
function ellipsoid(
  cx: number,
  cy: number,
  cz: number,
  rx: number,
  ry: number,
  rz: number,
  visit: (x: number, y: number, z: number, nx: number, ny: number, nz: number) => void,
) {
  for (let x = Math.floor(cx - rx) - 0.5; x <= cx + rx + 0.5; x += 1) {
    for (let y = Math.floor(cy - ry); y <= Math.ceil(cy + ry); y++) {
      for (let z = Math.floor(cz - rz); z <= Math.ceil(cz + rz); z++) {
        const nx = (x - cx) / rx;
        const ny = (y - cy) / ry;
        const nz = (z - cz) / rz;
        if (nx * nx + ny * ny + nz * nz <= 1) visit(x, y, z, nx, ny, nz);
      }
    }
  }
}

/** Voxels inside a capsule from a to b. */
function capsule(a: [number, number, number], b: [number, number, number], r: number, visit: (x: number, y: number, z: number, t: number) => void) {
  const [ax, ay, az] = a;
  const [bx, by, bz] = b;
  const dx = bx - ax;
  const dy = by - ay;
  const dz = bz - az;
  const len2 = dx * dx + dy * dy + dz * dz;
  const lo = [Math.min(ax, bx) - r, Math.min(ay, by) - r, Math.min(az, bz) - r];
  const hi = [Math.max(ax, bx) + r, Math.max(ay, by) + r, Math.max(az, bz) + r];
  for (let x = Math.floor(lo[0]!) - 0.5; x <= hi[0]! + 0.5; x += 1) {
    for (let y = Math.floor(lo[1]!); y <= Math.ceil(hi[1]!); y++) {
      for (let z = Math.floor(lo[2]!); z <= Math.ceil(hi[2]!); z++) {
        const t = Math.max(0, Math.min(1, ((x - ax) * dx + (y - ay) * dy + (z - az) * dz) / len2));
        const px = ax + dx * t - x;
        const py = ay + dy * t - y;
        const pz = az + dz * t - z;
        if (px * px + py * py + pz * pz <= r * r) visit(x, y, z, t);
      }
    }
  }
}

/** Keep only voxels within `depth` steps of the outside, so hidden interior cubes aren't drawn. */
function shell(occ: Occ, depth = 2): Occ {
  const out: Occ = new Map();
  for (const [k, color] of occ) {
    const [x, y, z] = k.split(',').map(Number) as [number, number, number];
    let exposed = false;
    for (let d = 1; d <= depth && !exposed; d++) {
      for (const [ox, oy, oz] of [
        [d, 0, 0],
        [-d, 0, 0],
        [0, d, 0],
        [0, -d, 0],
        [0, 0, d],
        [0, 0, -d],
      ]) {
        if (!occ.has(key(x + ox!, y + oy!, z + oz!))) {
          exposed = true;
          break;
        }
      }
    }
    if (exposed) out.set(k, color);
  }
  return out;
}

function toPart(name: PartName, pivot: [number, number, number], occ: Occ): Part {
  const voxels: Voxel[] = [];
  for (const [k, color] of occ) {
    const [x, y, z] = k.split(',').map(Number) as [number, number, number];
    voxels.push({ x: x - pivot[0], y: y - pivot[1], z: z - pivot[2], color });
  }
  return { name, pivot, voxels };
}

/* ───────────────────────── the gopher ───────────────────────── */

/** Build the gopher. `s` scales the whole character (1.5 ≈ 30 voxels tall). */
export function buildGopher(s = 1.5): GopherModel {
  // Body: a bean, a little wider at the hips, coloured cyan → blue → violet.
  const bodyC: [number, number, number] = [0, 11.8 * s, 0];
  const bodyR: [number, number, number] = [6.6 * s, 8.4 * s, 5.6 * s];
  const body: Occ = new Map();
  ellipsoid(bodyC[0], bodyC[1], bodyC[2], bodyR[0] * 1.08, bodyR[1], bodyR[2], (x, y, z, nx, ny, nz) => {
    // Taper the top so the head reads rounder than the hips.
    const taper = 1 - Math.max(0, ny) * 0.1;
    if (Math.abs(nx) > taper * 0.97 && ny > 0.2) return;
    const t = 1 - (ny + 1) / 2; // 0 at the top, 1 at the bottom
    let color = ramp([P.top, P.upper, P.mid, P.low, P.bottom], t * 0.95 + (nz < -0.3 ? 0.08 : 0));
    // Circuit streaks: diagonal swirls like the mascot's line work.
    const wave = Math.sin(x * 0.62 + y * 0.5 + Math.sin(z * 0.6) * 1.4);
    if (wave > 0.965) color = t > 0.55 ? P.streakViolet : P.streak;
    else if (hash(x, y, z) > 0.988) color = P.spark;
    body.set(key(x, y, z), color);
    void nz;
  });

  // Muzzle, nose and teeth sit on the front of the body.
  const muzzleC: [number, number, number] = [0, 12.4 * s, 4.7 * s];
  ellipsoid(muzzleC[0], muzzleC[1], muzzleC[2], 2.5 * s, 1.75 * s, 1.5 * s, (x, y, z, _nx, ny) => {
    body.set(key(x, y, z), ny < -0.35 ? P.muzzleShade : P.muzzle);
  });
  const muzzleFront = Math.round(muzzleC[2] + 1.5 * s);
  const noseY = Math.round(muzzleC[1] + 1.75 * s * 0.55);
  // A small 2×2 nose that sticks out of the top of the muzzle.
  for (const x of [-0.5, 0.5]) {
    for (const dy of [0, 1]) {
      body.set(key(x, noseY + dy, muzzleFront), P.nose);
      body.set(key(x, noseY + dy, muzzleFront + 1), P.nose);
    }
  }
  const toothTop = Math.round(muzzleC[1] - 1.75 * s) + 1;
  // Two front teeth, split by a shaded column.
  for (const x of [-1.5, -0.5, 0.5, 1.5]) {
    for (let dy = 0; dy < Math.max(2, Math.round(1.8 * s)); dy++) {
      body.set(key(x, toothTop - dy, muzzleFront - 1), x === 0.5 || dy === 0 ? P.toothShade : P.tooth);
    }
  }

  // Eyes: big protruding spheres, their own part so they can blink.
  const eyeR = 2.85 * s;
  const eyeY = 16.3 * s;
  const eyeZ = 4.6 * s;
  const eyeX = 3.15 * s;
  const eyes: Occ = new Map();
  for (const sx of [-1, 1]) {
    ellipsoid(sx * eyeX, eyeY, eyeZ, eyeR, eyeR * 1.04, eyeR * 0.9, (x, y, z, nx, ny) => {
      eyes.set(key(x, y, z), ny < -0.55 || nx * sx > 0.75 ? P.eyeShade : P.eye);
      body.delete(key(x, y, z));
    });
  }

  // Pupils: dark 2×2 (3×3 when big) blocks on the front of each eye, looking a little up and to the right.
  const pupils: Occ = new Map();
  const pupilSize = s >= 1.2 ? 3 : 2;
  const eyeFront = Math.round(eyeZ + eyeR * 0.9);
  for (const sx of [-1, 1]) {
    const px0 = Math.round(sx * eyeX + 0.6) - 0.5;
    const py0 = Math.round(eyeY + 0.4);
    for (let i = 0; i < pupilSize; i++) {
      for (let j = 0; j < pupilSize; j++) {
        const x = px0 + i - (pupilSize === 3 ? 1 : 0);
        const y = py0 - j + (pupilSize === 3 ? 1 : 0);
        const glint = i === 0 && j === 0;
        pupils.set(key(x, y, eyeFront + 1), glint ? P.glint : P.pupil);
      }
    }
  }

  // Ears.
  const ear = (sx: number) => {
    const occ: Occ = new Map();
    const c: [number, number, number] = [sx * 5.4 * s, 19.4 * s, -0.4 * s];
    ellipsoid(c[0], c[1], c[2], 1.9 * s, 1.9 * s, 1.2 * s, (x, y, z, nx, ny, nz) => {
      occ.set(key(x, y, z), nz > 0.2 && Math.hypot(nx, ny) < 0.6 ? P.earInner : P.upper);
    });
    return { occ, pivot: [c[0] - sx * 0.8 * s, c[1] - 1.2 * s, c[2]] as [number, number, number] };
  };

  // Arms: stubby capsules hanging from the shoulders.
  const arm = (sx: number) => {
    const occ: Occ = new Map();
    const pivot: [number, number, number] = [sx * 6.1 * s, 12.6 * s, 0.6 * s];
    capsule(pivot, [sx * 7.7 * s, 8.0 * s, 1.4 * s], 1.35 * s, (x, y, z, t) => {
      occ.set(key(x, y, z), t > 0.8 ? P.limbDark : P.limb);
    });
    return { occ, pivot };
  };

  // Legs and feet.
  const leg = (sx: number) => {
    const occ: Occ = new Map();
    const pivot: [number, number, number] = [sx * 3.0 * s, 5.4 * s, 0];
    capsule(pivot, [sx * 3.3 * s, 1.5 * s, 0.2 * s], 1.7 * s, (x, y, z) => occ.set(key(x, y, z), P.limb));
    ellipsoid(sx * 3.3 * s, 0.9 * s, 1.3 * s, 1.7 * s, 0.95 * s, 2.3 * s, (x, y, z, _nx, ny) => {
      occ.set(key(x, y, z), ny < -0.2 ? P.limbDark : P.limb);
    });
    return { occ, pivot };
  };

  const eL = ear(-1);
  const eR = ear(1);
  const aL = arm(-1);
  const aR = arm(1);
  const lL = leg(-1);
  const lR = leg(1);

  const eyePivot: [number, number, number] = [0, eyeY, eyeZ];
  const parts: Part[] = [
    toPart('body', [0, 0, 0], shell(body)),
    toPart('eyes', eyePivot, shell(eyes)),
    toPart('pupils', eyePivot, pupils),
    toPart('earL', eL.pivot, shell(eL.occ)),
    toPart('earR', eR.pivot, shell(eR.occ)),
    toPart('armL', aL.pivot, shell(aL.occ)),
    toPart('armR', aR.pivot, shell(aR.occ)),
    toPart('legL', lL.pivot, shell(lL.occ)),
    toPart('legR', lR.pivot, shell(lR.occ)),
  ];

  const min: [number, number, number] = [Infinity, Infinity, Infinity];
  const max: [number, number, number] = [-Infinity, -Infinity, -Infinity];
  for (const p of parts) {
    for (const v of p.voxels) {
      const w = [v.x + p.pivot[0], v.y + p.pivot[1], v.z + p.pivot[2]];
      for (let i = 0; i < 3; i++) {
        min[i] = Math.min(min[i]!, w[i]! - 0.5);
        max[i] = Math.max(max[i]!, w[i]! + 0.5);
      }
    }
  }
  return { parts, min, max };
}

/**
 * The run cycle, shared by the 3D hero and the sprite renderer.
 * `phase` is in radians; one stride is 2π. Angles are radians.
 */
export function runPose(phase: number) {
  const s = Math.sin(phase);
  const c = Math.cos(phase);
  return {
    bob: Math.abs(Math.sin(phase)) * 0.9,
    lean: 0.08,
    roll: s * 0.05,
    legL: s * 0.85,
    legR: -s * 0.85,
    armL: -s * 0.75,
    armR: s * 0.75,
    earL: Math.sin(phase - 1.1) * 0.28,
    earR: Math.sin(phase - 1.4) * 0.28,
    squash: 1 - Math.abs(c) * 0.03,
  };
}

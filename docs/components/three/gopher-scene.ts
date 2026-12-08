/**
 * Hero scene: the voxel gopher running on a stream of job particles.
 *
 * Loaded with a dynamic import from components/home/hero-stage.tsx, so
 * three.js never touches SSR or first paint.
 */
import {
  AdditiveBlending,
  BoxGeometry,
  BufferAttribute,
  BufferGeometry,
  CanvasTexture,
  CatmullRomCurve3,
  Color,
  DirectionalLight,
  Euler,
  Group,
  HemisphereLight,
  InstancedMesh,
  Matrix4,
  Mesh,
  MeshBasicMaterial,
  MeshLambertMaterial,
  NormalBlending,
  PerspectiveCamera,
  PlaneGeometry,
  Points,
  Quaternion,
  Scene,
  ShaderMaterial,
  Vector3,
  WebGLRenderer,
} from 'three';
import { buildGopher, runPose, type PartName } from './gopher-model';
import { cappedDpr, damp, isDarkTheme, observeSize, onThemeChange, runWhileVisible } from './stage';

export interface GopherSceneOptions {
  canvas: HTMLCanvasElement;
  /** Element whose size the canvas follows. */
  container: HTMLElement;
  /** Element used for pointer tracking (the whole hero). */
  pointerArea: HTMLElement;
  /** Element the visitor drags to spin the gopher and clicks to make it jump. */
  handle: HTMLElement;
  onReady?: () => void;
}

export interface GopherScene {
  jump(): void;
  dispose(): void;
}

const VOXEL = 0.1; // world units per voxel
const FOV = 30;

export function createGopherScene(opts: GopherSceneOptions): GopherScene {
  const { canvas, container, pointerArea, handle } = opts;
  const renderer = new WebGLRenderer({ canvas, antialias: true, alpha: true, powerPreference: 'high-performance' });
  renderer.setClearColor(0x000000, 0);
  renderer.setPixelRatio(cappedDpr());

  const scene = new Scene();
  const camera = new PerspectiveCamera(FOV, 1, 0.1, 100);

  scene.add(new HemisphereLight(0xe6f7ff, 0x3b2d94, 1.5));
  const key = new DirectionalLight(0xffffff, 2.1);
  key.position.set(3, 6, 7);
  scene.add(key);
  const rim = new DirectionalLight(0x8be9ff, 1.4);
  rim.position.set(-5, 3, -4);
  scene.add(rim);

  /* ───────────── gopher voxels ───────────── */

  const model = buildGopher(1.5);
  const heightVox = model.max[1] - model.min[1];
  const centerY = (model.max[1] + model.min[1]) / 2;
  const total = model.parts.reduce((n, p) => n + p.voxels.length, 0);

  const geo = new BoxGeometry(0.94, 0.94, 0.94);
  const mat = new MeshLambertMaterial();
  const voxels = new InstancedMesh(geo, mat, total);
  voxels.frustumCulled = false;

  const partIndex: number[] = new Array(total);
  const local = new Float32Array(total * 3);
  const offset = new Float32Array(total * 3); // assembly / burst displacement (voxel units)
  const velocity = new Float32Array(total * 3);
  const startOffset = new Float32Array(total * 3);
  const delay = new Float32Array(total);
  const color = new Color();
  const partNames: PartName[] = model.parts.map((p) => p.name);
  {
    let i = 0;
    model.parts.forEach((p, pi) => {
      for (const v of p.voxels) {
        partIndex[i] = pi;
        local[i * 3] = v.x;
        local[i * 3 + 1] = v.y;
        local[i * 3 + 2] = v.z;
        voxels.setColorAt(i, color.set(v.color));
        // Assembly: every voxel streams in from behind and below, like the particles.
        const a = Math.random() * Math.PI * 2;
        const r = 18 + Math.random() * 30;
        startOffset[i * 3] = -Math.abs(Math.cos(a)) * r - 10;
        startOffset[i * 3 + 1] = Math.sin(a) * r * 0.6 - 6;
        startOffset[i * 3 + 2] = -10 - Math.random() * 25;
        const wy = v.y + p.pivot[1];
        delay[i] = (wy / heightVox) * 0.55 + Math.random() * 0.35;
        i++;
      }
    });
  }
  voxels.instanceColor!.needsUpdate = true;

  // The rig holds the gopher and its stream, and sits where the layout wants it.
  const rig = new Group();
  scene.add(rig);
  const body = new Group(); // yaw / jump / flip
  rig.add(body);
  voxels.scale.setScalar(VOXEL);
  voxels.position.set(0, -centerY * VOXEL, 0);
  body.add(voxels);
  body.position.y = (centerY - model.min[1]) * VOXEL;

  // Soft contact shadow.
  const shadowTex = radialTexture();
  const shadowMat = new MeshBasicMaterial({ map: shadowTex, transparent: true, depthWrite: false, opacity: 0.5 });
  const shadow = new Mesh(new PlaneGeometry(2.6, 1.3), shadowMat);
  shadow.rotation.x = -Math.PI / 2;
  shadow.position.y = 0.01;
  rig.add(shadow);

  /* ───────────── job stream ───────────── */

  const baseYaw = 0.34; // the gopher runs toward the right-front
  const dir = new Vector3(Math.sin(baseYaw), 0, Math.cos(baseYaw));
  const curve = new CatmullRomCurve3([
    dir.clone().multiplyScalar(9).add(new Vector3(1.5, -0.6, 0)),
    dir.clone().multiplyScalar(4).add(new Vector3(0, -0.05, 0)),
    new Vector3(0, 0, 0),
    dir.clone().multiplyScalar(-2.2).add(new Vector3(-0.3, 0.25, -0.4)),
    new Vector3(-1.9, 1.5, -3.6),
    new Vector3(-0.6, 3.9, -6.2),
    new Vector3(-2.2, 6.8, -9),
  ]);
  const FEET_U = 0.29;
  const coarse = window.matchMedia('(pointer: coarse)').matches;
  const COUNT = coarse ? 1400 : 3200;
  const pu = new Float32Array(COUNT);
  const pSide = new Float32Array(COUNT * 2);
  const pSpeed = new Float32Array(COUNT);
  const pPhase = new Float32Array(COUNT);
  const positions = new Float32Array(COUNT * 3);
  const colors = new Float32Array(COUNT * 3);
  const alphas = new Float32Array(COUNT);
  const sizes = new Float32Array(COUNT);
  for (let i = 0; i < COUNT; i++) {
    pu[i] = Math.random();
    // Gaussian-ish spread across the ribbon.
    const g = () => (Math.random() + Math.random() + Math.random() - 1.5) / 1.5;
    pSide[i * 2] = g();
    pSide[i * 2 + 1] = g();
    pSpeed[i] = 0.035 + Math.random() * 0.04;
    pPhase[i] = Math.random() * Math.PI * 2;
    sizes[i] = Math.random() < 0.08 ? 2.2 : 1 + Math.random() * 0.6;
  }
  const pGeo = new BufferGeometry();
  pGeo.setAttribute('position', new BufferAttribute(positions, 3));
  pGeo.setAttribute('color', new BufferAttribute(colors, 3));
  pGeo.setAttribute('alpha', new BufferAttribute(alphas, 1));
  pGeo.setAttribute('size', new BufferAttribute(sizes, 1));
  const pMat = new ShaderMaterial({
    transparent: true,
    depthWrite: false,
    uniforms: { uScale: { value: 1 }, uDark: { value: 1 } },
    vertexShader: /* glsl */ `
      attribute float alpha;
      attribute float size;
      attribute vec3 color;
      varying float vAlpha;
      varying vec3 vColor;
      uniform float uScale;
      void main() {
        vec4 mv = modelViewMatrix * vec4(position, 1.0);
        gl_Position = projectionMatrix * mv;
        gl_PointSize = size * uScale / -mv.z;
        vAlpha = alpha;
        vColor = color;
      }`,
    fragmentShader: /* glsl */ `
      varying float vAlpha;
      varying vec3 vColor;
      void main() {
        // Square "pixel" particles.
        gl_FragColor = vec4(vColor, vAlpha);
      }`,
  });
  const points = new Points(pGeo, pMat);
  points.frustumCulled = false;
  rig.add(points);

  const ramp = [new Color('#5ee0ff'), new Color('#4f8cff'), new Color('#8b5cf6'), new Color('#e879f9')];
  const rampLight = [new Color('#0ea5e9'), new Color('#2563eb'), new Color('#7c3aed'), new Color('#c026d3')];
  let dark = isDarkTheme();
  const applyTheme = () => {
    pMat.blending = dark ? AdditiveBlending : NormalBlending;
    pMat.uniforms.uDark!.value = dark ? 1 : 0;
    pMat.needsUpdate = true;
    shadowMat.color.set(dark ? '#000000' : '#3b3f9a');
    shadowMat.opacity = dark ? 0.55 : 0.22;
  };
  applyTheme();
  const stopTheme = onThemeChange((d) => {
    dark = d;
    applyTheme();
    loop.kick();
  });

  /* ───────────── layout ───────────── */

  // Where the gopher's centre sits in the canvas, and how much of its height it fills.
  // Keep in sync with the handle's CSS in components/home/hero-stage.tsx.
  let width = 1;
  let height = 1;
  const rigScreen = { x: 0.5, y: 0.5 };
  const ndc = new Vector3();
  const ray = new Vector3();
  const layout = () => {
    renderer.setSize(width, height, false);
    camera.aspect = width / height;
    const wide = width >= 1024;
    const frac = wide ? 0.54 : 0.62;
    rigScreen.x = wide ? 0.72 : 0.5;
    rigScreen.y = wide ? 0.47 : 0.5;
    const worldH = heightVox * VOXEL;
    const dist = worldH / (frac * 2 * Math.tan((FOV * Math.PI) / 360));
    camera.position.set(0, worldH * 0.5 + dist * 0.16, dist);
    camera.lookAt(0, worldH * 0.5, 0);
    camera.updateProjectionMatrix();
    camera.updateMatrixWorld();
    // Find the point on the z = 0 plane under the anchor, and stand the gopher there.
    ndc.set(rigScreen.x * 2 - 1, -(rigScreen.y * 2 - 1), 0.5).unproject(camera);
    ray.copy(ndc).sub(camera.position).normalize();
    const t = -camera.position.z / ray.z;
    rig.position.copy(camera.position).addScaledVector(ray, t);
    rig.position.y -= worldH * 0.5;
    pMat.uniforms.uScale!.value = renderer.getPixelRatio() * height * 0.05;
  };
  const stopSize = observeSize(container, (w, h) => {
    width = w;
    height = h;
    layout();
    loop.kick();
  });

  /* ───────────── interaction ───────────── */

  const pointer = { x: 0, y: 0, tx: 0, ty: 0 };
  const onPointerMove = (e: PointerEvent) => {
    const r = pointerArea.getBoundingClientRect();
    const cr = container.getBoundingClientRect();
    // Relative to the gopher, normalised to roughly −1…1.
    const gx = cr.left + rigScreen.x * cr.width;
    const gy = cr.top + rigScreen.y * cr.height;
    pointer.tx = Math.max(-1, Math.min(1, (e.clientX - gx) / (r.width * 0.45)));
    pointer.ty = Math.max(-1, Math.min(1, (e.clientY - gy) / (r.height * 0.6)));
  };
  pointerArea.addEventListener('pointermove', onPointerMove);

  let scroll = 0;
  const onScroll = () => {
    const r = container.getBoundingClientRect();
    scroll = Math.max(0, Math.min(1, -r.top / Math.max(1, r.height)));
  };
  window.addEventListener('scroll', onScroll, { passive: true });
  onScroll();

  // Drag to spin; a click (no real movement) jumps.
  let dragYaw = 0;
  let dragVel = 0;
  let dragging = false;
  let dragStartX = 0;
  let lastX = 0;
  let moved = false;
  let releasedAt = -10;
  const onDown = (e: PointerEvent) => {
    if (e.button !== 0) return;
    dragging = true;
    moved = false;
    dragStartX = lastX = e.clientX;
    handle.setPointerCapture(e.pointerId);
  };
  const onMove = (e: PointerEvent) => {
    if (!dragging) return;
    const dx = e.clientX - lastX;
    lastX = e.clientX;
    if (Math.abs(e.clientX - dragStartX) > 4) moved = true;
    dragYaw += dx * 0.012;
    dragVel = dx * 0.012 * 60;
  };
  const onUp = (e: PointerEvent) => {
    if (!dragging) return;
    dragging = false;
    releasedAt = time;
    if (handle.hasPointerCapture(e.pointerId)) handle.releasePointerCapture(e.pointerId);
  };
  // Swallow the click that ends a drag, so dragging doesn't also jump.
  const onClickCapture = (e: MouseEvent) => {
    if (moved) {
      e.preventDefault();
      e.stopImmediatePropagation();
      moved = false;
    }
  };
  handle.addEventListener('pointerdown', onDown);
  handle.addEventListener('pointermove', onMove);
  handle.addEventListener('pointerup', onUp);
  handle.addEventListener('pointercancel', onUp);
  handle.addEventListener('click', onClickCapture, true);

  /* ───────────── animation state ───────────── */

  let time = 0;
  let phase = 0;
  let speed = 1;
  let boostUntil = -1;
  let jumpStart = -10;
  let assembled = 0; // 0 → 1 during the intro
  const assembleStart = 0.15;
  let nextBlink = 2.5;
  let blinkStart = -1;
  let readyFired = false;

  const jump = () => {
    if (time - jumpStart < 0.75) return;
    jumpStart = time;
    boostUntil = time + 2.6;
    // Burst: every voxel flies outward and springs back.
    for (let i = 0; i < total; i++) {
      const pi = partIndex[i]!;
      const p = model.parts[pi]!;
      const wx = local[i * 3]! + p.pivot[0];
      const wy = local[i * 3 + 1]! + p.pivot[1] - centerY;
      const wz = local[i * 3 + 2]! + p.pivot[2];
      const len = Math.hypot(wx, wy, wz) || 1;
      const f = 22 + Math.random() * 26;
      velocity[i * 3] += (wx / len) * f;
      velocity[i * 3 + 1] += (wy / len) * f + 6;
      velocity[i * 3 + 2] += (wz / len) * f;
    }
  };

  /* ───────────── per-frame ───────────── */

  const partM = model.parts.map(() => new Matrix4());
  const q = new Quaternion();
  const e3 = new Euler();
  const pos = new Vector3();
  const sc = new Vector3();
  const arr = voxels.instanceMatrix.array as Float32Array;
  const tmpV = new Vector3();
  const tangent = new Vector3();
  const side = new Vector3();
  const up = new Vector3(0, 1, 0);
  const curvePts = Array.from({ length: 201 }, (_, i) => curve.getPointAt(i / 200));
  const curveTan = Array.from({ length: 201 }, (_, i) => curve.getTangentAt(i / 200));

  const frame = (dt: number) => {
    time += dt;

    // Speed: faster while scrolled and during a boost.
    const boosting = time < boostUntil;
    const targetSpeed = (1 + scroll * 1.6) * (boosting ? 2.4 : 1);
    speed = damp(speed, targetSpeed, 4, dt);
    phase += dt * Math.PI * 2 * 1.7 * speed;

    pointer.x = damp(pointer.x, pointer.tx, 5, dt);
    pointer.y = damp(pointer.y, pointer.ty, 5, dt);

    if (!dragging) {
      dragYaw += dragVel * dt;
      dragVel = damp(dragVel, 0, 3, dt);
      if (time - releasedAt > 1.2) dragYaw = damp(dragYaw, 0, 1.4, dt);
    }

    // Intro assembly.
    const ta = Math.max(0, time - assembleStart);
    assembled = Math.min(1, ta / 1.6);

    // Blink every few seconds.
    if (time > nextBlink) {
      blinkStart = time;
      nextBlink = time + 2.5 + Math.random() * 3.5;
    }
    const bt = time - blinkStart;
    const blink = bt >= 0 && bt < 0.16 ? 1 - Math.sin((bt / 0.16) * Math.PI) * 0.88 : 1;

    const pose = runPose(phase);
    const jt = time - jumpStart;
    const jumping = jt >= 0 && jt < 0.75;
    const jumpY = jumping ? Math.sin((jt / 0.75) * Math.PI) * 1.3 : 0;
    const flip = jumping ? -easeInOut(jt / 0.75) * Math.PI * 2 : 0;

    body.rotation.set(pose.lean + pointer.y * 0.14 + flip, baseYaw + pointer.x * 0.55 + dragYaw, pose.roll);
    body.position.y = (centerY - model.min[1]) * VOXEL + pose.bob * VOXEL + jumpY;
    shadow.scale.setScalar(1 - Math.min(0.6, jumpY * 0.45) - pose.bob * 0.04);

    // Part matrices (model space, voxel units).
    model.parts.forEach((p, i) => {
      const [px, py, pz] = p.pivot;
      let rx = 0;
      let ry = 0;
      let rz = 0;
      let tx = 0;
      let ty = 0;
      let syv = 1;
      switch (p.name) {
        case 'legL':
          rx = pose.legL;
          break;
        case 'legR':
          rx = pose.legR;
          break;
        case 'armL':
          rx = pose.armL;
          rz = -0.25;
          break;
        case 'armR':
          rx = pose.armR;
          rz = 0.25;
          break;
        case 'earL':
          rz = pose.earL;
          break;
        case 'earR':
          rz = -pose.earR;
          break;
        case 'eyes':
          syv = blink;
          break;
        case 'pupils':
          syv = blink;
          tx = pointer.x * 1.1;
          ty = -pointer.y * 0.9;
          break;
        case 'body':
          syv = pose.squash;
          break;
      }
      if (jumping && (p.name === 'armL' || p.name === 'armR')) {
        // Arms up during the jump.
        rz = (p.name === 'armL' ? -1 : 1) * 2.2 * Math.sin((jt / 0.75) * Math.PI);
        rx = 0;
      }
      if (jumping && (p.name === 'legL' || p.name === 'legR')) rx *= 0.3;
      e3.set(rx, ry, rz);
      q.setFromEuler(e3);
      sc.set(1, syv, 1);
      pos.set(px + tx, py + ty, pz);
      partM[i]!.compose(pos, q, sc);
    });

    // Voxel springs (burst) + intro offsets.
    const k = 70;
    const c = 10;
    for (let i = 0; i < total; i++) {
      const i3 = i * 3;
      for (let a = 0; a < 3; a++) {
        const v = velocity[i3 + a]! + (-k * offset[i3 + a]! - c * velocity[i3 + a]!) * dt;
        velocity[i3 + a] = v;
        offset[i3 + a] = offset[i3 + a]! + v * dt;
      }
      const m = partM[partIndex[i]!]!.elements;
      const lx = local[i3]!;
      const ly = local[i3 + 1]!;
      const lz = local[i3 + 2]!;
      let x = m[0]! * lx + m[4]! * ly + m[8]! * lz + m[12]!;
      let y = m[1]! * lx + m[5]! * ly + m[9]! * lz + m[13]!;
      let z = m[2]! * lx + m[6]! * ly + m[10]! * lz + m[14]!;
      if (assembled < 1) {
        const t = Math.max(0, Math.min(1, (assembled * 1.6 - delay[i]!) / 0.7));
        const e = 1 - Math.pow(1 - t, 3);
        x += startOffset[i3]! * (1 - e);
        y += startOffset[i3 + 1]! * (1 - e);
        z += startOffset[i3 + 2]! * (1 - e);
      }
      x += offset[i3]!;
      y += offset[i3 + 1]!;
      z += offset[i3 + 2]!;
      const o = i * 16;
      // Rotation/scale columns from the part matrix (cube follows its part).
      arr[o] = m[0]!;
      arr[o + 1] = m[1]!;
      arr[o + 2] = m[2]!;
      arr[o + 3] = 0;
      arr[o + 4] = m[4]!;
      arr[o + 5] = m[5]!;
      arr[o + 6] = m[6]!;
      arr[o + 7] = 0;
      arr[o + 8] = m[8]!;
      arr[o + 9] = m[9]!;
      arr[o + 10] = m[10]!;
      arr[o + 11] = 0;
      arr[o + 12] = x;
      arr[o + 13] = y;
      arr[o + 14] = z;
      arr[o + 15] = 1;
    }
    voxels.instanceMatrix.needsUpdate = true;

    // Stream: particles flow from ahead of the gopher, under its feet, and away behind it.
    const pal = dark ? ramp : rampLight;
    const flow = speed * (boosting ? 1.5 : 1);
    for (let i = 0; i < COUNT; i++) {
      let u = pu[i]! + pSpeed[i]! * dt * flow;
      if (u > 1) u -= 1;
      pu[i] = u;
      const fi = Math.min(199, Math.floor(u * 200));
      const f = u * 200 - fi;
      const p0 = curvePts[fi]!;
      const p1 = curvePts[fi + 1]!;
      tmpV.lerpVectors(p0, p1, f);
      tangent.copy(curveTan[fi]!);
      side.crossVectors(tangent, up).normalize();
      const dFeet = Math.abs(u - FEET_U);
      // Narrow at the feet (a path), widening into a cloud behind.
      const spread = 0.18 + dFeet * dFeet * 9 + (u > FEET_U ? dFeet * 1.6 : dFeet * 0.6);
      const wob = Math.sin(time * 1.3 + pPhase[i]!) * 0.08 * (1 + dFeet * 4);
      tmpV.addScaledVector(side, pSide[i * 2]! * spread + wob);
      tmpV.y += pSide[i * 2 + 1]! * spread * 0.55 + (u < FEET_U ? 0 : Math.max(0, pSide[i * 2 + 1]!) * 0.05);
      positions[i * 3] = tmpV.x;
      positions[i * 3 + 1] = Math.max(-0.02, tmpV.y);
      positions[i * 3 + 2] = tmpV.z;
      // Colour along the stream, fade at both ends.
      const cu = Math.min(0.999, u * 1.05) * (pal.length - 1);
      const ci = Math.floor(cu);
      color.copy(pal[ci]!).lerp(pal[ci + 1]!, cu - ci);
      colors[i * 3] = color.r;
      colors[i * 3 + 1] = color.g;
      colors[i * 3 + 2] = color.b;
      const fade = Math.min(1, u / 0.12) * Math.min(1, (1 - u) / 0.25);
      alphas[i] = fade * (dark ? 0.9 : 0.75) * (0.55 + 0.45 * Math.sin(time * 3 + pPhase[i]!) ** 2);
    }
    pGeo.attributes.position!.needsUpdate = true;
    pGeo.attributes.color!.needsUpdate = true;
    pGeo.attributes.alpha!.needsUpdate = true;

    renderer.render(scene, camera);
    if (!readyFired) {
      readyFired = true;
      opts.onReady?.();
    }
  };

  const loop = runWhileVisible(container, frame);

  return {
    jump,
    dispose() {
      loop.dispose();
      stopSize();
      stopTheme();
      pointerArea.removeEventListener('pointermove', onPointerMove);
      window.removeEventListener('scroll', onScroll);
      handle.removeEventListener('pointerdown', onDown);
      handle.removeEventListener('pointermove', onMove);
      handle.removeEventListener('pointerup', onUp);
      handle.removeEventListener('pointercancel', onUp);
      handle.removeEventListener('click', onClickCapture, true);
      geo.dispose();
      mat.dispose();
      pGeo.dispose();
      pMat.dispose();
      shadowTex.dispose();
      shadowMat.dispose();
      renderer.dispose();
    },
  };
}

function easeInOut(t: number) {
  return t < 0.5 ? 4 * t * t * t : 1 - Math.pow(-2 * t + 2, 3) / 2;
}

function radialTexture() {
  const c = document.createElement('canvas');
  c.width = c.height = 128;
  const g = c.getContext('2d')!;
  const grd = g.createRadialGradient(64, 64, 0, 64, 64, 64);
  grd.addColorStop(0, 'rgba(255,255,255,1)');
  grd.addColorStop(0.5, 'rgba(255,255,255,0.45)');
  grd.addColorStop(1, 'rgba(255,255,255,0)');
  g.fillStyle = grd;
  g.fillRect(0, 0, 128, 128);
  return new CanvasTexture(c);
}

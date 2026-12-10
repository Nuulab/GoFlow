/**
 * "See it flow": an interactive three.js model of GoFlow's moving parts.
 * Four modes (queue, workflow, MCP tool hub, trace) share one renderer.
 *
 * Loaded with a dynamic import from components/home/system-explorer.tsx.
 * Choreography is written as async functions over a timeline that only
 * advances while the canvas is visible, so offscreen scenes pause cleanly.
 */
import {
  BoxGeometry,
  BufferGeometry,
  CanvasTexture,
  Color,
  CylinderGeometry,
  DirectionalLight,
  Float32BufferAttribute,
  Group,
  HemisphereLight,
  Mesh,
  MeshBasicMaterial,
  MeshStandardMaterial,
  PerspectiveCamera,
  PlaneGeometry,
  Points,
  PointsMaterial,
  QuadraticBezierCurve3,
  Raycaster,
  RingGeometry,
  Scene,
  TubeGeometry,
  Vector2,
  Vector3,
  WebGLRenderer,
  type Curve,
  type Object3D,
} from 'three';
import { RoundedBoxGeometry } from 'three/examples/jsm/geometries/RoundedBoxGeometry.js';
import { getFactoryNodes, MODE_BY_ID, type FactoryDeliveryId, type FactoryExecId, type ModeId } from './flow-data';
import { cappedDpr, damp, isDarkTheme, observeSize, onThemeChange, runWhileVisible } from './stage';

export type Tone = 'info' | 'ok' | 'warn' | 'err' | 'muted';

export interface FlowEvent {
  text: string;
  tone: Tone;
  /** True for events from the idle demo loop (not announced to screen readers). */
  ambient: boolean;
}

export interface FlowStatus {
  mode: ModeId;
  /** Workflow: waiting on the approval hook. */
  awaiting?: boolean;
  busy?: boolean;
  stats?: { label: string; value: number }[];
}

export interface FlowSceneOptions {
  canvas: HTMLCanvasElement;
  container: HTMLElement;
  labels: HTMLElement;
  onHover?: (nodeId: string | null, x: number, y: number) => void;
  onSelect?: (nodeId: string) => void;
  onEvent?: (e: FlowEvent) => void;
  onStatus?: (s: FlowStatus) => void;
}

export interface FlowScene {
  setMode(mode: ModeId): void;
  setFactoryConfig(exec: FactoryExecId, delivery: FactoryDeliveryId): void;
  action(id: string): void;
  highlight(nodeId: string | null): void;
  dispose(): void;
}

/* ───────────────────────── palette ───────────────────────── */

const PALETTE = {
  dark: {
    slab: '#1a1f2e',
    slabHi: '#232a3d',
    edge: '#39425c',
    dots: '#2c3448',
    shadow: 0.55,
    cyan: '#5ee0ff',
    blue: '#6b8cff',
    violet: '#a78bfa',
    pink: '#f472b6',
    ok: '#34d399',
    warn: '#fbbf24',
    err: '#fb7185',
  },
  light: {
    slab: '#ffffff',
    slabHi: '#f1f4fb',
    edge: '#c3cadc',
    dots: '#cfd5e3',
    shadow: 0.18,
    cyan: '#0ea5e9',
    blue: '#2563eb',
    violet: '#7c3aed',
    pink: '#db2777',
    ok: '#059669',
    warn: '#d97706',
    err: '#e11d48',
  },
};
type Pal = typeof PALETTE.dark;
type Accent = 'cyan' | 'blue' | 'violet' | 'pink' | 'ok' | 'warn' | 'err';

/* ───────────────────────── timeline ───────────────────────── */

interface Tween {
  obj: Object3D;
  curve: Curve<Vector3>;
  start: number;
  dur: number;
  spin: number;
  resolve: () => void;
}

class Timeline {
  time = 0;
  private sleeps: { at: number; resolve: () => void }[] = [];
  tweens: Tween[] = [];
  sleep(sec: number) {
    return new Promise<void>((resolve) => this.sleeps.push({ at: this.time + sec, resolve }));
  }
  move(obj: Object3D, curve: Curve<Vector3>, dur: number, spin = 0) {
    return new Promise<void>((resolve) => this.tweens.push({ obj, curve, start: this.time, dur, spin, resolve }));
  }
  tick(dt: number) {
    this.time += dt;
    const due = this.sleeps.filter((s) => s.at <= this.time);
    if (due.length) this.sleeps = this.sleeps.filter((s) => s.at > this.time);
    for (const s of due) s.resolve();
    const done: Tween[] = [];
    for (const tw of this.tweens) {
      const t = Math.min(1, (this.time - tw.start) / tw.dur);
      const e = t < 0.5 ? 2 * t * t : 1 - Math.pow(-2 * t + 2, 2) / 2;
      tw.obj.position.copy(tw.curve.getPoint(e));
      if (tw.spin) tw.obj.rotation.y += tw.spin * dt;
      if (t >= 1) done.push(tw);
    }
    if (done.length) {
      this.tweens = this.tweens.filter((t) => !done.includes(t));
      for (const tw of done) tw.resolve();
    }
  }
  /** Drop everything pending. Awaiting code never resumes, and is garbage collected. */
  clear() {
    this.sleeps = [];
    this.tweens = [];
  }
}

/* ───────────────────────── scene ───────────────────────── */

interface FlowNode {
  id: string;
  mesh: Mesh;
  mat: MeshStandardMaterial;
  label: HTMLDivElement;
  labelText: HTMLSpanElement;
  dot: HTMLSpanElement;
  top: number;
  accent: Accent | null;
  glow: number;
  glowTarget: number;
  pulse: boolean;
  highlighted: boolean;
  /** Dimmed label (trace replay, critical path). */
  dim: boolean;
  /** Tint the whole block with its accent (trace bars). */
  tint: boolean;
}

interface ModeRuntime {
  group: Group;
  nodes: Map<string, FlowNode>;
  enter(): void;
  exit(): void;
  action(id: string): void;
  update(dt: number): void;
}

export function createFlowScene(opts: FlowSceneOptions): FlowScene {
  const { canvas, container, labels } = opts;
  const renderer = new WebGLRenderer({ canvas, antialias: true, alpha: true, powerPreference: 'high-performance' });
  renderer.setClearColor(0x000000, 0);
  renderer.setPixelRatio(cappedDpr());

  const scene = new Scene();
  const camera = new PerspectiveCamera(32, 1, 0.1, 200);
  const hemi = new HemisphereLight(0xffffff, 0x6b6f8f, 1.6);
  scene.add(hemi);
  const sun = new DirectionalLight(0xffffff, 1.9);
  sun.position.set(4, 9, 6);
  scene.add(sun);

  const world = new Group();
  scene.add(world);

  let dark = isDarkTheme();
  let pal: Pal = dark ? PALETTE.dark : PALETTE.light;
  const tl = new Timeline();

  /* shared geometry / materials */
  const jobGeo = new BoxGeometry(0.26, 0.26, 0.26);
  const shadowTex = radialTexture();
  const shadowMats: MeshBasicMaterial[] = [];
  const edgeMats: MeshStandardMaterial[] = [];
  const disposables: { dispose(): void }[] = [jobGeo, shadowTex];

  // Dot grid floor.
  const dotsGeo = new BufferGeometry();
  {
    const pts: number[] = [];
    for (let x = -8; x <= 8; x += 0.5) for (let z = -5; z <= 5; z += 0.5) pts.push(x, 0, z);
    dotsGeo.setAttribute('position', new Float32BufferAttribute(pts, 3));
  }
  const dotsMat = new PointsMaterial({ size: 2, sizeAttenuation: false, color: pal.dots, transparent: true, opacity: 0.9 });
  const dots = new Points(dotsGeo, dotsMat);
  world.add(dots);
  disposables.push(dotsGeo, dotsMat);

  const color = (a: Accent) => pal[a];

  /* ───────────── building blocks ───────────── */

  function makeNode(
    group: Group,
    id: string,
    pos: [number, number, number],
    size: [number, number, number],
    opt: { shape?: 'box' | 'hex'; accent?: Accent | null; rotY?: number; labelPos?: 'top' | 'front' } = {},
  ): FlowNode {
    const [w, h, d] = size;
    const geo =
      opt.shape === 'hex' ? new CylinderGeometry(w / 2, w / 2, h, 6, 1) : new RoundedBoxGeometry(w, h, d, 3, Math.min(0.09, h / 3));
    const mat = new MeshStandardMaterial({ color: pal.slab, roughness: 0.55, metalness: 0.05 });
    const mesh = new Mesh(geo, mat);
    mesh.position.set(pos[0], pos[1] + h / 2, pos[2]);
    if (opt.rotY) mesh.rotation.y = opt.rotY;
    mesh.userData.nodeId = id;
    mesh.userData.restY = mesh.position.y;
    group.add(mesh);
    disposables.push(geo, mat);
    // Contact shadow
    const smat = new MeshBasicMaterial({ map: shadowTex, transparent: true, depthWrite: false, color: 0x000000, opacity: pal.shadow });
    shadowMats.push(smat);
    disposables.push(smat);
    const sh = new Mesh(new PlaneGeometry(w * 1.6, d * 1.7), smat);
    sh.rotation.x = -Math.PI / 2;
    if (opt.rotY) sh.rotation.z = opt.rotY;
    sh.position.set(pos[0], 0.005, pos[2]);
    group.add(sh);

    const label = document.createElement('div');
    label.className =
      'flow-label pointer-events-none absolute top-0 left-0 flex items-center gap-1.5 rounded-md border bg-fd-background/85 px-1.5 py-0.5 font-mono text-[10.5px] leading-none whitespace-nowrap text-fd-foreground shadow-sm backdrop-blur-sm transition-[opacity,border-color] duration-300';
    const dot = document.createElement('span');
    dot.className = 'size-1.5 shrink-0 rounded-full bg-fd-muted-foreground/40 transition-colors duration-300';
    const labelText = document.createElement('span');
    labelText.textContent = MODE_LABELS.get(id) ?? id;
    label.append(dot, labelText);
    label.style.opacity = '0';
    labels.appendChild(label);

    return {
      id,
      mesh,
      mat,
      label,
      labelText,
      dot,
      top: pos[1] + h,
      accent: opt.accent ?? null,
      glow: 0,
      glowTarget: 0,
      pulse: false,
      highlighted: false,
      dim: false,
      tint: false,
    };
  }

  function makeEdge(group: Group, a: Vector3, b: Vector3, lift = 0.6) {
    const mid = a.clone().lerp(b, 0.5);
    mid.y += lift;
    const curve = new QuadraticBezierCurve3(a.clone(), mid, b.clone());
    const geo = new TubeGeometry(curve, 32, 0.022, 6, false);
    const mat = new MeshStandardMaterial({ color: pal.edge, roughness: 0.8, emissive: new Color(0), emissiveIntensity: 1 });
    edgeMats.push(mat);
    const mesh = new Mesh(geo, mat);
    group.add(mesh);
    disposables.push(geo, mat);
    return { curve, mat };
  }

  function makeJob(group: Group, accent: Accent) {
    const mat = new MeshStandardMaterial({
      color: color(accent),
      emissive: new Color(color(accent)),
      emissiveIntensity: dark ? 0.7 : 0.25,
      roughness: 0.4,
    });
    const m = new Mesh(jobGeo, mat);
    m.userData.accent = accent;
    group.add(m);
    return m;
  }
  function recolorJob(m: Mesh, accent: Accent) {
    const mat = m.material as MeshStandardMaterial;
    m.userData.accent = accent;
    mat.color.set(color(accent));
    mat.emissive.set(color(accent));
  }
  function dropJob(m: Mesh) {
    m.removeFromParent();
    (m.material as MeshStandardMaterial).dispose();
  }

  const arc = (a: Vector3, b: Vector3, h = 0.9) => {
    const mid = a.clone().lerp(b, 0.5);
    mid.y = Math.max(a.y, b.y) + h;
    return new QuadraticBezierCurve3(a.clone(), mid, b.clone());
  };

  function setState(n: FlowNode, accent: Accent | null, glow = 1, pulse = false) {
    n.accent = accent;
    n.glowTarget = accent ? glow : 0;
    n.pulse = pulse;
    n.dot.style.backgroundColor = accent ? color(accent) : '';
  }

  /* ───────────── events ───────────── */

  // Events within a few seconds of a visitor's action are theirs; the rest come from the idle demo.
  let lastUser = -100;
  const emit = (text: string, tone: Tone = 'info') => opts.onEvent?.({ text, tone, ambient: tl.time - lastUser > 8 });

  /* ───────────── modes ───────────── */

  const MODE_LABELS = new Map<string, string>();
  for (const m of Object.values(MODE_BY_ID)) for (const n of m.nodes) MODE_LABELS.set(`${m.id}:${n.id}`, n.label);

  function nodeFactory(modeId: ModeId, group: Group, nodes: Map<string, FlowNode>) {
    return (id: string, pos: [number, number, number], size: [number, number, number], o?: Parameters<typeof makeNode>[4]) => {
      const n = makeNode(group, `${modeId}:${id}`, pos, size, o);
      n.mesh.userData.nodeId = id;
      nodes.set(id, n);
      return n;
    };
  }

  /* ── Queue ── */
  function buildQueue(): ModeRuntime {
    const group = new Group();
    const nodes = new Map<string, FlowNode>();
    const node = nodeFactory('queue', group, nodes);
    const producer = node('producer', [-4.7, 0, 0], [1.5, 0.55, 1.5]);
    const queueN = node('queue', [-1.5, 0, 0], [3.4, 0.22, 1.0]);
    const workers = [
      node('w1', [2.0, 0, -1.7], [1.3, 0.6, 1.1]),
      node('w2', [2.0, 0, 0], [1.3, 0.6, 1.1]),
      node('w3', [2.0, 0, 1.7], [1.3, 0.6, 1.1]),
    ];
    const doneN = node('done', [4.7, 0, -1.0], [1.5, 0.2, 1.5]);
    const dlqN = node('dlq', [4.7, 0, 1.6], [1.5, 0.2, 1.1]);
    makeEdge(group, new Vector3(-3.9, 0.3, 0), new Vector3(-3.2, 0.25, 0), 0.25);
    for (const w of workers) {
      makeEdge(group, new Vector3(0.2, 0.2, 0), new Vector3(1.35, 0.3, w.mesh.position.z), 0.35);
      makeEdge(group, new Vector3(2.65, 0.3, w.mesh.position.z), new Vector3(3.95, 0.2, doneN.mesh.position.z), 0.35);
    }

    interface Job {
      mesh: Mesh;
      id: number;
      attempts: number;
      priority: boolean;
      fail: boolean;
    }
    let seq = 0;
    let waiting: Job[] = [];
    let running = 0;
    let done: Mesh[] = [];
    let dead: Mesh[] = [];
    let busy = [false, false, false];
    let gen = 0;
    let doneCount = 0;
    let deadCount = 0;

    const slot = (i: number) => new Vector3(0.0 - i * 0.4, 0.22 + 0.15, 0);
    const status = () =>
      opts.onStatus?.({
        mode: 'queue',
        stats: [
          { label: 'queued', value: waiting.length },
          { label: 'running', value: running },
          { label: 'completed', value: doneCount },
          { label: 'dead', value: deadCount },
        ],
      });

    const settle = () => waiting.forEach((j, i) => j.mesh.userData.target?.copy(slot(i)));

    async function enqueue(priority: boolean) {
      const g = gen;
      if (waiting.length >= 9) {
        emit('Queue is backed up: workers are busy, try again in a moment', 'warn');
        return;
      }
      const id = ++seq;
      // Some jobs fail at first, so retries and the DLQ show up.
      const fail = id % 7 === 3;
      const mesh = makeJob(group, priority ? 'pink' : 'cyan');
      const from = new Vector3(producer.mesh.position.x, producer.top + 0.2, 0);
      mesh.position.copy(from);
      const job: Job = { mesh, id, attempts: 0, priority, fail };
      emit(`job #${id} enqueued${priority ? ' with priority 10' : ''}`, priority ? 'info' : 'muted');
      setState(producer, 'cyan', 1);
      const idx = priority ? 0 : waiting.length;
      await tl.move(mesh, arc(from, slot(idx), 0.8), 0.55);
      setState(producer, null);
      if (g !== gen) return;
      mesh.userData.target = new Vector3();
      if (priority) waiting.unshift(job);
      else waiting.push(job);
      settle();
      status();
    }

    async function worker(i: number) {
      const g = gen;
      const w = workers[i]!;
      for (;;) {
        await tl.sleep(0.15 + i * 0.05);
        if (g !== gen) return;
        if (busy[i] || waiting.length === 0) continue;
        const job = waiting.shift()!;
        busy[i] = true;
        running++;
        job.mesh.userData.target = null;
        settle();
        status();
        const top = new Vector3(w.mesh.position.x, w.top + 0.3, w.mesh.position.z);
        await tl.move(job.mesh, arc(job.mesh.position.clone(), top, 0.6), 0.45);
        if (g !== gen) return;
        job.attempts++;
        setState(w, 'cyan', 1, true);
        emit(`worker ${i + 1} claimed job #${job.id} (attempt ${job.attempts}/3)`, 'muted');
        // Process: hover and spin above the worker.
        const spinStart = tl.time;
        const dur = 0.9 + Math.random() * 0.8;
        while (tl.time - spinStart < dur) {
          job.mesh.rotation.y += 0.12;
          job.mesh.rotation.x += 0.05;
          await tl.sleep(1 / 60);
          if (g !== gen) return;
        }
        job.mesh.rotation.set(0, 0, 0);
        // Every 11th-ish job keeps failing (→ DLQ); a few others fail once and succeed on retry.
        const permanent = job.id % 11 === 5;
        const requeue = permanent ? job.attempts < 3 : job.fail && job.attempts === 1;
        running--;
        if (requeue) {
          setState(w, 'err', 1);
          recolorJob(job.mesh, 'warn');
          emit(`job #${job.id} failed, back on the queue (attempt ${job.attempts}/3)`, 'warn');
          await tl.move(job.mesh, arc(top, slot(waiting.length), 1.2), 0.7);
          if (g !== gen) return;
          job.mesh.userData.target = new Vector3();
          waiting.push(job);
          settle();
        } else if (permanent) {
          setState(w, 'err', 1);
          recolorJob(job.mesh, 'err');
          emit(`job #${job.id} used all 3 attempts → dead-letter queue`, 'err');
          const k = deadCount++;
          const to = new Vector3(dlqN.mesh.position.x - 0.45 + (k % 3) * 0.45, 0.33 + Math.floor(k / 6) * 0.28, dlqN.mesh.position.z - 0.25 + (Math.floor(k / 3) % 2) * 0.5);
          await tl.move(job.mesh, arc(top, to, 0.8), 0.6);
          dead.push(job.mesh);
          if (dead.length > 12) dropJob(dead.shift()!);
        } else {
          setState(w, 'ok', 1);
          recolorJob(job.mesh, 'ok');
          emit(`job #${job.id} completed by worker ${i + 1}`, 'ok');
          const k = doneCount++ % 27;
          if (k === 0) {
            for (const m of done) dropJob(m);
            done = [];
          }
          const to = new Vector3(
            doneN.mesh.position.x - 0.45 + (k % 3) * 0.45,
            0.33 + Math.floor(k / 9) * 0.28,
            doneN.mesh.position.z - 0.45 + (Math.floor(k / 3) % 3) * 0.45,
          );
          await tl.move(job.mesh, arc(top, to, 0.8), 0.6);
          done.push(job.mesh);
        }
        if (g !== gen) return;
        busy[i] = false;
        setState(w, null);
        status();
      }
    }

    async function idle() {
      const g = gen;
      await tl.sleep(0.6);
      for (;;) {
        if (g !== gen) return;
        if (tl.time - lastUser > 6 && waiting.length < 3) {
          await enqueue(Math.random() < 0.15);
        }
        await tl.sleep(1.6 + Math.random() * 1.4);
      }
    }

    return {
      group,
      nodes,
      enter() {
        gen++;
        seq = 0;
        running = 0;
        doneCount = 0;
        deadCount = 0;
        busy = [false, false, false];
        waiting = [];
        done = [];
        dead = [];
        status();
        for (let i = 0; i < 3; i++) void worker(i);
        void idle();
        void queueN;
      },
      exit() {
        gen++;
        for (const j of waiting) dropJob(j.mesh);
        for (const m of [...done, ...dead]) dropJob(m);
        // Jobs in flight belong to the group too.
        group.children.filter((c) => c.userData.accent).forEach((c) => dropJob(c as Mesh));
        waiting = [];
        done = [];
        dead = [];
      },
      action(id) {
        if (id === 'send') void enqueue(false);
        if (id === 'priority') void enqueue(true);
        if (id === 'burst') {
          void (async () => {
            const g = gen;
            for (let i = 0; i < 8; i++) {
              if (g !== gen) return;
              void enqueue(false);
              await tl.sleep(0.14);
            }
          })();
        }
      },
      update(dt) {
        for (const j of waiting) {
          const t = j.mesh.userData.target as Vector3 | null;
          if (!t) continue;
          j.mesh.position.x = damp(j.mesh.position.x, t.x, 10, dt);
          j.mesh.position.y = damp(j.mesh.position.y, t.y, 10, dt);
          j.mesh.position.z = damp(j.mesh.position.z, t.z, 10, dt);
        }
      },
    };
  }

  /* ── Workflow ── */
  function buildWorkflow(): ModeRuntime {
    const group = new Group();
    const nodes = new Map<string, FlowNode>();
    const node = nodeFactory('workflow', group, nodes);
    const S: [number, number, number] = [1.35, 0.42, 0.95];
    const N = {
      trigger: node('trigger', [-5.0, 0, 0], S),
      charge: node('charge', [-3.0, 0, 0], S),
      fraud: node('fraud', [-1.0, 0, -1.3], S),
      reserve: node('reserve', [-1.0, 0, 1.3], S),
      approve: node('approve', [1.0, 0, 0], [1.35, 0.6, 1.1]),
      ship: node('ship', [3.0, 0, -1.3], S),
      refund: node('refund', [3.0, 0, 1.3], S),
      notify: node('notify', [5.0, 0, 0], S),
    };
    type K = keyof typeof N;
    const port = (k: K, side: 1 | -1) => {
      const n = N[k];
      return new Vector3(n.mesh.position.x + side * 0.68, 0.2, n.mesh.position.z);
    };
    const edges = new Map<string, ReturnType<typeof makeEdge>>();
    const link = (a: K, b: K) => edges.set(`${a}>${b}`, makeEdge(group, port(a, 1), port(b, -1), 0.35));
    link('trigger', 'charge');
    link('charge', 'fraud');
    link('charge', 'reserve');
    link('fraud', 'approve');
    link('reserve', 'approve');
    link('approve', 'ship');
    link('approve', 'refund');
    link('ship', 'notify');
    link('refund', 'notify');

    let gen = 0;
    let awaiting: ((ok: boolean) => void) | null = null;
    let busy = false;
    const pulses: Mesh[] = [];

    const status = () => opts.onStatus?.({ mode: 'workflow', awaiting: !!awaiting, busy });

    async function pulse(a: K, b: K, accent: Accent = 'cyan') {
      const e = edges.get(`${a}>${b}`)!;
      const m = makeJob(group, accent);
      m.scale.setScalar(0.6);
      pulses.push(m);
      e.mat.emissive.set(color(accent));
      e.mat.emissiveIntensity = dark ? 0.8 : 0.4;
      await tl.move(m, e.curve, 0.5);
      dropJob(m);
      e.mat.emissiveIntensity = 0.25;
    }
    async function step(k: K, dur: number, g: number) {
      setState(N[k], 'cyan', 1, true);
      await tl.sleep(dur);
      if (g !== gen) throw new Error('stale');
      setState(N[k], 'ok', 0.55);
    }
    function reset() {
      for (const n of Object.values(N)) setState(n, null);
      for (const e of edges.values()) e.mat.emissive.set(0);
      for (const p of pulses.splice(0)) dropJob(p);
    }

    async function run() {
      const g = ++gen;
      busy = true;
      awaiting = null;
      reset();
      status();
      try {
        emit('run ord_' + Math.floor(1000 + Math.random() * 9000) + ' started by webhook', 'info');
        await step('trigger', 0.4, g);
        await pulse('trigger', 'charge');
        setState(N.charge, 'cyan', 1, true);
        await tl.sleep(0.7);
        if (g !== gen) return;
        setState(N.charge, 'err', 1);
        emit('charge card failed: card network timeout, retrying (attempt 2/3)', 'warn');
        await tl.sleep(0.6);
        if (g !== gen) return;
        await step('charge', 0.6, g);
        emit('charge card succeeded on attempt 2', 'ok');
        await Promise.all([pulse('charge', 'fraud'), pulse('charge', 'reserve')]);
        if (g !== gen) return;
        emit('fraud check and reserve stock running in parallel', 'muted');
        await Promise.all([step('fraud', 0.9, g), step('reserve', 1.3, g)]);
        await Promise.all([pulse('fraud', 'approve'), pulse('reserve', 'approve')]);
        if (g !== gen) return;
        setState(N.approve, 'violet', 1, true);
        emit('waiting for approval: run paused on a hook, state saved', 'info');
        const ok = await new Promise<boolean>((resolve) => {
          awaiting = resolve;
          status();
        });
        awaiting = null;
        status();
        if (g !== gen) return;
        if (ok) {
          setState(N.approve, 'ok', 0.55);
          emit('approved: the hook resumed the run', 'ok');
          await pulse('approve', 'ship');
          await step('ship', 0.9, g);
          await pulse('ship', 'notify');
          await step('notify', 0.6, g);
          emit('run completed: 7 steps, 1 retry', 'ok');
        } else {
          setState(N.approve, 'err', 1);
          emit('rejected: compensating earlier steps', 'warn');
          await pulse('approve', 'refund', 'warn');
          setState(N.refund, 'warn', 1, true);
          await tl.sleep(0.9);
          if (g !== gen) return;
          setState(N.refund, 'ok', 0.55);
          emit('compensation: charge refunded', 'ok');
          await pulse('refund', 'notify');
          await step('notify', 0.6, g);
          emit('run compensated', 'warn');
        }
      } catch {
        return;
      }
      busy = false;
      status();
    }

    return {
      group,
      nodes,
      enter() {
        reset();
        void run();
      },
      exit() {
        gen++;
        awaiting = null;
        busy = false;
        reset();
      },
      action(id) {
        if (id === 'run') void run();
        if ((id === 'approve' || id === 'reject') && awaiting) awaiting(id === 'approve');
      },
      update() {},
    };
  }

  /* ── MCP ── */
  function buildMcp(): ModeRuntime {
    const group = new Group();
    const nodes = new Map<string, FlowNode>();
    const node = nodeFactory('mcp', group, nodes);
    const clients = [
      node('claude', [-5.0, 0, -1.5], [1.3, 0.35, 0.9]),
      node('cursor', [-5.0, 0, 0], [1.3, 0.35, 0.9]),
      node('agent', [-5.0, 0, 1.5], [1.3, 0.35, 0.9]),
    ];
    const hub = node('hub', [-1.6, 0, 0], [2.1, 0.6, 2.1], { shape: 'hex' });
    const sandbox = node('sandbox', [-1.6, 0, 2.6], [1.3, 0.3, 0.8]);
    const toolIds = ['github', 'slack', 'linear', 'postgres', 'browser', 'memory', 'queue'];
    const R = 5.0;
    const tools = toolIds.map((id, i) => {
      const a = (-58 + (116 * i) / (toolIds.length - 1)) * (Math.PI / 180);
      return node(id, [-1.6 + Math.cos(a) * R, 0, Math.sin(a) * R * 0.78], [1.15, 0.3, 0.7], { rotY: -a });
    });
    const hubPos = (side: Vector3) => {
      const p = hub.mesh.position.clone();
      const dir = side.clone().sub(p).setY(0).normalize();
      return p.addScaledVector(dir, 1.0).setY(0.3);
    };
    const toolEdges = tools.map((t) => makeEdge(group, hubPos(t.mesh.position), t.mesh.position.clone().setY(0.2), 0.5));
    const clientEdges = clients.map((c) => makeEdge(group, c.mesh.position.clone().setY(0.2).add(new Vector3(0.65, 0, 0)), hubPos(c.mesh.position), 0.5));
    const sandboxEdge = makeEdge(group, hubPos(sandbox.mesh.position), sandbox.mesh.position.clone().setY(0.2).add(new Vector3(0, 0, -0.4)), 0.3);

    // Search ring
    const ringGeo = new RingGeometry(0.95, 1.0, 64);
    const ringMat = new MeshBasicMaterial({ color: pal.cyan, transparent: true, opacity: 0, depthWrite: false });
    const ring = new Mesh(ringGeo, ringMat);
    ring.rotation.x = -Math.PI / 2;
    ring.position.set(-1.6, 0.04, 0);
    group.add(ring);
    disposables.push(ringGeo, ringMat);
    let ringT = -1;

    let gen = 0;
    let busy = false;
    const status = () => opts.onStatus?.({ mode: 'mcp', busy });

    async function along(curve: Curve<Vector3>, accent: Accent, dur: number, reverse = false, scale = 0.7) {
      const m = makeJob(group, accent);
      m.scale.setScalar(scale);
      const c = reverse ? reverseCurve(curve) : curve;
      await tl.move(m, c, dur);
      dropJob(m);
    }

    async function act(kind: string) {
      if (busy) return;
      const g = gen;
      busy = true;
      status();
      const ci = Math.floor(Math.random() * clients.length);
      const client = clients[ci]!;
      const who = (MODE_LABELS.get(`mcp:${client.id.split(':')[1]}`) ?? 'client').replace('your agent', 'an agent');
      setState(client, 'cyan', 1);
      if (kind === 'search') {
        emit(`${who} → search_tools("open issues")`, 'info');
        await along(clientEdges[ci]!.curve, 'cyan', 0.6);
        if (g !== gen) return;
        setState(hub, 'cyan', 1, true);
        ringT = 0;
        await tl.sleep(0.75);
        if (g !== gen) return;
        for (const i of [0, 2]) setState(tools[i]!, 'cyan', 1, true);
        emit('2 tools matched: github.list_issues, linear.search_issues', 'ok');
        await tl.sleep(0.6);
        await along(clientEdges[ci]!.curve, 'ok', 0.6, true);
      } else if (kind === 'batch') {
        emit(`${who} → call_tools([github, slack, postgres])`, 'info');
        await along(clientEdges[ci]!.curve, 'cyan', 0.6);
        if (g !== gen) return;
        setState(hub, 'cyan', 1, true);
        const picks = [0, 1, 3];
        await Promise.all(
          picks.map(async (i, k) => {
            await tl.sleep(k * 0.08);
            await along(toolEdges[i]!.curve, 'violet', 0.55);
            setState(tools[i]!, 'violet', 1, true);
            await tl.sleep(0.35 + k * 0.15);
            setState(tools[i]!, 'ok', 0.6);
            await along(toolEdges[i]!.curve, 'ok', 0.5, true);
          }),
        );
        if (g !== gen) return;
        emit('3 calls in one round trip; $ref chained, select trimmed', 'ok');
        await along(clientEdges[ci]!.curve, 'ok', 0.6, true);
      } else {
        emit(`${who} → run_code(loop over orders)`, 'info');
        await along(clientEdges[ci]!.curve, 'cyan', 0.6);
        if (g !== gen) return;
        setState(hub, 'cyan', 1, true);
        await along(sandboxEdge.curve, 'cyan', 0.45);
        setState(sandbox, 'violet', 1, true);
        for (let k = 0; k < 4; k++) {
          await along(toolEdges[3]!.curve, 'violet', 0.32, false, 0.5);
          setState(tools[3]!, 'violet', 1);
          await along(toolEdges[3]!.curve, 'violet', 0.28, true, 0.5);
          if (g !== gen) return;
        }
        setState(sandbox, 'ok', 0.6);
        emit('sandbox made 4 tool calls; only the final value returned', 'ok');
        await along(sandboxEdge.curve, 'ok', 0.4, true);
        await along(clientEdges[ci]!.curve, 'ok', 0.6, true);
      }
      if (g !== gen) return;
      await tl.sleep(0.5);
      for (const n of nodes.values()) setState(n, null);
      busy = false;
      status();
    }

    async function idle() {
      const g = gen;
      await tl.sleep(0.8);
      const kinds = ['batch', 'search', 'code'];
      let k = 0;
      for (;;) {
        if (g !== gen) return;
        if (tl.time - lastUser > 7 && !busy) {
          void act(kinds[k++ % kinds.length]!);
        }
        await tl.sleep(2.2);
      }
    }

    return {
      group,
      nodes,
      enter() {
        gen++;
        busy = false;
        for (const n of nodes.values()) setState(n, null);
        status();
        void idle();
      },
      exit() {
        gen++;
        busy = false;
        group.children.filter((c) => c.userData.accent).forEach((c) => dropJob(c as Mesh));
        for (const n of nodes.values()) setState(n, null);
      },
      action(id) {
        void act(id);
      },
      update(dt) {
        if (ringT >= 0) {
          ringT += dt;
          const t = ringT / 0.9;
          ring.scale.setScalar(1 + t * 5.2);
          ringMat.opacity = Math.max(0, 0.7 * (1 - t));
          ringMat.color.set(pal.cyan);
          if (t >= 1) ringT = -1;
        }
      },
    };
  }

  /* ── Trace ── */
  function buildTrace(): ModeRuntime {
    const group = new Group();
    const nodes = new Map<string, FlowNode>();
    const node = nodeFactory('trace', group, nodes);
    const spans = [
      { id: 'http', start: 0, dur: 100, depth: 0, accent: 'blue' as Accent, critical: true },
      { id: 'wf', start: 2, dur: 97, depth: 1, accent: 'blue' as Accent, critical: true },
      { id: 'agent', start: 5, dur: 40, depth: 2, accent: 'violet' as Accent, critical: false },
      { id: 'llm1', start: 7, dur: 9, depth: 3, accent: 'err' as Accent, critical: false },
      { id: 'llm2', start: 17, dur: 17, depth: 3, accent: 'violet' as Accent, critical: false },
      { id: 'tool', start: 35, dur: 8, depth: 3, accent: 'cyan' as Accent, critical: false },
      { id: 'wait', start: 47, dur: 38, depth: 2, accent: 'pink' as Accent, critical: true },
      { id: 'job', start: 86, dur: 12, depth: 2, accent: 'cyan' as Accent, critical: true },
      { id: 'mail', start: 88, dur: 9, depth: 3, accent: 'ok' as Accent, critical: true },
    ];
    const X0 = -5.2;
    const X1 = 5.2;
    const xOf = (t: number) => X0 + ((X1 - X0) * t) / 100;
    const lane = (i: number) => -2.5 + i * 0.6;
    const bars = spans.map((s, i) => {
      const w = (xOf(s.start + s.dur) - xOf(s.start)) || 0.1;
      const h = 0.18 + (3 - s.depth) * 0.12;
      const n = node(s.id, [xOf(s.start) + w / 2, 0, lane(i)], [w, h, 0.46]);
      // Bars grow from their start; keep the geometry's left edge pinned.
      n.mesh.geometry.translate(w / 2, 0, 0);
      n.mesh.position.x = xOf(s.start);
      n.mesh.scale.x = 1;
      n.tint = true;
      return { s, n, w };
    });
    // Time axis ticks.
    const tickGeo = new BoxGeometry(0.02, 0.02, 5.4);
    disposables.push(tickGeo);
    for (let t = 0; t <= 100; t += 10) {
      const m = new Mesh(tickGeo, edgeMatShared());
      m.position.set(xOf(t), 0.01, -0.3);
      group.add(m);
    }
    // Playhead
    const headPlaneMat = new MeshBasicMaterial({ color: pal.cyan, transparent: true, opacity: 0, depthWrite: false });
    const headPlane = new Mesh(new PlaneGeometry(1, 1), headPlaneMat);
    headPlane.rotation.y = Math.PI / 2;
    headPlane.scale.set(5.6, 1.2, 1);
    headPlane.position.z = -0.3;
    headPlane.position.y = 0.6;
    group.add(headPlane);
    disposables.push(headPlaneMat);

    let gen = 0;
    let playT = -1;
    let busy = false;
    const status = () => opts.onStatus?.({ mode: 'trace', busy });

    function edgeMatShared() {
      const m = new MeshStandardMaterial({ color: pal.edge });
      edgeMats.push(m);
      disposables.push(m);
      return m;
    }

    const showAll = () => {
      for (const b of bars) {
        b.n.mesh.scale.x = 1;
        b.n.dim = false;
        setState(b.n, b.s.accent, 0.45);
      }
    };

    async function replay() {
      const g = ++gen;
      busy = true;
      status();
      for (const b of bars) {
        b.n.mesh.scale.x = 0.001;
        setState(b.n, null);
        b.n.dim = true;
      }
      emit('trace 4bf92f… started: POST /api/refunds', 'info');
      playT = 0;
      const announced = new Set<string>();
      while (playT >= 0 && playT < 100) {
        await tl.sleep(1 / 60);
        if (g !== gen) return;
        for (const b of bars) {
          if (playT >= b.s.start && !announced.has(b.s.id)) {
            announced.add(b.s.id);
            setState(b.n, b.s.accent, 1, true);
            b.n.dim = false;
            const label = MODE_LABELS.get(`trace:${b.s.id}`) ?? b.s.id;
            if (b.s.depth > 0) emit(`span ${label}`, b.s.accent === 'err' ? 'err' : 'muted');
          }
          const p = Math.max(0, Math.min(1, (playT - b.s.start) / b.s.dur));
          b.n.mesh.scale.x = Math.max(0.001, p);
          if (p >= 1 && b.n.pulse) setState(b.n, b.s.accent, 0.45);
        }
      }
      playT = -1;
      showAll();
      emit('trace complete: 9 spans, 1 failed model attempt recovered by fallback', 'ok');
      busy = false;
      status();
    }

    function critical() {
      gen++;
      playT = -1;
      for (const b of bars) {
        b.n.mesh.scale.x = 1;
        setState(b.n, b.s.critical ? b.s.accent : null, b.s.critical ? 1 : 0);
        b.n.dim = !b.s.critical;
        b.n.mesh.position.y = b.n.mesh.userData.baseY + (b.s.critical ? 0.18 : 0);
      }
      emit('critical path: request → workflow → await approval → send_email → smtp', 'info');
      busy = false;
      status();
    }

    for (const b of bars) b.n.mesh.userData.baseY = b.n.mesh.position.y;

    return {
      group,
      nodes,
      enter() {
        gen++;
        for (const b of bars) b.n.mesh.position.y = b.n.mesh.userData.baseY;
        void replay();
      },
      exit() {
        gen++;
        playT = -1;
        busy = false;
        for (const b of bars) b.n.mesh.position.y = b.n.mesh.userData.baseY;
      },
      action(id) {
        for (const b of bars) {
          b.n.mesh.position.y = b.n.mesh.userData.baseY;
          b.n.dim = false;
        }
        if (id === 'trace') void replay();
        if (id === 'critical') critical();
      },
      update(dt) {
        if (playT >= 0) {
          playT += dt * 34;
          headPlane.position.x = xOf(Math.min(100, playT));
          headPlaneMat.opacity = dark ? 0.12 : 0.08;
          headPlaneMat.color.set(pal.cyan);
        } else {
          headPlaneMat.opacity = damp(headPlaneMat.opacity, 0, 6, dt);
        }
      },
    };
  }

  /* ── FACTORY ── */

  let factoryExec: FactoryExecId = 'pipeline';
  let factoryDelivery: FactoryDeliveryId = 'tiered';
  let onFactoryConfigChange: (() => void) | null = null;

  function buildFactory(): ModeRuntime {
    const group = new Group();
    const nodes = new Map<string, FlowNode>();
    const node = (id: string, pos: [number, number, number], size: [number, number, number]) => {
      const n = makeNode(group, id, pos, size);
      nodes.set(id, n);
      return n;
    };

    const N = {
      intake: node('intake', [-5.1, 0, 0], [1.28, 0.44, 0.98]),
      lead: node('lead', [-2.95, 0, 0], [1.34, 0.56, 1.04]),
      workerA: node('workerA', [-0.65, 0, -1.55], [1.28, 0.44, 0.9]),
      workerB: node('workerB', [-0.65, 0, 0], [1.28, 0.44, 0.9]),
      workerC: node('workerC', [-0.65, 0, 1.55], [1.28, 0.44, 0.9]),
      qa: node('qa', [1.55, 0, 0], [1.34, 0.58, 1.04]),
      gate: node('gate', [3.4, 0, -1.15], [1.3, 0.48, 0.94]),
      meta: node('meta', [3.4, 0, 1.25], [1.3, 0.42, 0.92]),
      ship: node('ship', [5.15, 0, 0], [1.28, 0.52, 0.98]),
    };
    type K = keyof typeof N;

    const port = (k: K, side: 1 | -1) => {
      const n = N[k];
      return new Vector3(n.mesh.position.x + side * 0.66, 0.2, n.mesh.position.z);
    };
    const centerTop = (k: K) => {
      const n = N[k];
      return new Vector3(n.mesh.position.x, n.top + 0.05, n.mesh.position.z);
    };

    const edges = new Map<string, ReturnType<typeof makeEdge>>();
    const link = (a: K, b: K, lift = 0.35) => edges.set(`${a}>${b}`, makeEdge(group, port(a, 1), port(b, -1), lift));
    link('intake', 'lead');
    link('lead', 'workerA', 0.4);
    link('lead', 'workerB', 0.3);
    link('lead', 'workerC', 0.4);
    edges.set('workerA>workerB', makeEdge(group, centerTop('workerA'), centerTop('workerB'), 0.45));
    edges.set('workerB>workerC', makeEdge(group, centerTop('workerB'), centerTop('workerC'), 0.45));
    link('workerA', 'qa', 0.4);
    link('workerB', 'qa', 0.3);
    link('workerC', 'qa', 0.4);
    link('qa', 'gate', 0.35);
    link('gate', 'ship', 0.35);
    edges.set('ship>meta', makeEdge(group, centerTop('ship'), centerTop('meta'), 0.55));
    edges.set('meta>lead', makeEdge(group, centerTop('meta'), centerTop('lead'), 1.65));

    let gen = 0;
    let awaiting: ((ok: boolean) => void) | null = null;
    let busy = false;
    let missions = 0;
    let receipts = 0;
    let merged = 0;
    let debtLines = 0;
    const pulses: Mesh[] = [];

    const syncLabels = () => {
      const defs = getFactoryNodes(factoryExec, factoryDelivery);
      for (const d of defs) {
        const fn = nodes.get(d.id);
        if (fn) fn.labelText.textContent = d.label;
      }
    };

    const status = () => {
      const stats =
        factoryDelivery === 'dark'
          ? [
              { label: 'missions', value: missions },
              { label: 'receipts', value: receipts },
              { label: 'debt lines', value: debtLines },
            ]
          : [
              { label: 'missions', value: missions },
              { label: 'receipts', value: receipts },
              { label: 'merged', value: merged },
            ];
      opts.onStatus?.({ mode: 'factory', awaiting: !!awaiting, busy, stats });
    };

    async function pulse(a: K, b: K, accent: Accent = 'cyan', reverse = false, dur = 0.42) {
      const key = `${a}>${b}`;
      const e = edges.get(key);
      if (!e) return;
      const m = makeJob(group, accent);
      m.scale.setScalar(0.58);
      pulses.push(m);
      e.mat.emissive.set(color(accent));
      e.mat.emissiveIntensity = dark ? 0.8 : 0.42;
      await tl.move(m, reverse ? reverseCurve(e.curve) : e.curve, dur);
      dropJob(m);
      e.mat.emissiveIntensity = 0.2;
    }

    async function step(k: K, dur: number, g: number, accent: Accent = 'cyan', endAccent: Accent = 'ok') {
      setState(N[k], accent, 1, true);
      await tl.sleep(dur);
      if (g !== gen) throw new Error('stale');
      setState(N[k], endAccent, 0.55);
    }

    function reset() {
      for (const n of Object.values(N)) setState(n, null);
      for (const e of edges.values()) e.mat.emissive.set(0);
      for (const p of pulses.splice(0)) dropJob(p);
    }

    async function runExecution(g: number) {
      if (factoryExec === 'pipeline') {
        emit('work order GF-42 started · mode=pipeline (isolated worktree)', 'info');
        await step('intake', 0.35, g);
        await pulse('intake', 'lead');
        emit('SA planner: 3 steps across 2 files', 'muted');
        await step('lead', 0.55, g);
        await pulse('lead', 'workerA');
        emit('dev agent implementing changes in worktree', 'info');
        await step('workerA', 0.65, g);
        await pulse('workerA', 'workerB');
        emit('acceptance validator checking every criterion', 'muted');
        await step('workerB', 0.55, g);
        await pulse('workerB', 'workerC');
        emit('critic reviewing code standards & policy', 'muted');
        await step('workerC', 0.5, g);
        await pulse('workerC', 'qa');
      } else if (factoryExec === 'loop') {
        emit('work order GF-42 started · mode=loop (Agent Harness active)', 'info');
        await step('intake', 0.3, g);
        await pulse('intake', 'lead');
        emit('harness initialized: budgets, scratchpad & stall guard', 'muted');
        await step('lead', 0.45, g, 'violet', 'ok');
        await pulse('lead', 'workerA');
        emit('loop iter 1: edit → running back-pressure checks', 'info');
        await step('workerA', 0.45, g);
        await pulse('workerA', 'workerB');
        setState(N.workerB, 'warn', 1, true);
        await tl.sleep(0.45);
        if (g !== gen) throw new Error('stale');
        emit('back-pressure: 1 test failed → feeding output back to loop', 'warn');
        await pulse('workerA', 'workerB', 'warn', true, 0.35);
        emit('loop iter 2: patched failure → back-pressure checks green', 'ok');
        await step('workerA', 0.45, g);
        await pulse('workerA', 'workerB', 'ok');
        await step('workerB', 0.4, g, 'ok', 'ok');
        await pulse('workerB', 'workerC', 'ok');
        await step('workerC', 0.35, g, 'cyan', 'ok');
        await pulse('workerC', 'qa', 'ok');
      } else if (factoryExec === 'swarm') {
        emit('work order GF-42 started · mode=swarm (SwarmBoard)', 'info');
        await step('intake', 0.3, g);
        await pulse('intake', 'lead', 'violet');
        await step('lead', 0.4, g, 'violet', 'ok');
        emit('SwarmBoard fanning out explorer + architect peers in parallel', 'info');
        await Promise.all([pulse('lead', 'workerA', 'cyan'), pulse('lead', 'workerB', 'violet')]);
        await Promise.all([step('workerA', 0.65, g, 'cyan'), step('workerB', 0.75, g, 'violet')]);
        emit('peers debating proposals & voting on SwarmBoard (consensus 2/2)', 'muted');
        await Promise.all([pulse('lead', 'workerA', 'ok', true, 0.38), pulse('lead', 'workerB', 'ok', true, 0.38)]);
        setState(N.lead, 'ok', 0.9, false);
        await pulse('lead', 'workerC', 'ok');
        emit('implementer peer claimed winning proposal (serialized write)', 'info');
        await step('workerC', 0.6, g);
        await pulse('workerC', 'qa');
      } else if (factoryExec === 'foreman') {
        emit('work order GF-42 started · mode=foreman (specialist DAG)', 'info');
        await step('intake', 0.3, g);
        await pulse('intake', 'lead', 'warn');
        emit('Foreman decomposed spec into 3-step specialist DAG', 'info');
        await step('lead', 0.5, g, 'warn', 'ok');
        await pulse('lead', 'workerA', 'cyan');
        emit('triage specialist scoped packages → handoff to dev+qa', 'muted');
        await step('workerA', 0.5, g);
        await pulse('workerA', 'workerB', 'cyan');
        emit('dev + qa specialists built fix & tests', 'info');
        await step('workerB', 0.6, g);
        await pulse('workerB', 'workerC', 'violet');
        emit('security specialist audited diff → handoff passed', 'ok');
        await step('workerC', 0.5, g, 'violet', 'ok');
        await pulse('workerC', 'qa', 'ok');
      } else {
        emit('CI failure alert received (main · TestPayments) → ingesting', 'err');
        setState(N.intake, 'err', 1, true);
        await tl.sleep(0.45);
        if (g !== gen) throw new Error('stale');
        setState(N.intake, 'warn', 0.6);
        await pulse('intake', 'lead', 'warn');
        emit('trigger rule matched · fingerprint deduplicated → auto-starting loop', 'info');
        await step('lead', 0.45, g, 'warn', 'ok');
        await pulse('lead', 'workerA', 'cyan');
        emit('self-healing loop reading stack trace & patching bug', 'info');
        await step('workerA', 0.55, g);
        await pulse('workerA', 'workerB', 'cyan');
        emit('harness back-pressure: TestPayments green', 'ok');
        await step('workerB', 0.45, g, 'ok', 'ok');
        await pulse('workerB', 'workerC', 'ok');
        await step('workerC', 0.35, g, 'cyan', 'ok');
        await pulse('workerC', 'qa', 'ok');
      }
    }

    async function run(failOnce = false) {
      const g = ++gen;
      busy = true;
      awaiting = null;
      syncLabels();
      reset();
      missions++;
      status();
      try {
        await runExecution(g);
        if (g !== gen) return;

        if (failOnce) {
          setState(N.qa, 'err', 1, true);
          emit('QA gate: go test failed on attempt 1/3 (receipt=fail)', 'err');
          await tl.sleep(0.65);
          if (g !== gen) return;
          await pulse('workerA', 'qa', 'warn', true, 0.45);
          emit('Fixer retrying with QA failure output (attempt 2/3)', 'warn');
          await step('workerA', 0.6, g, 'warn', 'ok');
          await pulse('workerA', 'qa', 'cyan');
        }

        setState(N.qa, 'cyan', 1, true);
        await tl.sleep(0.55);
        if (g !== gen) return;
        setState(N.qa, 'ok', 0.8);
        receipts++;
        status();
        emit('QA gate passed · Ed25519 receipt signed for head 9f3c1a8', 'ok');
        await pulse('qa', 'gate', 'ok');
        if (g !== gen) return;

        if (factoryDelivery === 'pr' || factoryDelivery === 'release') {
          setState(N.gate, 'violet', 1, true);
          emit(
            factoryDelivery === 'pr'
              ? 'PR Factory: PR #42 open with receipt · awaiting human approval'
              : 'Release Factory: assembled on release/GF-R1 · awaiting batch approval',
            'info',
          );
          const ok = await new Promise<boolean>((resolve) => {
            awaiting = resolve;
            status();
          });
          awaiting = null;
          status();
          if (g !== gen) return;
          if (ok) {
            setState(N.gate, 'ok', 0.6);
            emit(factoryDelivery === 'pr' ? 'approved by alice · merging PR #42 at exact head' : 'release/GF-R1 approved by alice · promoting to main', 'ok');
            await pulse('gate', 'ship', 'ok');
            await step('ship', 0.45, g, 'ok', 'ok');
            merged++;
            status();
            emit(factoryDelivery === 'pr' ? 'PR #42 merged to main' : 'release/GF-R1 promoted to main', 'ok');
          } else {
            setState(N.gate, 'err', 1);
            emit('changes requested by reviewer · returning mission to Fixer', 'warn');
            await pulse('workerA', 'qa', 'warn', true, 0.45);
            setState(N.workerA, 'warn', 0.7);
          }
        } else if (factoryDelivery === 'fleet') {
          emit('FleetPolicy verified: 4 files, +82/-19 lines, label=refactor ≤ limits', 'info');
          await step('gate', 0.45, g, 'cyan', 'ok');
          await pulse('gate', 'ship', 'ok');
          await step('ship', 0.45, g, 'ok', 'ok');
          merged++;
          status();
          emit('Fleet Factory: zero-human auto_merge to main', 'ok');
        } else if (factoryDelivery === 'dark') {
          emit('Dark Factory: acknowledge_risk=true · verified receipt auto-shipping', 'warn');
          await step('gate', 0.35, g, 'warn', 'ok');
          await pulse('gate', 'ship', 'ok');
          await step('ship', 0.4, g, 'ok', 'ok');
          merged++;
          debtLines += 142;
          status();
          await pulse('ship', 'meta', 'warn');
          setState(N.meta, 'warn', 0.85, false);
          emit(`Dark Factory merged · comprehension debt now ${debtLines} unreviewed lines`, 'warn');
        } else {
          emit('tiered merge decision: t1 + verified receipt → auto_merge', 'info');
          await step('gate', 0.4, g, 'ok', 'ok');
          await pulse('gate', 'ship', 'ok');
          await step('ship', 0.45, g, 'ok', 'ok');
          merged++;
          status();
          emit('merged to main at exact receipt head 9f3c1a8', 'ok');
        }
      } catch {
        return;
      }
      busy = false;
      status();
    }

    async function improve() {
      const g = ++gen;
      busy = true;
      awaiting = null;
      status();
      try {
        emit('Self-Improving meta-agent analyzing mission telemetry…', 'info');
        await pulse('ship', 'meta', 'violet');
        await step('meta', 0.65, g, 'violet', 'ok');
        emit('meta-agent proposed harness tuning (rollback snapshot saved)', 'ok');
        await pulse('meta', 'lead', 'violet', false, 0.65);
        setState(N.lead, 'violet', 0.85);
        await tl.sleep(0.5);
        if (g !== gen) return;
        setState(N.lead, 'ok', 0.5);
        emit('optimization applied to project settings', 'ok');
      } catch {
        return;
      }
      busy = false;
      status();
    }

    onFactoryConfigChange = () => {
      syncLabels();
      if (mode === 'factory') {
        gen++;
        awaiting = null;
        busy = false;
        tl.clear();
        void run(false);
      }
    };

    return {
      group,
      nodes,
      enter() {
        syncLabels();
        reset();
        void run(false);
      },
      exit() {
        gen++;
        awaiting = null;
        busy = false;
        reset();
      },
      action(id) {
        if (id === 'run') void run(false);
        if (id === 'qa_fail') void run(true);
        if (id === 'improve') void improve();
        if ((id === 'approve' || id === 'reject') && awaiting) awaiting(id === 'approve');
      },
      update() {},
    };
  }

  const modes: Record<ModeId, ModeRuntime> = {
    queue: buildQueue(),
    workflow: buildWorkflow(),
    mcp: buildMcp(),
    trace: buildTrace(),
    factory: buildFactory(),
  };
  for (const m of Object.values(modes)) {
    m.group.visible = false;
    world.add(m.group);
  }

  /* ───────────── theme ───────────── */

  const applyTheme = () => {
    pal = dark ? PALETTE.dark : PALETTE.light;
    dotsMat.color.set(pal.dots);
    for (const m of shadowMats) m.opacity = pal.shadow;
    for (const m of edgeMats) m.color.set(pal.edge);
    hemi.intensity = dark ? 1.2 : 1.7;
    hemi.groundColor.set(dark ? 0x22263a : 0x9aa0b8);
    for (const m of Object.values(modes)) {
      for (const n of m.nodes.values()) {
        n.mat.color.set(pal.slab);
        if (n.accent) n.dot.style.backgroundColor = color(n.accent);
      }
      m.group.traverse((o) => {
        const acc = o.userData.accent as Accent | undefined;
        if (acc && (o as Mesh).isMesh) recolorJob(o as Mesh, acc);
      });
    }
  };
  applyTheme();
  const stopTheme = onThemeChange((d) => {
    dark = d;
    applyTheme();
  });

  /* ───────────── camera + orbit ───────────── */

  let width = 1;
  let height = 1;
  const orbit = { yaw: -0.18, pitch: 0.72, tyaw: -0.18, tpitch: 0.72, dist: 16, restPitch: 0.72, restYaw: -0.18 };
  // On tall, narrow stages (phones) the flow runs top to bottom instead of left to right.
  let portrait = false;
  const layout = () => {
    renderer.setSize(width, height, false);
    camera.aspect = width / height;
    portrait = camera.aspect < 1.05;
    const turn = portrait && mode !== 'trace';
    world.rotation.y = turn ? -Math.PI / 2 : 0;
    const vfov = (camera.fov * Math.PI) / 180;
    const hfov = 2 * Math.atan(Math.tan(vfov / 2) * camera.aspect);
    const fitW = (turn ? 4.1 : 5.9) / Math.tan(hfov / 2);
    const fitH = (turn ? 4.6 : 3.2) / Math.tan(vfov / 2);
    orbit.dist = Math.max(fitW, fitH) + (turn ? 0.4 : 1.2);
    const pitch = turn ? 0.98 : 0.72;
    const yaw = turn ? 0 : -0.18;
    if (orbit.tpitch === orbit.restPitch) orbit.tpitch = pitch;
    if (orbit.tyaw === orbit.restYaw) orbit.tyaw = yaw;
    orbit.restPitch = pitch;
    orbit.restYaw = yaw;
    camera.updateProjectionMatrix();
  };
  const placeCamera = () => {
    const { yaw, pitch, dist } = orbit;
    camera.position.set(Math.sin(yaw) * Math.cos(pitch) * dist, Math.sin(pitch) * dist, Math.cos(yaw) * Math.cos(pitch) * dist);
    camera.lookAt(0, 0.1, 0.25);
  };
  const stopSize = observeSize(container, (w, h) => {
    width = w;
    height = h;
    layout();
    loop.kick();
  });

  // Drag to orbit (horizontal drags only on touch, so the page still scrolls).
  let drag: { x: number; y: number; moved: boolean; id: number } | null = null;
  const raycaster = new Raycaster();
  const ndc = new Vector2();
  let hoverId: string | null = null;
  let pointerIn = false;
  let px = 0;
  let py = 0;

  const pick = (clientX: number, clientY: number) => {
    const r = canvas.getBoundingClientRect();
    ndc.set(((clientX - r.left) / r.width) * 2 - 1, -((clientY - r.top) / r.height) * 2 + 1);
    raycaster.setFromCamera(ndc, camera);
    const meshes = [...modes[mode].nodes.values()].map((n) => n.mesh);
    const hit = raycaster.intersectObjects(meshes, false)[0];
    return (hit?.object.userData.nodeId as string | undefined) ?? null;
  };

  const onDown = (e: PointerEvent) => {
    drag = { x: e.clientX, y: e.clientY, moved: false, id: e.pointerId };
  };
  const onMove = (e: PointerEvent) => {
    pointerIn = true;
    const r = canvas.getBoundingClientRect();
    px = e.clientX - r.left;
    py = e.clientY - r.top;
    if (drag && drag.id === e.pointerId) {
      const dx = e.clientX - drag.x;
      const dy = e.clientY - drag.y;
      if (!drag.moved && Math.hypot(dx, dy) > 5) {
        drag.moved = true;
        canvas.setPointerCapture(e.pointerId);
      }
      if (drag.moved) {
        orbit.tyaw = clamp(orbit.tyaw - dx * 0.006, -0.85, 0.85);
        if (e.pointerType !== 'touch') orbit.tpitch = clamp(orbit.tpitch + dy * 0.004, 0.32, 1.15);
        drag.x = e.clientX;
        drag.y = e.clientY;
      }
      return;
    }
    const id = pick(e.clientX, e.clientY);
    if (id !== hoverId) {
      hoverId = id;
      canvas.style.cursor = id ? 'pointer' : 'grab';
    }
    opts.onHover?.(id, px, py);
  };
  const onUp = (e: PointerEvent) => {
    if (drag && !drag.moved) {
      const id = pick(e.clientX, e.clientY);
      if (id) {
        opts.onSelect?.(id);
        // Clicking a node also pokes the system.
        if (mode === 'queue' && id === 'producer') api.action('send');
        if (mode === 'workflow' && id === 'trigger') api.action('run');
        if (mode === 'mcp' && id === 'hub') api.action('batch');
        if (mode === 'trace' && id === 'http') api.action('trace');
        if (mode === 'factory' && id === 'intake') api.action('run');
        if (mode === 'factory' && id === 'meta') api.action('improve');
      }
    }
    if (drag?.moved && canvas.hasPointerCapture(e.pointerId)) canvas.releasePointerCapture(e.pointerId);
    drag = null;
  };
  const onLeave = () => {
    pointerIn = false;
    hoverId = null;
    opts.onHover?.(null, 0, 0);
  };
  canvas.addEventListener('pointerdown', onDown);
  canvas.addEventListener('pointermove', onMove);
  canvas.addEventListener('pointerup', onUp);
  canvas.addEventListener('pointercancel', onUp);
  canvas.addEventListener('pointerleave', onLeave);
  canvas.style.cursor = 'grab';

  /* ───────────── loop ───────────── */

  let mode: ModeId = 'queue';
  let enterT = 0;
  let highlightId: string | null = null;
  const proj = new Vector3();
  const tint = new Color();

  const frame = (dt: number) => {
    tl.tick(dt);
    // Idle sway so the scene feels alive.
    const sway = drag || pointerIn ? 0 : Math.sin(tl.time * 0.25) * 0.05;
    orbit.yaw = damp(orbit.yaw, orbit.tyaw + sway, 6, dt);
    orbit.pitch = damp(orbit.pitch, orbit.tpitch, 6, dt);
    placeCamera();

    const rt = modes[mode];
    enterT = Math.min(1, enterT + dt * 2.2);
    const e = 1 - Math.pow(1 - enterT, 3);
    rt.group.position.y = (1 - e) * -0.6;
    rt.group.scale.setScalar(0.94 + e * 0.06);
    rt.update(dt);
    rt.group.updateMatrixWorld();

    for (const n of rt.nodes.values()) {
      const target = n.highlighted ? Math.max(n.glowTarget, 0.6) : n.glowTarget;
      const pulse = n.pulse ? 0.65 + 0.35 * Math.sin(tl.time * 7) : 1;
      n.glow = damp(n.glow, target * pulse, 10, dt);
      const accent = n.accent ?? (n.highlighted ? 'blue' : null);
      if (accent) n.mat.emissive.set(color(accent));
      n.mat.emissiveIntensity = n.glow * (dark ? 0.42 : 0.3);
      if (!accent) n.mat.emissive.set(0);
      if (n.tint) {
        n.mat.color.set(pal.slab);
        if (n.accent) n.mat.color.lerp(tint.set(color(n.accent)), dark ? 0.55 : 0.45);
        n.mesh.visible = n.mesh.scale.x > 0.01;
      }

      // Label follows the node's top-left in screen space.
      const box = n.mesh;
      const lift = box.position.y - (box.userData.restY as number);
      proj.set(box.position.x + (mode === 'trace' ? 0.05 : 0), n.top + lift + 0.12, box.position.z);
      rt.group.localToWorld(proj).project(camera);
      const sx = (proj.x * 0.5 + 0.5) * width;
      const sy = (-proj.y * 0.5 + 0.5) * height;
      const tx = mode === 'trace' ? sx : sx - n.label.offsetWidth / 2;
      n.label.style.transform = `translate3d(${tx.toFixed(1)}px, ${(sy - 22).toFixed(1)}px, 0)`;
      n.label.style.opacity = String(Math.min(1, e * 1.2) * (n.dim ? 0.35 : 1));
      n.label.style.borderColor = n.highlighted ? 'var(--color-fd-primary)' : '';
    }
    renderer.render(scene, camera);
  };
  const loop = runWhileVisible(container, frame);

  const showLabels = (m: ModeId, on: boolean) => {
    for (const n of modes[m].nodes.values()) {
      n.label.style.display = on ? '' : 'none';
      if (!on) n.label.style.opacity = '0';
    }
  };

  const api: FlowScene = {
    setMode(next) {
      if (next === mode && modes[mode].group.visible) return;
      const prev = modes[mode];
      prev.exit();
      prev.group.visible = false;
      showLabels(mode, false);
      tl.clear();
      mode = next;
      enterT = 0;
      for (const m of Object.keys(modes) as ModeId[]) if (m !== next) showLabels(m, false);
      showLabels(next, true);
      modes[next].group.visible = true;
      layout();
      modes[next].enter();
      loop.kick();
    },
    setFactoryConfig(exec, delivery) {
      if (exec === factoryExec && delivery === factoryDelivery) return;
      factoryExec = exec;
      factoryDelivery = delivery;
      onFactoryConfigChange?.();
      loop.kick();
    },
    action(id) {
      lastUser = tl.time;
      modes[mode].action(id);
      loop.kick();
    },
    highlight(id) {
      if (highlightId === id) return;
      highlightId = id;
      for (const n of modes[mode].nodes.values()) n.highlighted = n.mesh.userData.nodeId === id;
    },
    dispose() {
      loop.dispose();
      stopSize();
      stopTheme();
      tl.clear();
      canvas.removeEventListener('pointerdown', onDown);
      canvas.removeEventListener('pointermove', onMove);
      canvas.removeEventListener('pointerup', onUp);
      canvas.removeEventListener('pointercancel', onUp);
      canvas.removeEventListener('pointerleave', onLeave);
      for (const m of Object.values(modes)) {
        m.exit();
        for (const n of m.nodes.values()) n.label.remove();
      }
      for (const d of disposables) d.dispose();
      renderer.dispose();
    },
  };

  // Start hidden; the shell calls setMode() with the selected tab.
  for (const m of Object.keys(modes) as ModeId[]) showLabels(m, false);
  modes.queue.group.visible = false;
  mode = 'queue';
  return api;
}

/* ───────────────────────── helpers ───────────────────────── */

function clamp(v: number, lo: number, hi: number) {
  return Math.max(lo, Math.min(hi, v));
}

function reverseCurve(c: Curve<Vector3>): Curve<Vector3> {
  return { getPoint: (t: number, target?: Vector3) => c.getPoint(1 - t, target) } as Curve<Vector3>;
}

function radialTexture() {
  const c = document.createElement('canvas');
  c.width = c.height = 128;
  const g = c.getContext('2d')!;
  const grd = g.createRadialGradient(64, 64, 0, 64, 64, 64);
  grd.addColorStop(0, 'rgba(255,255,255,1)');
  grd.addColorStop(0.55, 'rgba(255,255,255,0.35)');
  grd.addColorStop(1, 'rgba(255,255,255,0)');
  g.fillStyle = grd;
  g.fillRect(0, 0, 128, 128);
  return new CanvasTexture(c);
}

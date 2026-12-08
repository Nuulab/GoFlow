/**
 * Component styles. Every color, radius and font is a CSS custom property on
 * :host, so hosts can theme the components from outside the shadow root:
 *
 *   goflow-workflow-editor { --gf-accent: #7c3aed; --gf-radius: 10px; }
 *
 * theme="light" | "dark" | "auto" (default: follows prefers-color-scheme).
 */
export const css = /* css */ `
:host {
  --gf-font: "Geist", "Geist Variable", ui-sans-serif, system-ui, -apple-system, "Segoe UI", sans-serif;
  --gf-mono: "Geist Mono", "Geist Mono Variable", ui-monospace, "SF Mono", Menlo, monospace;
  --gf-bg: #ffffff;
  --gf-canvas: #fafafa;
  --gf-dot: #dcdce0;
  --gf-surface: #ffffff;
  --gf-surface-2: #f4f4f5;
  --gf-surface-3: #e4e4e7;
  --gf-fg: #09090b;
  --gf-muted: #52525b;
  --gf-subtle: #71717a;
  --gf-border: #e4e4e7;
  --gf-border-strong: #d4d4d8;
  --gf-edge: #a1a1aa;
  --gf-accent: #3e63dd;
  --gf-accent-fg: #ffffff;
  --gf-accent-text: #3451c7;
  --gf-accent-subtle: #eef2fd;
  --gf-success: #15803d;
  --gf-success-text: #15803d;
  --gf-success-subtle: #ecfdf3;
  --gf-warn: #d97706;
  --gf-warn-text: #a9480a;
  --gf-warn-subtle: #fff7e6;
  --gf-danger: #dc2626;
  --gf-danger-text: #b91c1c;
  --gf-danger-subtle: #fef1f1;
  --gf-cat-1: #3e63dd; --gf-cat-2: #0e7490; --gf-cat-3: #15803d; --gf-cat-4: #b45309;
  --gf-cat-5: #c2410c; --gf-cat-6: #be185d; --gf-cat-7: #7c3aed; --gf-cat-8: #64748b;
  --gf-radius: 6px;
  --gf-node-radius: 10px;
  --gf-shadow-1: 0 1px 2px rgb(9 9 11 / 0.06), 0 4px 12px rgb(9 9 11 / 0.06);
  --gf-shadow-2: 0 12px 40px rgb(9 9 11 / 0.16), 0 2px 6px rgb(9 9 11 / 0.06);
  --gf-overlay: rgb(9 9 11 / 0.36);
  --gf-ease: cubic-bezier(0.2, 0, 0, 1);
  --gf-fast: 120ms;
  --gf-base: 180ms;
  --gf-height: 640px;
  display: block;
  position: relative;
  height: var(--gf-height);
  min-height: 320px;
  color: var(--gf-fg);
  background: var(--gf-bg);
  font-family: var(--gf-font);
  font-size: 13px;
  line-height: 20px;
  -webkit-font-smoothing: antialiased;
  border: 1px solid var(--gf-border);
  border-radius: calc(var(--gf-radius) + 4px);
  overflow: hidden;
  contain: content;
  color-scheme: light;
}
:host([theme="dark"]) { color-scheme: dark; }
:host([theme="dark"]), :host(.gf-dark) {
  --gf-bg: #09090b; --gf-canvas: #0c0c0e; --gf-dot: #222227;
  --gf-surface: #111114; --gf-surface-2: #1c1c20; --gf-surface-3: #27272c;
  --gf-fg: #fafafa; --gf-muted: #a1a1aa; --gf-subtle: #8a8a93;
  --gf-border: #26262b; --gf-border-strong: #34343a; --gf-edge: #52525b;
  --gf-accent-text: #9db1f5; --gf-accent-subtle: #151b33;
  --gf-success: #16a34a; --gf-success-text: #4ade80; --gf-success-subtle: #0e2216;
  --gf-warn: #f59e0b; --gf-warn-text: #fbbf24; --gf-warn-subtle: #261c08;
  --gf-danger-text: #f87171; --gf-danger-subtle: #2a1113;
  --gf-cat-1: #7b93ee; --gf-cat-2: #22b8cf; --gf-cat-3: #4ade80; --gf-cat-4: #f59e0b;
  --gf-cat-5: #fb923c; --gf-cat-6: #f472b6; --gf-cat-7: #a78bfa; --gf-cat-8: #94a3b8;
  --gf-shadow-1: none; --gf-shadow-2: 0 12px 40px rgb(0 0 0 / 0.55);
  --gf-overlay: rgb(0 0 0 / 0.6);
  color-scheme: dark;
}
@media (prefers-color-scheme: dark) {
  :host(:not([theme="light"]):not([theme="dark"])) {
    --gf-bg: #09090b; --gf-canvas: #0c0c0e; --gf-dot: #222227;
    --gf-surface: #111114; --gf-surface-2: #1c1c20; --gf-surface-3: #27272c;
    --gf-fg: #fafafa; --gf-muted: #a1a1aa; --gf-subtle: #8a8a93;
    --gf-border: #26262b; --gf-border-strong: #34343a; --gf-edge: #52525b;
    --gf-accent-text: #9db1f5; --gf-accent-subtle: #151b33;
    --gf-success: #16a34a; --gf-success-text: #4ade80; --gf-success-subtle: #0e2216;
    --gf-warn: #f59e0b; --gf-warn-text: #fbbf24; --gf-warn-subtle: #261c08;
    --gf-danger-text: #f87171; --gf-danger-subtle: #2a1113;
    --gf-cat-1: #7b93ee; --gf-cat-2: #22b8cf; --gf-cat-3: #4ade80; --gf-cat-4: #f59e0b;
    --gf-cat-5: #fb923c; --gf-cat-6: #f472b6; --gf-cat-7: #a78bfa; --gf-cat-8: #94a3b8;
    --gf-shadow-1: none; --gf-shadow-2: 0 12px 40px rgb(0 0 0 / 0.55);
    --gf-overlay: rgb(0 0 0 / 0.6);
    color-scheme: dark;
  }
}
:host([bare]) { border: 0; border-radius: 0; }
*, *::before, *::after { box-sizing: border-box; }
button, input, select, textarea { font: inherit; color: inherit; letter-spacing: inherit; }
button { cursor: pointer; }
[hidden] { display: none !important; }
.sr { position: absolute; width: 1px; height: 1px; padding: 0; margin: -1px; overflow: hidden; clip: rect(0 0 0 0); white-space: nowrap; border: 0; }
:focus { outline: none; }
:focus-visible { outline: 2px solid var(--gf-accent); outline-offset: 2px; border-radius: 4px; }
.mono { font-family: var(--gf-mono); font-size: 12px; }
.muted { color: var(--gf-muted); }
.subtle { color: var(--gf-subtle); }

/* ── app frame ─────────────────────────────────────────── */
.app { position: absolute; inset: 0; display: grid; grid-template-rows: auto 1fr; background: var(--gf-bg); }
.body { position: relative; display: flex; min-height: 0; }
.toolbar { display: flex; align-items: center; gap: 8px; height: 52px; padding: 0 12px; border-bottom: 1px solid var(--gf-border); background: var(--gf-surface); min-width: 0; }
.toolbar .grow { flex: 1; min-width: 8px; }
.title-input { min-width: 0; width: 100%; max-width: 360px; height: 32px; padding: 0 8px; margin-left: -4px; border: 1px solid transparent; border-radius: var(--gf-radius); background: transparent; font-size: 14px; font-weight: 600; text-overflow: ellipsis; }
.title-input:hover { border-color: var(--gf-border); }
.title-input:focus-visible { border-color: var(--gf-accent); outline: none; box-shadow: 0 0 0 3px var(--gf-accent-subtle); }
.savestate { display: inline-flex; align-items: center; gap: 6px; font-size: 12px; color: var(--gf-subtle); white-space: nowrap; }
.savestate .dot { width: 6px; height: 6px; border-radius: 50%; background: var(--gf-success); }
.savestate.dirty .dot { background: var(--gf-warn); }
.savestate.error { color: var(--gf-danger-text); }
.savestate.error .dot { background: var(--gf-danger); }
.savestate.saving .dot { background: var(--gf-accent); animation: gf-pulse 1s ease-in-out infinite; }

/* ── controls ──────────────────────────────────────────── */
.btn { display: inline-flex; align-items: center; justify-content: center; gap: 6px; height: 32px; padding: 0 12px; border-radius: var(--gf-radius); border: 1px solid var(--gf-border); background: var(--gf-surface); color: var(--gf-fg); font-size: 13px; font-weight: 500; white-space: nowrap; transition: background var(--gf-fast) var(--gf-ease), border-color var(--gf-fast) var(--gf-ease), color var(--gf-fast); }
.btn:hover:not(:disabled) { background: var(--gf-surface-2); border-color: var(--gf-border-strong); }
.btn:active:not(:disabled) { transform: translateY(0.5px); }
.btn:disabled { opacity: 0.45; cursor: not-allowed; }
.btn.primary { background: var(--gf-accent); border-color: var(--gf-accent); color: var(--gf-accent-fg); }
.btn.primary:hover:not(:disabled) { background: color-mix(in srgb, var(--gf-accent) 88%, black); border-color: transparent; }
.btn.ghost { border-color: transparent; background: transparent; }
.btn.ghost:hover:not(:disabled) { background: var(--gf-surface-2); }
.btn.danger { color: var(--gf-danger-text); }
.btn.danger:hover:not(:disabled) { background: var(--gf-danger-subtle); border-color: transparent; }
.btn.icon { width: 32px; padding: 0; }
.btn.sm { height: 26px; padding: 0 8px; font-size: 12px; }
.btn.sm.icon { width: 26px; padding: 0; }
.btn svg { flex: none; }
.btngroup { display: inline-flex; }
.btngroup .btn:not(:first-child) { border-top-left-radius: 0; border-bottom-left-radius: 0; margin-left: -1px; }
.btngroup .btn:not(:last-child) { border-top-right-radius: 0; border-bottom-right-radius: 0; }
.kbd { display: inline-flex; align-items: center; height: 18px; min-width: 18px; padding: 0 4px; border: 1px solid var(--gf-border); border-bottom-width: 2px; border-radius: 4px; font: 500 11px/1 var(--gf-mono); color: var(--gf-muted); background: var(--gf-surface); }

.switch { position: relative; display: inline-flex; align-items: center; gap: 8px; font-size: 12px; font-weight: 500; color: var(--gf-muted); cursor: pointer; user-select: none; white-space: nowrap; }
.switch input { position: absolute; opacity: 0; width: 1px; height: 1px; }
.switch .track { position: relative; width: 30px; height: 18px; border-radius: 9px; background: var(--gf-surface-3); transition: background var(--gf-base) var(--gf-ease); }
.switch .track::after { content: ""; position: absolute; top: 2px; left: 2px; width: 14px; height: 14px; border-radius: 50%; background: #fff; box-shadow: 0 1px 2px rgb(0 0 0 / 0.25); transition: transform var(--gf-base) var(--gf-ease); }
.switch input:checked + .track { background: var(--gf-success); }
.switch input:checked + .track::after { transform: translateX(12px); }
.switch input:focus-visible + .track { outline: 2px solid var(--gf-accent); outline-offset: 2px; }
.switch.on { color: var(--gf-success-text); }

.field { display: grid; gap: 6px; margin-bottom: 14px; }
.field > label, .field-label { display: flex; align-items: center; gap: 6px; font-size: 12px; font-weight: 500; color: var(--gf-fg); }
.field-label .req { color: var(--gf-danger-text); }
.field-label .type { margin-left: auto; font: 11px var(--gf-mono); color: var(--gf-subtle); }
.hint { font-size: 12px; line-height: 16px; color: var(--gf-subtle); }
.ferr { display: flex; gap: 6px; align-items: flex-start; font-size: 12px; line-height: 16px; color: var(--gf-danger-text); }
.fwarn { display: flex; gap: 6px; align-items: flex-start; font-size: 12px; line-height: 16px; color: var(--gf-warn-text); }
.input, .select, .textarea { width: 100%; min-height: 32px; padding: 5px 10px; border: 1px solid var(--gf-border-strong); border-radius: var(--gf-radius); background: var(--gf-surface); font-size: 13px; transition: border-color var(--gf-fast), box-shadow var(--gf-fast); }
.textarea { min-height: 76px; resize: vertical; line-height: 18px; }
.input:hover, .select:hover, .textarea:hover { border-color: var(--gf-subtle); }
.input:focus, .select:focus, .textarea:focus, .tpl:focus-within { border-color: var(--gf-accent); box-shadow: 0 0 0 3px var(--gf-accent-subtle); outline: none; }
.input[aria-invalid="true"], .tpl[data-invalid] { border-color: var(--gf-danger); }
.select { appearance: none; padding-right: 28px; background-image: linear-gradient(45deg, transparent 50%, var(--gf-subtle) 50%), linear-gradient(135deg, var(--gf-subtle) 50%, transparent 50%); background-position: calc(100% - 14px) 50%, calc(100% - 10px) 50%; background-size: 4px 4px; background-repeat: no-repeat; }
.seg { display: grid; grid-auto-flow: column; grid-auto-columns: 1fr; padding: 2px; gap: 2px; border-radius: calc(var(--gf-radius) + 2px); background: var(--gf-surface-2); }
.seg button { display: inline-flex; align-items: center; justify-content: center; gap: 6px; height: 28px; border: 0; border-radius: var(--gf-radius); background: transparent; color: var(--gf-muted); font-size: 12px; font-weight: 500; }
.seg button[aria-pressed="true"] { background: var(--gf-surface); color: var(--gf-fg); box-shadow: 0 1px 2px rgb(0 0 0 / 0.08); }
.chips { display: flex; flex-wrap: wrap; gap: 6px; }
.chip { height: 24px; padding: 0 8px; border: 1px solid var(--gf-border); border-radius: 12px; background: var(--gf-surface); font: 500 11px var(--gf-mono); color: var(--gf-muted); }
.chip:hover { border-color: var(--gf-accent); color: var(--gf-accent-text); }
.chip[aria-pressed="true"] { background: var(--gf-accent-subtle); border-color: var(--gf-accent); color: var(--gf-accent-text); }

/* template input with variable autocomplete */
.tpl { position: relative; display: flex; align-items: flex-start; border: 1px solid var(--gf-border-strong); border-radius: var(--gf-radius); background: var(--gf-surface); transition: border-color var(--gf-fast), box-shadow var(--gf-fast); }
.tpl:hover { border-color: var(--gf-subtle); }
.tpl textarea, .tpl input { flex: 1; min-width: 0; border: 0; background: transparent; padding: 6px 10px; font-size: 13px; line-height: 18px; resize: none; outline: none; }
.tpl textarea { min-height: 32px; field-sizing: content; max-height: 200px; }
.tpl .varbtn { flex: none; margin: 3px; height: 24px; padding: 0 6px; border: 0; border-radius: 4px; background: transparent; color: var(--gf-subtle); font: 600 11px var(--gf-mono); }
.tpl .varbtn:hover { background: var(--gf-accent-subtle); color: var(--gf-accent-text); }
.tokens { display: flex; flex-wrap: wrap; gap: 4px; margin-top: 2px; }
.token { display: inline-flex; align-items: center; gap: 4px; max-width: 100%; height: 20px; padding: 0 6px; border-radius: 4px; background: var(--gf-accent-subtle); color: var(--gf-accent-text); font: 500 11px var(--gf-mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.token.bad { background: var(--gf-danger-subtle); color: var(--gf-danger-text); }
.token.cond { background: var(--gf-warn-subtle); color: var(--gf-warn-text); }
.pop { position: absolute; z-index: 40; left: 0; right: 0; top: calc(100% + 4px); max-height: 280px; overflow: auto; padding: 4px; border: 1px solid var(--gf-border); border-radius: calc(var(--gf-radius) + 2px); background: var(--gf-surface); box-shadow: var(--gf-shadow-2); animation: gf-in var(--gf-fast) var(--gf-ease); }
.pop .grp { padding: 6px 8px 2px; font-size: 11px; font-weight: 600; letter-spacing: 0.02em; text-transform: uppercase; color: var(--gf-subtle); }
.opt { display: flex; align-items: center; gap: 8px; width: 100%; min-height: 30px; padding: 4px 8px; border: 0; border-radius: 4px; background: transparent; text-align: left; }
.opt[aria-selected="true"], .opt:hover { background: var(--gf-surface-2); }
.opt .path { font: 12px var(--gf-mono); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.opt .path b { color: var(--gf-accent-text); font-weight: 600; }
.opt .ty { margin-left: auto; flex: none; font: 11px var(--gf-mono); color: var(--gf-subtle); }
.opt .maybe { flex: none; font-size: 10px; padding: 0 5px; border-radius: 3px; background: var(--gf-warn-subtle); color: var(--gf-warn-text); }
.pop .empty { padding: 10px; font-size: 12px; color: var(--gf-subtle); }

/* ── palette ───────────────────────────────────────────── */
.palette { flex: none; width: 260px; display: flex; flex-direction: column; min-height: 0; border-right: 1px solid var(--gf-border); background: var(--gf-surface); }
.palette .search { position: relative; padding: 12px 12px 8px; }
.palette .search svg { position: absolute; left: 22px; top: 21px; color: var(--gf-subtle); pointer-events: none; }
.palette .search input { padding-left: 32px; }
.palette .list { flex: 1; overflow: auto; padding: 0 8px 12px; }
.palette h3 { margin: 12px 4px 4px; font-size: 11px; font-weight: 600; letter-spacing: 0.04em; text-transform: uppercase; color: var(--gf-subtle); }
.pitem { display: flex; align-items: center; gap: 10px; width: 100%; padding: 6px; border: 1px solid transparent; border-radius: calc(var(--gf-radius) + 2px); background: transparent; text-align: left; cursor: grab; transition: background var(--gf-fast), border-color var(--gf-fast); }
.pitem:hover, .pitem[aria-selected="true"] { background: var(--gf-surface-2); }
.pitem:active { cursor: grabbing; }
.pitem .meta { min-width: 0; }
.pitem .name { font-weight: 500; font-size: 13px; line-height: 18px; }
.pitem .desc { font-size: 12px; line-height: 16px; color: var(--gf-subtle); display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.palette .empty { padding: 24px 12px; text-align: center; color: var(--gf-subtle); font-size: 12px; }
.ptip { margin: 8px; padding: 10px; border-radius: var(--gf-radius); background: var(--gf-surface-2); font-size: 12px; line-height: 16px; color: var(--gf-muted); }

.ico { display: inline-grid; place-items: center; flex: none; width: 32px; height: 32px; border-radius: 8px; color: var(--c, var(--gf-cat-1)); background: color-mix(in srgb, var(--c, var(--gf-cat-1)) 12%, transparent); }
.ico.sm { width: 24px; height: 24px; border-radius: 6px; }
.ico img { width: 18px; height: 18px; }

/* ── canvas ────────────────────────────────────────────── */
.canvas { position: relative; flex: 1; min-width: 0; overflow: hidden; background-color: var(--gf-canvas); background-image: radial-gradient(var(--gf-dot) 1px, transparent 1px); touch-action: none; cursor: grab; }
.canvas.panning { cursor: grabbing; }
.canvas:focus-visible { outline: 2px solid var(--gf-accent); outline-offset: -2px; border-radius: 0; }
.canvas.drop { box-shadow: inset 0 0 0 2px var(--gf-accent); }
.world { position: absolute; left: 0; top: 0; transform-origin: 0 0; will-change: transform; }
.world.animate { transition: transform 260ms var(--gf-ease); }
.edges { position: absolute; overflow: visible; left: 0; top: 0; width: 1px; height: 1px; pointer-events: none; }
.edge { fill: none; stroke: var(--gf-edge); stroke-width: 1.5; transition: stroke var(--gf-fast), d var(--gf-base) var(--gf-ease); }
.edge-hit { fill: none; stroke: transparent; stroke-width: 14; pointer-events: stroke; cursor: pointer; }
.edgeg:hover .edge, .edgeg.sel .edge { stroke: var(--gf-accent); }
.edgeg.sel .edge { stroke-width: 2; }
.edgeg.bad .edge { stroke: var(--gf-danger); stroke-dasharray: 4 4; }
.edgeg.done .edge { stroke: var(--gf-success); stroke-width: 2; }
.edgeg.live .edge { stroke: var(--gf-accent); stroke-width: 2; stroke-dasharray: 6 6; animation: gf-flow 0.8s linear infinite; }
.edgeg.dim .edge { opacity: 0.35; }
.edge-label { position: absolute; transform: translate(-50%, -50%); padding: 0 6px; height: 18px; border-radius: 9px; font-size: 11px; font-weight: 600; line-height: 18px; background: var(--gf-surface); border: 1px solid var(--gf-border); color: var(--gf-muted); pointer-events: none; white-space: nowrap; }
.edge-label.yes { color: var(--gf-success-text); border-color: color-mix(in srgb, var(--gf-success) 40%, var(--gf-border)); }
.edge-label.no { color: var(--gf-danger-text); border-color: color-mix(in srgb, var(--gf-danger) 35%, var(--gf-border)); }
.ins { position: absolute; transform: translate(-50%, -50%) scale(0.6); width: 22px; height: 22px; display: grid; place-items: center; padding: 0; border-radius: 50%; border: 1px solid var(--gf-border-strong); background: var(--gf-surface); color: var(--gf-muted); opacity: 0; transition: opacity var(--gf-fast), transform var(--gf-fast) var(--gf-ease), background var(--gf-fast); z-index: 2; }
.ins:hover, .ins:focus-visible, .ins.on { opacity: 1; transform: translate(-50%, -50%) scale(1); background: var(--gf-accent); border-color: var(--gf-accent); color: #fff; }
.canvas:hover .ins, .touch .ins { opacity: 0.9; transform: translate(-50%, -50%) scale(0.9); }
.slot { position: absolute; transform: translate(-50%, -50%); display: inline-flex; align-items: center; gap: 4px; height: 26px; padding: 0 10px 0 7px; border-radius: 13px; border: 1px dashed var(--gf-border-strong); background: var(--gf-surface); color: var(--gf-subtle); font-size: 12px; font-weight: 500; white-space: nowrap; transition: all var(--gf-fast) var(--gf-ease); z-index: 2; }
.slot:hover, .slot:focus-visible, .slot.on { border-style: solid; border-color: var(--gf-accent); color: var(--gf-accent-text); background: var(--gf-accent-subtle); }
.slotline { position: absolute; width: 0; border-left: 1.5px dashed var(--gf-border-strong); pointer-events: none; }

.node { position: absolute; display: flex; align-items: center; gap: 10px; padding: 0 12px 0 14px; border: 1px solid var(--gf-border); border-radius: var(--gf-node-radius); background: var(--gf-surface); box-shadow: var(--gf-shadow-1); text-align: left; cursor: pointer; user-select: none; transition: transform var(--gf-base) var(--gf-ease), left var(--gf-base) var(--gf-ease), top var(--gf-base) var(--gf-ease), border-color var(--gf-fast), box-shadow var(--gf-fast), opacity var(--gf-base); }
.node::before { content: ""; position: absolute; left: -1px; top: 10px; bottom: 10px; width: 3px; border-radius: 0 3px 3px 0; background: var(--c, var(--gf-cat-1)); opacity: 0.9; }
.node:hover { border-color: var(--gf-border-strong); }
.node.sel { border-color: var(--gf-accent); box-shadow: 0 0 0 3px var(--gf-accent-subtle), var(--gf-shadow-1); }
.node:focus-visible { outline: 2px solid var(--gf-accent); outline-offset: 3px; }
.node.dragging { box-shadow: var(--gf-shadow-2); transition: none; z-index: 5; cursor: grabbing; }
.node.disabled { opacity: 0.55; }
.node.disabled .title { text-decoration: line-through; }
.node .meta { min-width: 0; flex: 1; }
.node .title { font-weight: 600; font-size: 13px; line-height: 18px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.node .sub { font-size: 12px; line-height: 16px; color: var(--gf-subtle); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.node.trigger { border-style: solid; background: linear-gradient(var(--gf-surface), var(--gf-surface)) padding-box, linear-gradient(135deg, color-mix(in srgb, var(--gf-accent) 45%, var(--gf-border)), var(--gf-border)) border-box; border-color: transparent; }
.node .badge { position: absolute; top: -8px; right: -8px; display: grid; place-items: center; min-width: 18px; height: 18px; padding: 0 4px; border-radius: 9px; font-size: 11px; font-weight: 700; color: #fff; background: var(--gf-danger); box-shadow: 0 0 0 2px var(--gf-canvas); }
.node .badge.warn { background: var(--gf-warn); color: #111; }
.node .state { display: inline-flex; align-items: center; gap: 4px; flex: none; font: 500 11px var(--gf-mono); color: var(--gf-subtle); }
.port { position: absolute; left: 50%; width: 10px; height: 10px; margin-left: -5px; border-radius: 50%; border: 2px solid var(--gf-surface); background: var(--gf-edge); opacity: 0; transition: opacity var(--gf-fast), transform var(--gf-fast); }
.port.in { top: -5px; }
.port.out { bottom: -5px; cursor: crosshair; }
.port.out.t { left: 30%; background: var(--gf-success); }
.port.out.f { left: 70%; background: var(--gf-danger); }
.node:hover .port, .node.sel .port, .connecting .port.in { opacity: 1; }
.port.out:hover { transform: scale(1.4); }
.connecting .node:hover .port.in { transform: scale(1.5); background: var(--gf-accent); }
.wire { fill: none; stroke: var(--gf-accent); stroke-width: 2; stroke-dasharray: 5 4; }

/* run overlay */
.node.st-running { border-color: var(--gf-accent); }
.node.st-running::after { content: ""; position: absolute; inset: -4px; border-radius: calc(var(--gf-node-radius) + 3px); border: 2px solid var(--gf-accent); opacity: 0; animation: gf-ring 1.4s ease-out infinite; pointer-events: none; }
.node.st-completed { border-color: color-mix(in srgb, var(--gf-success) 55%, var(--gf-border)); }
.node.st-failed { border-color: var(--gf-danger); background: linear-gradient(var(--gf-danger-subtle), var(--gf-danger-subtle)); }
.node.st-skipped, .node.st-pending.run-done { opacity: 0.6; border-style: dashed; box-shadow: none; background: color-mix(in srgb, var(--gf-surface) 70%, transparent); }
.node.st-skipped .title { color: var(--gf-muted); }
.node.st-sleeping, .node.st-waiting { border-color: var(--gf-warn); }
.node.st-cancelled { opacity: 0.6; border-style: dashed; }
.sticon { display: inline-grid; place-items: center; width: 18px; height: 18px; border-radius: 50%; flex: none; }
.sticon.completed { background: var(--gf-success); color: #fff; }
.sticon.failed { background: var(--gf-danger); color: #fff; }
.sticon.running { color: var(--gf-accent); }
.sticon.running svg { animation: gf-spin 0.9s linear infinite; }
.sticon.sleeping, .sticon.waiting { background: var(--gf-warn-subtle); color: var(--gf-warn-text); }
.sticon.skipped, .sticon.pending, .sticon.cancelled { background: var(--gf-surface-2); color: var(--gf-subtle); }

.overlay-ctl { position: absolute; left: 12px; bottom: 12px; display: flex; gap: 6px; z-index: 6; }
.overlay-ctl .btngroup .btn { background: var(--gf-surface); box-shadow: var(--gf-shadow-1); }
.zoomval { min-width: 52px; font: 500 12px var(--gf-mono); }
.minimap { position: absolute; right: 12px; bottom: 12px; width: 180px; height: 120px; border: 1px solid var(--gf-border); border-radius: calc(var(--gf-radius) + 2px); background: color-mix(in srgb, var(--gf-surface) 92%, transparent); box-shadow: var(--gf-shadow-1); overflow: hidden; z-index: 6; cursor: pointer; backdrop-filter: blur(6px); }
.minimap rect.n { fill: var(--gf-surface-3); }
.minimap rect.n.sel { fill: var(--gf-accent); }
.minimap rect.n.err { fill: var(--gf-danger); }
.minimap rect.n.ok { fill: var(--gf-success); }
.minimap rect.n.run { fill: var(--gf-accent); }
.minimap rect.vp { fill: color-mix(in srgb, var(--gf-accent) 10%, transparent); stroke: var(--gf-accent); stroke-width: 1.5; vector-effect: non-scaling-stroke; }
.hintbar { position: absolute; left: 50%; top: 12px; transform: translateX(-50%); display: flex; align-items: center; gap: 8px; padding: 6px 12px; border-radius: 16px; border: 1px solid var(--gf-border); background: var(--gf-surface); box-shadow: var(--gf-shadow-1); font-size: 12px; color: var(--gf-muted); z-index: 6; white-space: nowrap; animation: gf-in var(--gf-base) var(--gf-ease); }

/* empty state */
.empty-state { position: absolute; inset: 0; display: grid; place-items: center; pointer-events: none; z-index: 1; }
.empty-card { pointer-events: auto; max-width: 360px; padding: 24px; text-align: center; border: 1px solid var(--gf-border); border-radius: 14px; background: var(--gf-surface); box-shadow: var(--gf-shadow-1); animation: gf-in var(--gf-base) var(--gf-ease); }
.empty-card h2 { margin: 12px 0 4px; font-size: 15px; font-weight: 600; }
.empty-card p { margin: 0 0 16px; font-size: 13px; color: var(--gf-muted); }
.empty-art { display: inline-grid; place-items: center; width: 44px; height: 44px; border-radius: 12px; background: var(--gf-accent-subtle); color: var(--gf-accent-text); }

/* ── inspector ─────────────────────────────────────────── */
.inspector { flex: none; width: 360px; display: flex; flex-direction: column; min-height: 0; border-left: 1px solid var(--gf-border); background: var(--gf-surface); animation: gf-slide-in var(--gf-base) var(--gf-ease); }
.ihead { display: flex; align-items: center; gap: 10px; padding: 14px 12px 12px 16px; border-bottom: 1px solid var(--gf-border); }
.ihead .meta { min-width: 0; flex: 1; }
.ihead .name { width: 100%; height: 26px; margin: -3px 0 0 -6px; padding: 0 6px; border: 1px solid transparent; border-radius: 4px; background: transparent; font-size: 14px; font-weight: 600; }
.ihead .name:hover { border-color: var(--gf-border); }
.ihead .name:focus-visible { border-color: var(--gf-accent); outline: none; }
.ihead .kind { font-size: 12px; color: var(--gf-subtle); }
.tabs { display: flex; gap: 2px; padding: 0 12px; border-bottom: 1px solid var(--gf-border); }
.tab { position: relative; height: 36px; padding: 0 10px; border: 0; background: transparent; color: var(--gf-muted); font-size: 12px; font-weight: 500; }
.tab[aria-selected="true"] { color: var(--gf-fg); }
.tab[aria-selected="true"]::after { content: ""; position: absolute; left: 8px; right: 8px; bottom: -1px; height: 2px; border-radius: 2px; background: var(--gf-accent); }
.tab .cnt { margin-left: 4px; padding: 0 5px; border-radius: 8px; font-size: 10px; background: var(--gf-danger-subtle); color: var(--gf-danger-text); }
.ibody { flex: 1; overflow: auto; padding: 16px; }
.ifoot { display: flex; gap: 8px; padding: 12px 16px; border-top: 1px solid var(--gf-border); }
.section-title { margin: 18px 0 10px; font-size: 11px; font-weight: 600; letter-spacing: 0.04em; text-transform: uppercase; color: var(--gf-subtle); }
.section-title:first-child { margin-top: 0; }
.rules { display: grid; gap: 8px; }
.rule { position: relative; display: grid; gap: 6px; padding: 10px; border: 1px solid var(--gf-border); border-radius: calc(var(--gf-radius) + 2px); background: var(--gf-surface-2); }
.rule .rm { position: absolute; top: 6px; right: 6px; }
.rule-join { justify-self: start; margin: -2px 0; font: 600 10px var(--gf-mono); letter-spacing: 0.06em; text-transform: uppercase; color: var(--gf-subtle); }
.callout { display: flex; gap: 8px; padding: 10px 12px; border-radius: var(--gf-radius); background: var(--gf-surface-2); font-size: 12px; line-height: 18px; color: var(--gf-muted); margin-bottom: 14px; }
.callout.warn { background: var(--gf-warn-subtle); color: var(--gf-warn-text); }
.callout.err { background: var(--gf-danger-subtle); color: var(--gf-danger-text); }
.callout.info { background: var(--gf-accent-subtle); color: var(--gf-accent-text); }
.copyrow { display: flex; gap: 6px; }
.copyrow .input { font: 12px var(--gf-mono); }
pre.json { margin: 0; padding: 10px 12px; max-height: 320px; overflow: auto; border-radius: var(--gf-radius); background: var(--gf-surface-2); font: 12px/18px var(--gf-mono); white-space: pre-wrap; word-break: break-word; }
.kv { display: grid; grid-template-columns: max-content 1fr; gap: 6px 12px; font-size: 12px; }
.kv dt { color: var(--gf-subtle); }
.kv dd { margin: 0; min-width: 0; overflow-wrap: anywhere; }

/* ── issues popover, dialogs, toasts ───────────────────── */
.issues-btn.err { color: var(--gf-danger-text); }
.issues-btn.warn { color: var(--gf-warn-text); }
.menu { position: absolute; z-index: 50; top: 46px; right: 12px; width: min(380px, calc(100% - 24px)); max-height: min(420px, calc(100% - 60px)); overflow: auto; padding: 6px; border: 1px solid var(--gf-border); border-radius: 10px; background: var(--gf-surface); box-shadow: var(--gf-shadow-2); animation: gf-in var(--gf-fast) var(--gf-ease); }
.issue { display: flex; gap: 10px; width: 100%; padding: 8px; border: 0; border-radius: 6px; background: transparent; text-align: left; }
.issue:hover { background: var(--gf-surface-2); }
.issue .where { font-size: 11px; color: var(--gf-subtle); }
.scrim { position: absolute; inset: 0; z-index: 60; display: grid; place-items: center; padding: 16px; background: var(--gf-overlay); animation: gf-fade var(--gf-base) var(--gf-ease); }
.dialog { width: min(520px, 100%); max-height: calc(100% - 32px); display: flex; flex-direction: column; border: 1px solid var(--gf-border); border-radius: 14px; background: var(--gf-surface); box-shadow: var(--gf-shadow-2); animation: gf-pop var(--gf-base) var(--gf-ease); }
.dialog header { padding: 16px 18px 6px; }
.dialog h2 { margin: 0; font-size: 15px; font-weight: 600; }
.dialog header p { margin: 4px 0 0; color: var(--gf-muted); font-size: 13px; }
.dialog .dbody { padding: 12px 18px; overflow: auto; }
.dialog footer { display: flex; justify-content: flex-end; gap: 8px; padding: 12px 18px 16px; }
.dialog .textarea.code { min-height: 180px; font: 12px/18px var(--gf-mono); }
.shortcuts { display: grid; grid-template-columns: 1fr auto; gap: 8px 16px; font-size: 13px; }
.shortcuts span:nth-child(even) { display: inline-flex; gap: 4px; justify-content: flex-end; }
.toast { position: absolute; z-index: 70; left: 50%; bottom: 16px; transform: translateX(-50%); display: flex; align-items: center; gap: 10px; max-width: calc(100% - 32px); padding: 8px 8px 8px 14px; border-radius: 10px; background: var(--gf-fg); color: var(--gf-bg); box-shadow: var(--gf-shadow-2); font-size: 13px; animation: gf-up var(--gf-base) var(--gf-ease); }
.toast.err { background: var(--gf-danger); color: #fff; }
.toast .btn { height: 26px; color: inherit; background: transparent; border-color: color-mix(in srgb, currentColor 30%, transparent); }

/* ── runs ──────────────────────────────────────────────── */
.runs { display: grid; grid-template-columns: minmax(260px, 320px) 1fr; min-height: 0; }
.runlist { display: flex; flex-direction: column; min-height: 0; border-right: 1px solid var(--gf-border); background: var(--gf-surface); }
.runlist .filters { display: flex; gap: 6px; padding: 10px 12px; border-bottom: 1px solid var(--gf-border); overflow-x: auto; }
.runlist .items { flex: 1; overflow: auto; }
.runitem { display: grid; grid-template-columns: auto 1fr auto; gap: 2px 10px; align-items: center; width: 100%; padding: 10px 12px; border: 0; border-bottom: 1px solid var(--gf-border); background: transparent; text-align: left; transition: background var(--gf-fast); }
.runitem:hover { background: var(--gf-surface-2); }
.runitem[aria-selected="true"] { background: var(--gf-accent-subtle); box-shadow: inset 2px 0 0 var(--gf-accent); }
.runitem .t { font-weight: 500; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.runitem .s { grid-column: 2 / 4; font-size: 12px; color: var(--gf-subtle); overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.runitem .d { font: 11px var(--gf-mono); color: var(--gf-subtle); }
.rundetail { position: relative; display: grid; grid-template-rows: auto 1fr; min-height: 0; min-width: 0; }
.runhead { display: flex; flex-wrap: wrap; align-items: center; gap: 8px 12px; padding: 10px 14px; border-bottom: 1px solid var(--gf-border); background: var(--gf-surface); }
.runhead h2 { margin: 0; font-size: 14px; font-weight: 600; }
.runhead .facts { display: flex; flex-wrap: wrap; gap: 4px 12px; font-size: 12px; color: var(--gf-subtle); }
.runbody { position: relative; display: flex; min-height: 0; }
.pill { display: inline-flex; align-items: center; gap: 6px; height: 22px; padding: 0 8px; border-radius: 11px; font-size: 12px; font-weight: 500; background: var(--gf-surface-2); color: var(--gf-muted); white-space: nowrap; }
.pill::before { content: ""; width: 6px; height: 6px; border-radius: 50%; background: currentColor; }
.pill.completed { background: var(--gf-success-subtle); color: var(--gf-success-text); }
.pill.failed { background: var(--gf-danger-subtle); color: var(--gf-danger-text); }
.pill.running { background: var(--gf-accent-subtle); color: var(--gf-accent-text); }
.pill.running::before { animation: gf-pulse 1s ease-in-out infinite; }
.pill.waiting { background: var(--gf-warn-subtle); color: var(--gf-warn-text); }
.pill.live { background: var(--gf-success-subtle); color: var(--gf-success-text); }
.pill.test { background: var(--gf-accent-subtle); color: var(--gf-accent-text); }
.pill.test::before, .pill.plain::before { display: none; }
.timeline { padding: 4px 0 8px; }
.tl { display: grid; grid-template-columns: 110px 1fr; align-items: center; gap: 10px; height: 26px; font-size: 12px; }
.tl .lbl { overflow: hidden; text-overflow: ellipsis; white-space: nowrap; color: var(--gf-muted); }
.tl .track { position: relative; height: 12px; border-radius: 3px; background: var(--gf-surface-2); }
.tl .bar { position: absolute; top: 0; bottom: 0; min-width: 3px; border-radius: 3px; background: var(--gf-success); }
.tl .bar.failed { background: var(--gf-danger); }
.tl .bar.running { background: var(--gf-accent); }
.tl .bar.sleeping, .tl .bar.waiting { background: repeating-linear-gradient(45deg, var(--gf-warn) 0 4px, color-mix(in srgb, var(--gf-warn) 50%, transparent) 4px 8px); }

/* ── list ──────────────────────────────────────────────── */
.wlist { overflow: auto; padding: 16px; }
.wgrid { display: grid; grid-template-columns: repeat(auto-fill, minmax(280px, 1fr)); gap: 12px; }
.wcard { position: relative; display: grid; gap: 10px; padding: 14px; border: 1px solid var(--gf-border); border-radius: 12px; background: var(--gf-surface); text-align: left; transition: border-color var(--gf-fast), box-shadow var(--gf-fast), transform var(--gf-fast) var(--gf-ease); }
.wcard:hover { border-color: var(--gf-border-strong); box-shadow: var(--gf-shadow-1); }
.wcard:focus-within { border-color: var(--gf-accent); }
.wcard .top { display: flex; align-items: flex-start; gap: 10px; }
.wcard .open { all: unset; cursor: pointer; flex: 1; min-width: 0; }
.wcard .open:focus-visible { outline: 2px solid var(--gf-accent); outline-offset: 4px; border-radius: 4px; }
.wcard .open::after { content: ""; position: absolute; inset: 0; border-radius: 12px; }
.wcard h3 { margin: 0; font-size: 14px; font-weight: 600; line-height: 20px; overflow: hidden; text-overflow: ellipsis; white-space: nowrap; }
.wcard .desc { margin: 2px 0 0; font-size: 12px; color: var(--gf-subtle); line-height: 16px; display: -webkit-box; -webkit-line-clamp: 2; -webkit-box-orient: vertical; overflow: hidden; }
.wcard .foot { display: flex; align-items: center; gap: 8px; font-size: 12px; color: var(--gf-subtle); }
.wcard .foot .grow { flex: 1; }
.wcard .act { position: relative; z-index: 1; }
.steps-mini { display: flex; align-items: center; gap: 4px; }
.steps-mini .ico { width: 22px; height: 22px; border-radius: 6px; }

/* ── responsive (container width, not viewport) ────────── */
.narrow .palette { position: absolute; z-index: 30; top: 0; bottom: 0; left: 0; width: min(300px, 86%); box-shadow: var(--gf-shadow-2); animation: gf-slide-l var(--gf-base) var(--gf-ease); }
.narrow .inspector { position: absolute; z-index: 30; left: 0; right: 0; bottom: 0; width: auto; max-height: 72%; border-left: 0; border-top: 1px solid var(--gf-border); border-radius: 14px 14px 0 0; box-shadow: var(--gf-shadow-2); animation: gf-up var(--gf-base) var(--gf-ease); }
.narrow .inspector .grab { display: block; }
.grab { display: none; width: 36px; height: 4px; margin: 8px auto 0; border-radius: 2px; background: var(--gf-surface-3); }
.narrow .minimap { display: none; }
.narrow .toolbar { gap: 4px; padding: 0 8px; }
.narrow .hide-narrow { display: none !important; }
.narrow .runs { grid-template-columns: 1fr; }
.narrow .runs.has-detail .runlist { display: none; }
.narrow .runs:not(.has-detail) .rundetail { display: none; }
.narrow .wlist { padding: 12px; }
.narrow .tl { grid-template-columns: 80px 1fr; }
.only-narrow { display: none !important; }
.narrow .only-narrow { display: inline-flex !important; }

@keyframes gf-in { from { opacity: 0; transform: translateY(-4px); } }
@keyframes gf-up { from { opacity: 0; transform: translate(var(--tx, 0), 12px); } }
.toast { --tx: -50%; }
@keyframes gf-fade { from { opacity: 0; } }
@keyframes gf-pop { from { opacity: 0; transform: scale(0.97); } }
@keyframes gf-slide-in { from { opacity: 0; transform: translateX(12px); } }
@keyframes gf-slide-l { from { transform: translateX(-100%); } }
@keyframes gf-pulse { 50% { opacity: 0.35; } }
@keyframes gf-spin { to { transform: rotate(360deg); } }
@keyframes gf-ring { 0% { opacity: 0.7; transform: scale(1); } 100% { opacity: 0; transform: scale(1.06); } }
@keyframes gf-flow { to { stroke-dashoffset: -12; } }

@media (prefers-reduced-motion: reduce) {
  *, *::before, *::after { animation-duration: 1ms !important; animation-iteration-count: 1 !important; transition-duration: 1ms !important; }
  .world.animate { transition: none; }
  .edgeg.live .edge { stroke-dasharray: none; }
}
`;

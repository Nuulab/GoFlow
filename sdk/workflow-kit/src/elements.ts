/**
 * @nuulab/workflow-kit/elements — framework-agnostic Web Components.
 *
 *   <goflow-workflow-editor base-url="https://flows.example.com" token="gfwk_…" workflow-id="wf_…"></goflow-workflow-editor>
 *   <goflow-workflow-runs workflow-id="wf_…"></goflow-workflow-runs>
 *   <goflow-workflow-list href="/automations/{id}"></goflow-workflow-list>
 *
 * Common attributes: base-url, token, tenant-id, theme (light | dark | auto),
 * mock (use the in-memory demo adapter), bare (no border).
 * Properties: adapter (any KitAdapter), getToken (async () => token).
 * Events (bubbling, composed CustomEvents): goflow-ready, goflow-change,
 * goflow-save, goflow-error, goflow-select, goflow-test, goflow-open,
 * goflow-create, goflow-delete, goflow-cancel, goflow-retry.
 */
import { h, render } from 'preact';
import { KitClient } from './core/client';
import { sharedMock } from './core/mock';
import type { EditorStore } from './core/store';
import type { Definition, KitAdapter, Run } from './core/types';
import { Editor, type EditorApi } from './ui/editor';
import { WorkflowList } from './ui/list';
import { Runs } from './ui/runs';
import { css } from './ui/styles';

const Base: typeof HTMLElement = typeof HTMLElement === 'undefined' ? (class {} as any) : HTMLElement;

let sheet: CSSStyleSheet | undefined;
function adoptStyles(root: ShadowRoot) {
  try {
    if (!sheet) {
      sheet = new CSSStyleSheet();
      sheet.replaceSync(css);
    }
    root.adoptedStyleSheets = [sheet];
  } catch {
    const style = document.createElement('style');
    style.textContent = css;
    root.appendChild(style);
  }
}

abstract class KitElement extends Base {
  static get observedAttributes() {
    return ['base-url', 'token', 'tenant-id', 'mock', 'workflow-id', 'run-id', 'autosave', 'readonly', 'trace-url', 'href'];
  }

  private _adapter?: KitAdapter;
  private _custom = false;
  private _getToken?: () => string | Promise<string>;
  private _mount?: HTMLDivElement;
  private _queued = false;

  constructor() {
    super();
    const root = this.attachShadow({ mode: 'open' });
    adoptStyles(root);
    this._mount = document.createElement('div');
    root.appendChild(this._mount);
  }

  /** The data source. Set it to use your own adapter (e.g. a proxy through your backend). */
  get adapter(): KitAdapter {
    if (!this._adapter) {
      this._adapter = this.hasAttribute('mock')
        ? sharedMock()
        : new KitClient({ baseUrl: this.getAttribute('base-url') ?? '', token: this.getAttribute('token') ?? undefined, getToken: this._getToken, tenantId: this.getAttribute('tenant-id') ?? undefined });
    }
    return this._adapter;
  }
  set adapter(a: KitAdapter) {
    this._adapter = a;
    this._custom = true;
    this.update();
  }

  /** Called for a fresh tenant token before expiry and after a 401. */
  get getToken() {
    return this._getToken;
  }
  set getToken(fn: (() => string | Promise<string>) | undefined) {
    this._getToken = fn;
    if (!this._custom) this._adapter = undefined;
    this.update();
  }

  get token(): string | null {
    return this.getAttribute('token');
  }
  set token(t: string | null) {
    if (t === null) this.removeAttribute('token');
    else this.setAttribute('token', t);
  }

  connectedCallback() {
    this.update();
  }

  disconnectedCallback() {
    if (this._mount) render(null, this._mount);
  }

  attributeChangedCallback(name: string, old: string | null, value: string | null) {
    if (old === value) return;
    if (name === 'token' && this._adapter instanceof KitClient && value) {
      this._adapter.setToken(value);
      return;
    }
    if ((name === 'base-url' || name === 'token' || name === 'mock' || name === 'tenant-id') && !this._custom) this._adapter = undefined;
    this.update();
  }

  /** Re-render on the next microtask (batches attribute changes). */
  protected update() {
    if (this._queued || !this.isConnected) return;
    this._queued = true;
    queueMicrotask(() => {
      this._queued = false;
      if (this.isConnected && this._mount) render(this.view(), this._mount);
    });
  }

  /** Dispatches a bubbling, composed "goflow-<name>" event; returns false if a listener called preventDefault(). */
  protected emit = (name: string, detail: unknown): boolean => this.dispatchEvent(new CustomEvent(`goflow-${name}`, { detail, bubbles: true, composed: true, cancelable: true }));

  protected abstract view(): any;
}

export class WorkflowEditorElement extends KitElement {
  private _workflow?: Definition;
  private _sample?: Record<string, unknown>;
  private _store?: EditorStore;
  private _api?: EditorApi;

  /** Initial definition for a new workflow (when there is no workflow-id). */
  get workflow(): Definition | undefined {
    return this._store?.get().def ?? this._workflow;
  }
  set workflow(d: Definition | undefined) {
    this._workflow = d;
    if (this._store && d) this._store.load(d);
    else this.update();
  }

  /** Sample event data prefilled in the test dialog. */
  get sampleEvent() {
    return this._sample;
  }
  set sampleEvent(v: Record<string, unknown> | undefined) {
    this._sample = v;
    this.update();
  }

  /** True when there are unsaved changes. */
  get dirty(): boolean {
    return this._store?.get().dirty ?? false;
  }

  /** The headless store driving the editor (for advanced integrations). */
  get store(): EditorStore | undefined {
    return this._store;
  }

  save(): Promise<Definition | undefined> {
    return this._api?.save() ?? Promise.resolve(undefined);
  }
  testRun(data?: Record<string, unknown>): Promise<Run | undefined> {
    return this._api?.testRun(data) ?? Promise.resolve(undefined);
  }
  undo() {
    this._store?.undo();
  }
  redo() {
    this._store?.redo();
  }

  protected view() {
    return h(Editor, {
      adapter: this.adapter,
      workflowId: this.getAttribute('workflow-id') || undefined,
      initial: this._workflow,
      autosave: this.getAttribute('autosave') !== 'false',
      readonly: this.hasAttribute('readonly'),
      sampleEvent: this._sample,
      emit: this.emit,
      onStore: (store: EditorStore, api: EditorApi) => {
        this._store = store;
        this._api = api;
      },
    });
  }
}

export class WorkflowRunsElement extends KitElement {
  protected view() {
    return h(Runs, {
      adapter: this.adapter,
      workflowId: this.getAttribute('workflow-id') || undefined,
      runId: this.getAttribute('run-id') || undefined,
      traceUrl: this.getAttribute('trace-url') || undefined,
      emit: this.emit,
    });
  }
}

export class WorkflowListElement extends KitElement {
  protected view() {
    return h(WorkflowList, { adapter: this.adapter, href: this.getAttribute('href') || undefined, readonly: this.hasAttribute('readonly'), emit: this.emit });
  }
}

/** Registers the elements (idempotent). Importing this module calls it. */
export function defineElements() {
  if (typeof customElements === 'undefined') return;
  const defs: [string, CustomElementConstructor][] = [
    ['goflow-workflow-editor', WorkflowEditorElement as any],
    ['goflow-workflow-runs', WorkflowRunsElement as any],
    ['goflow-workflow-list', WorkflowListElement as any],
  ];
  for (const [tag, cls] of defs) if (!customElements.get(tag)) customElements.define(tag, cls);
}

defineElements();

declare global {
  interface HTMLElementTagNameMap {
    'goflow-workflow-editor': WorkflowEditorElement;
    'goflow-workflow-runs': WorkflowRunsElement;
    'goflow-workflow-list': WorkflowListElement;
  }
}

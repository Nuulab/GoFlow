/**
 * @nuulab/workflow-kit/react — thin, typed React wrappers around the Web
 * Components. Works with React 18 and 19 (properties and events are wired
 * through a ref, so it doesn't depend on React's custom-element support).
 *
 *   <WorkflowEditor baseUrl={url} token={token} workflowId={id} onSave={(e) => …} />
 */
import * as React from 'react';
import './elements';
import type { KitAdapter, Definition, Issue, Run } from './core/types';
import type { Selection } from './core/store';
import type { WorkflowEditorElement, WorkflowListElement, WorkflowRunsElement } from './elements';

export interface CommonProps {
  baseUrl?: string;
  token?: string;
  getToken?: () => string | Promise<string>;
  tenantId?: string;
  adapter?: KitAdapter;
  theme?: 'light' | 'dark' | 'auto';
  mock?: boolean;
  bare?: boolean;
  className?: string;
  style?: React.CSSProperties;
  onReady?: (detail: { workflow?: Definition }) => void;
  onError?: (detail: { error: string; status?: number; issues?: Issue[] }) => void;
}

export interface WorkflowEditorProps extends CommonProps {
  workflowId?: string;
  /** Initial definition when there is no workflowId. */
  workflow?: Definition;
  sampleEvent?: Record<string, unknown>;
  autosave?: boolean;
  readonly?: boolean;
  onChange?: (detail: { workflow: Definition; dirty: boolean; issues: Issue[] }) => void;
  onSave?: (detail: { workflow: Definition; issues: Issue[] }) => void;
  onSelect?: (detail: { selection: Selection }) => void;
  onTest?: (detail: { run: Run }) => void;
}

export interface WorkflowRunsProps extends CommonProps {
  workflowId?: string;
  runId?: string;
  traceUrl?: string;
  onSelect?: (detail: { runId: string }) => void;
  onCancel?: (detail: { run: Run }) => void;
  onRetry?: (detail: { run: Run }) => void;
}

export interface WorkflowListProps extends CommonProps {
  href?: string;
  readonly?: boolean;
  /** Call event.preventDefault() semantics: return false to stop the default navigation. */
  onOpen?: (detail: { id: string; workflow: Definition }) => void | false;
  onCreate?: (detail: object) => void | false;
  onDelete?: (detail: { id: string }) => void;
}

const ATTRS: Record<string, string> = {
  baseUrl: 'base-url',
  token: 'token',
  tenantId: 'tenant-id',
  theme: 'theme',
  workflowId: 'workflow-id',
  runId: 'run-id',
  traceUrl: 'trace-url',
  href: 'href',
};
const BOOL_ATTRS: Record<string, string> = { mock: 'mock', bare: 'bare', readonly: 'readonly' };
const PROPS = ['adapter', 'getToken', 'workflow', 'sampleEvent'];

function wrap<P extends CommonProps, E extends HTMLElement>(tag: string, events: Record<string, string>) {
  const C = React.forwardRef<E, P>((props, ref) => {
    const inner = React.useRef<E>(null);
    React.useImperativeHandle(ref, () => inner.current as E);
    const p = props as any;

    React.useLayoutEffect(() => {
      const el = inner.current as any;
      if (!el) return;
      for (const k of PROPS) if (p[k] !== undefined && el[k] !== p[k]) el[k] = p[k];
    });

    React.useEffect(() => {
      const el = inner.current;
      if (!el) return;
      const off: (() => void)[] = [];
      for (const [prop, name] of Object.entries(events)) {
        const fn = p[prop];
        if (!fn) continue;
        const listener = (e: Event) => {
          if (fn((e as CustomEvent).detail) === false) e.preventDefault();
        };
        el.addEventListener(name, listener);
        off.push(() => el.removeEventListener(name, listener));
      }
      return () => off.forEach((f) => f());
    });

    const attrs: Record<string, unknown> = { ref: inner, class: p.className, style: p.style };
    for (const [k, a] of Object.entries(ATTRS)) if (p[k] !== undefined && p[k] !== null) attrs[a] = String(p[k]);
    for (const [k, a] of Object.entries(BOOL_ATTRS)) if (p[k]) attrs[a] = '';
    if (p.autosave === false) attrs.autosave = 'false';
    return React.createElement(tag, attrs);
  });
  C.displayName = tag;
  return C;
}

const common = { onReady: 'goflow-ready', onError: 'goflow-error' };

export const WorkflowEditor = wrap<WorkflowEditorProps, WorkflowEditorElement>('goflow-workflow-editor', {
  ...common,
  onChange: 'goflow-change',
  onSave: 'goflow-save',
  onSelect: 'goflow-select',
  onTest: 'goflow-test',
});

export const WorkflowRuns = wrap<WorkflowRunsProps, WorkflowRunsElement>('goflow-workflow-runs', {
  ...common,
  onSelect: 'goflow-select',
  onCancel: 'goflow-cancel',
  onRetry: 'goflow-retry',
});

export const WorkflowList = wrap<WorkflowListProps, WorkflowListElement>('goflow-workflow-list', {
  ...common,
  onOpen: 'goflow-open',
  onCreate: 'goflow-create',
  onDelete: 'goflow-delete',
});

export type { WorkflowEditorElement, WorkflowListElement, WorkflowRunsElement };

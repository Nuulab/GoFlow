import type { ComponentChildren } from 'preact';
import { useEffect, useRef, useState } from 'preact/hooks';
import { formatDuration, opLabel } from '../core/conditions';
import { describeCron } from '../core/validate';
import { formatValue } from '../core/templates';
import type { Catalog, Definition, NodeRun, WorkflowNode } from '../core/types';
import { ActionIcon, categoryColor, Icon, logicMeta } from './icons';

export interface NodeMeta {
  icon: string;
  color: string;
  title: string;
  subtitle: string;
  kind: string;
}

const short = (v: unknown) => {
  const s = formatValue(v).replace(/\{\{\s*(?:event\.data|steps\.[\w-]+\.output)\.?([^}]*)\}\}/g, (_m, p) => p || 'value');
  return s.length > 28 ? `${s.slice(0, 27)}…` : s;
};

export function triggerMeta(def: Definition): NodeMeta {
  const t = def.trigger;
  switch (t.type) {
    case 'event':
      return { icon: 'bolt', color: 'var(--gf-accent)', title: 'When an event happens', subtitle: t.event ? t.event + (t.filter?.rules?.length ? ' · filtered' : '') : 'Choose an event', kind: 'Trigger' };
    case 'cron':
      return { icon: 'calendar', color: 'var(--gf-accent)', title: 'On a schedule', subtitle: describeCron(t.cron) || t.cron || 'Set a schedule', kind: 'Trigger' };
    case 'webhook':
      return { icon: 'webhook', color: 'var(--gf-accent)', title: 'When a webhook is called', subtitle: t.webhook_token ? 'POST to the workflow URL' : 'URL assigned on save', kind: 'Trigger' };
    default:
      return { icon: 'pointer', color: 'var(--gf-accent)', title: 'Run manually', subtitle: 'Started from the app or API', kind: 'Trigger' };
  }
}

export function nodeMeta(n: WorkflowNode, catalog: Catalog): NodeMeta {
  const logic = logicMeta(n.type);
  if (logic) {
    let subtitle = '';
    switch (n.type) {
      case 'condition': {
        const r = n.condition?.rules?.[0];
        subtitle = r?.left ? `${short(r.left)} ${opLabel(r.op)}${r.right !== undefined && r.right !== '' ? ` ${short(r.right)}` : ''}` : 'Add a rule';
        const more = (n.condition?.rules?.length ?? 0) - 1;
        if (more > 0) subtitle += ` ${n.condition?.match === 'any' ? 'or' : 'and'} ${more} more`;
        break;
      }
      case 'delay':
        subtitle = n.delay ? `Wait ${n.delay}` : n.until ? `Until ${short(n.until)}` : 'Set a duration';
        break;
      case 'wait_for_event':
        subtitle = n.event ? `${n.event}${n.timeout ? ` · up to ${n.timeout}` : ''}` : 'Choose an event';
        break;
      case 'parallel':
        subtitle = 'Runs lanes side by side';
        break;
    }
    return { icon: logic.icon, color: logic.color, title: n.name || logic.label, subtitle, kind: logic.label };
  }
  const a = catalog.actions.find((x) => x.kind === n.action);
  return {
    icon: a?.icon ?? 'bolt',
    color: categoryColor(a?.category),
    title: n.name || a?.name || n.action || 'Action',
    subtitle: n.name ? a?.name ?? n.action ?? '' : a?.category ?? (a ? '' : `Unknown action ${n.action ?? ''}`),
    kind: a?.name ?? 'Action',
  };
}

export function StatusIcon({ status }: { status: string }) {
  const icon = status === 'completed' ? 'check' : status === 'failed' ? 'x' : status === 'running' ? 'loader' : status === 'sleeping' ? 'hourglass' : status === 'waiting' ? 'inbox' : status === 'cancelled' ? 'stop' : 'minus';
  return (
    <span class={`sticon ${status}`} title={status}>
      <Icon name={icon} size={status === 'running' ? 16 : 11} stroke={status === 'running' ? 2.25 : 3} />
    </span>
  );
}

export function nodeDuration(nr: NodeRun | undefined): string {
  if (!nr?.started_at) return '';
  const end = nr.ended_at ? Date.parse(nr.ended_at) : Date.now();
  return formatDuration(end - Date.parse(nr.started_at));
}

export function relTime(iso: string | undefined): string {
  if (!iso) return '';
  const d = Date.now() - Date.parse(iso);
  if (d < 45_000) return 'just now';
  const m = Math.round(d / 60_000);
  if (m < 60) return `${m}m ago`;
  const h = Math.round(m / 60);
  if (h < 24) return `${h}h ago`;
  const days = Math.round(h / 24);
  if (days < 30) return `${days}d ago`;
  return new Date(iso).toLocaleDateString();
}

/** Tracks the width of an element (container queries for an embedded widget). */
export function useWidth(ref: { current: HTMLElement | null }): number {
  const [w, setW] = useState(1024);
  useEffect(() => {
    const el = ref.current;
    if (!el || typeof ResizeObserver === 'undefined') return;
    const ro = new ResizeObserver(([e]) => setW(e.contentRect.width));
    ro.observe(el);
    return () => ro.disconnect();
  }, []);
  return w;
}

export function Dialog(props: { title: string; description?: string; onClose: () => void; children: ComponentChildren; footer?: ComponentChildren; wide?: boolean }) {
  const ref = useRef<HTMLDivElement>(null);
  useEffect(() => {
    const el = ref.current;
    const first = el?.querySelector<HTMLElement>('textarea, input, select, button.primary, button');
    first?.focus();
    const onKey = (e: KeyboardEvent) => {
      if (e.key === 'Escape') {
        e.stopPropagation();
        props.onClose();
      }
      if (e.key === 'Tab' && el) {
        const items = [...el.querySelectorAll<HTMLElement>('button, input, select, textarea, [tabindex="0"]')].filter((x) => !x.hasAttribute('disabled'));
        if (!items.length) return;
        const root = el.getRootNode() as ShadowRoot;
        const active = root.activeElement;
        if (e.shiftKey && active === items[0]) {
          e.preventDefault();
          items[items.length - 1].focus();
        } else if (!e.shiftKey && active === items[items.length - 1]) {
          e.preventDefault();
          items[0].focus();
        }
      }
    };
    el?.addEventListener('keydown', onKey);
    return () => el?.removeEventListener('keydown', onKey);
  }, []);
  return (
    <div class="scrim" onPointerDown={(e) => e.target === e.currentTarget && props.onClose()}>
      <div class="dialog" role="dialog" aria-modal="true" aria-label={props.title} ref={ref} style={props.wide ? { width: 'min(640px, 100%)' } : undefined}>
        <header>
          <h2>{props.title}</h2>
          {props.description && <p>{props.description}</p>}
        </header>
        <div class="dbody">{props.children}</div>
        {props.footer && <footer>{props.footer}</footer>}
      </div>
    </div>
  );
}

export interface ToastState {
  message: string;
  error?: boolean;
  action?: { label: string; run: () => void };
}

export function Toast({ toast, onClose }: { toast: ToastState | null; onClose: () => void }) {
  useEffect(() => {
    if (!toast) return;
    const t = setTimeout(onClose, toast.error ? 7000 : 4000);
    return () => clearTimeout(t);
  }, [toast]);
  if (!toast) return null;
  return (
    <div class={`toast${toast.error ? ' err' : ''}`} role={toast.error ? 'alert' : 'status'}>
      <span>{toast.message}</span>
      {toast.action && (
        <button class="btn sm" onClick={() => { toast.action!.run(); onClose(); }}>
          {toast.action.label}
        </button>
      )}
      <button class="btn sm icon ghost" aria-label="Dismiss" onClick={onClose}>
        <Icon name="x" size={14} />
      </button>
    </div>
  );
}

export function NodeIcon({ meta, size }: { meta: NodeMeta; size?: 'sm' | 'md' }) {
  return <ActionIcon icon={meta.icon} color={meta.color} size={size} />;
}

export const isMac = () => typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
export const modKey = () => (isMac() ? '⌘' : 'Ctrl');

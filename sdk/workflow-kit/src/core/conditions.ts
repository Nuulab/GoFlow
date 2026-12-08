import { deepEqual } from './schema';
import { formatValue, lookup, REF_ROOTS, resolve, singleRef, splitPath } from './templates';
import type { Condition, Rule } from './types';

/** Operators with labels, in menu order. Unary operators take no right side. */
export const OPS: { op: string; label: string; unary?: boolean }[] = [
  { op: 'eq', label: 'equals' },
  { op: 'neq', label: 'does not equal' },
  { op: 'gt', label: 'is greater than' },
  { op: 'gte', label: 'is at least' },
  { op: 'lt', label: 'is less than' },
  { op: 'lte', label: 'is at most' },
  { op: 'contains', label: 'contains' },
  { op: 'not_contains', label: 'does not contain' },
  { op: 'starts_with', label: 'starts with' },
  { op: 'ends_with', label: 'ends with' },
  { op: 'in', label: 'is one of' },
  { op: 'not_in', label: 'is not one of' },
  { op: 'exists', label: 'exists', unary: true },
  { op: 'not_exists', label: 'does not exist', unary: true },
  { op: 'empty', label: 'is empty', unary: true },
  { op: 'not_empty', label: 'is not empty', unary: true },
  { op: 'is_true', label: 'is true', unary: true },
  { op: 'is_false', label: 'is false', unary: true },
  { op: 'matches', label: 'matches regex' },
];

export const isUnary = (op: string) => OPS.some((o) => o.op === op && o.unary);
export const opLabel = (op: string) => OPS.find((o) => o.op === op)?.label ?? op;

function operand(s: string, scope: Record<string, unknown>): { value: unknown; found: boolean } {
  const ref = singleRef(s);
  if (ref) return lookup(scope, ref.path);
  if (!s.includes('{{')) {
    const p = splitPath(s);
    if (p.length && (REF_ROOTS as readonly string[]).includes(p[0])) return lookup(scope, p);
  }
  return { value: resolve(s, scope), found: true };
}

const isEmpty = (v: unknown) =>
  v === null || v === undefined || (typeof v === 'string' && v.trim() === '') ||
  (Array.isArray(v) && v.length === 0) || (typeof v === 'object' && v !== null && !Array.isArray(v) && Object.keys(v).length === 0);

function truthy(v: unknown): boolean {
  if (v === null || v === undefined) return false;
  if (typeof v === 'boolean') return v;
  if (typeof v === 'number') return v !== 0;
  if (typeof v === 'string') return !['', 'false', '0', 'no'].includes(v.trim().toLowerCase());
  if (Array.isArray(v)) return v.length > 0;
  if (typeof v === 'object') return Object.keys(v).length > 0;
  return true;
}

function toNumber(v: unknown): number | undefined {
  if (typeof v === 'number') return v;
  if (typeof v === 'boolean') return v ? 1 : 0;
  if (typeof v === 'string' && v.trim() !== '' && !Number.isNaN(Number(v))) return Number(v);
  return undefined;
}

export function valuesEqual(a: unknown, b: unknown): boolean {
  if (deepEqual(a, b)) return true;
  const an = toNumber(a);
  const bn = toNumber(b);
  if (an !== undefined && bn !== undefined && (typeof a === 'boolean') === (typeof b === 'boolean')) return an === bn;
  if (typeof a === 'boolean') return String(a) === formatValue(b).toLowerCase();
  if (typeof b === 'boolean') return formatValue(a).toLowerCase() === String(b);
  return false;
}

function compare(a: unknown, b: unknown): number | undefined {
  const an = toNumber(a);
  const bn = toNumber(b);
  if (an !== undefined && bn !== undefined) return Math.sign(an - bn);
  if (typeof a !== 'string' || typeof b !== 'string') return undefined;
  const at = Date.parse(a);
  const bt = Date.parse(b);
  if (!Number.isNaN(at) && !Number.isNaN(bt) && /\d{4}-\d{2}-\d{2}T/.test(a) && /\d{4}-\d{2}-\d{2}T/.test(b)) return Math.sign(at - bt);
  return a < b ? -1 : a > b ? 1 : 0;
}

function contains(h: unknown, n: unknown): boolean {
  if (typeof h === 'string') {
    if (Array.isArray(n)) return n.some((x) => h.includes(formatValue(x)));
    return h.includes(formatValue(n));
  }
  if (Array.isArray(h)) return h.some((x) => valuesEqual(x, n));
  if (h && typeof h === 'object') return formatValue(n) in (h as object);
  return false;
}

export function evaluateRule(r: Rule, scope: Record<string, unknown>): boolean {
  const { value: left, found } = operand(r.left, scope);
  const right = resolve(r.right, scope);
  switch (r.op) {
    case 'exists': return found && left !== null && left !== undefined;
    case 'not_exists': return !found || left === null || left === undefined;
    case 'empty': return isEmpty(left);
    case 'not_empty': return !isEmpty(left);
    case 'is_true': return truthy(left);
    case 'is_false': return !truthy(left);
    case 'eq': return valuesEqual(left, right);
    case 'neq': return !valuesEqual(left, right);
    case 'gt': case 'gte': case 'lt': case 'lte': {
      const c = compare(left, right);
      if (c === undefined) return false;
      return r.op === 'gt' ? c > 0 : r.op === 'gte' ? c >= 0 : r.op === 'lt' ? c < 0 : c <= 0;
    }
    case 'contains': return contains(left, right);
    case 'not_contains': return !contains(left, right);
    case 'starts_with': return formatValue(left).startsWith(formatValue(right));
    case 'ends_with': return formatValue(left).endsWith(formatValue(right));
    case 'in': return contains(right, left);
    case 'not_in': return !contains(right, left);
    case 'matches':
      try {
        return new RegExp(formatValue(right)).test(formatValue(left));
      } catch {
        return false;
      }
  }
  throw new Error(`unknown operator ${r.op}`);
}

export function evaluateCondition(c: Condition | undefined, scope: Record<string, unknown>): boolean {
  if (!c || !c.rules?.length) return true;
  return c.match === 'any' ? c.rules.some((r) => evaluateRule(r, scope)) : c.rules.every((r) => evaluateRule(r, scope));
}

/** Parses "30s", "15m", "2h", "3d", "1w", "1d12h" into milliseconds. */
export function parseDuration(s: string | undefined): number | undefined {
  if (!s) return undefined;
  const t = s.trim();
  if (!/^(\d+(\.\d+)?(w|d|h|ms|m|s|us|µs|ns))+$/.test(t)) return undefined;
  const unit: Record<string, number> = { w: 604800000, d: 86400000, h: 3600000, m: 60000, s: 1000, ms: 1, us: 0.001, 'µs': 0.001, ns: 0.000001 };
  let total = 0;
  for (const m of t.matchAll(/(\d+(?:\.\d+)?)(ms|us|µs|ns|w|d|h|m|s)/g)) total += Number(m[1]) * unit[m[2]];
  return total;
}

export function formatDuration(ms: number | undefined): string {
  if (ms === undefined || ms === null || Number.isNaN(ms)) return '';
  if (ms < 1000) return `${Math.round(ms)}ms`;
  const s = ms / 1000;
  if (s < 60) return `${s < 10 ? s.toFixed(1) : Math.round(s)}s`;
  const m = s / 60;
  if (m < 60) return `${Math.floor(m)}m ${Math.round(s % 60)}s`.replace(/ 0s$/, '');
  const h = m / 60;
  if (h < 24) return `${Math.floor(h)}h ${Math.round(m % 60)}m`.replace(/ 0m$/, '');
  return `${Math.floor(h / 24)}d ${Math.round(h % 24)}h`.replace(/ 0h$/, '');
}

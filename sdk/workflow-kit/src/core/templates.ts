/** Template references: {{event.data.email}}, {{steps.n2.output.id}}. Mirrors template.go. */

export const REF_ROOTS = ['event', 'steps', 'run', 'workflow', 'tenant', 'incoming'] as const;

export interface Ref {
  raw: string;
  path: string[];
  start: number;
  end: number;
}

const refRe = () => /\{\{\s*([^{}]*?)\s*\}\}/g;

export function splitPath(p: string): string[] {
  return p
    .replace(/\[/g, '.')
    .replace(/\]/g, '')
    .split('.')
    .map((s) => s.trim())
    .filter(Boolean);
}

export function parseRefs(s: string): Ref[] {
  if (typeof s !== 'string' || !s.includes('{{')) return [];
  const out: Ref[] = [];
  for (const m of s.matchAll(refRe())) {
    out.push({ raw: m[1], path: splitPath(m[1]), start: m.index!, end: m.index! + m[0].length });
  }
  return out;
}

/** The reference when `s` is exactly one `{{ ... }}`. */
export function singleRef(s: string): Ref | undefined {
  const t = s.trim();
  const m = /^\{\{\s*([^{}]*?)\s*\}\}$/.exec(t);
  return m ? { raw: m[1], path: splitPath(m[1]), start: 0, end: t.length } : undefined;
}

export function containsRef(v: unknown): boolean {
  if (typeof v === 'string') return v.includes('{{');
  if (Array.isArray(v)) return v.some(containsRef);
  if (v && typeof v === 'object') return Object.values(v).some(containsRef);
  return false;
}

export function lookup(root: unknown, path: string[]): { value: unknown; found: boolean } {
  let cur: any = root;
  for (const seg of path) {
    if (Array.isArray(cur)) {
      if (seg === 'length') return { value: cur.length, found: true };
      const i = Number(seg);
      if (!Number.isInteger(i) || i < 0 || i >= cur.length) return { value: undefined, found: false };
      cur = cur[i];
    } else if (cur && typeof cur === 'object') {
      if (!(seg in cur)) return { value: undefined, found: false };
      cur = cur[seg];
    } else {
      return { value: undefined, found: false };
    }
  }
  return { value: cur, found: true };
}

export function formatValue(v: unknown): string {
  if (v === null || v === undefined) return '';
  if (typeof v === 'string') return v;
  if (typeof v === 'number' || typeof v === 'boolean') return String(v);
  return JSON.stringify(v);
}

/** Resolves templates in strings (also nested in objects and arrays). */
export function resolve(v: unknown, scope: Record<string, unknown>): unknown {
  if (typeof v === 'string') {
    if (!v.includes('{{')) return v;
    const single = singleRef(v);
    if (single) return lookup(scope, single.path).value ?? null;
    return v.replace(refRe(), (_m, p: string) => formatValue(lookup(scope, splitPath(p)).value));
  }
  if (Array.isArray(v)) return v.map((x) => resolve(x, scope));
  if (v && typeof v === 'object') {
    return Object.fromEntries(Object.entries(v).map(([k, x]) => [k, resolve(x, scope)]));
  }
  return v;
}

/**
 * Finds the reference being typed at `caret` ("Hello {{event.da|"), for
 * autocomplete. Returns the partial path and where the `{{` starts.
 */
export function refAtCaret(text: string, caret: number): { partial: string; start: number } | undefined {
  const before = text.slice(0, caret);
  const open = before.lastIndexOf('{{');
  if (open < 0) return undefined;
  const close = before.indexOf('}}', open);
  if (close >= 0) return undefined;
  const partial = before.slice(open + 2).trimStart();
  if (/[{}]/.test(partial)) return undefined;
  return { partial, start: open };
}

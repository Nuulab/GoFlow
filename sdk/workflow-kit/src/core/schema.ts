import type { JSONSchema } from './types';

/** One schema violation; path "" is the value itself. Mirrors pkg/workflowkit/schema.go. */
export interface SchemaError {
  path: string;
  message: string;
}

export function jsonType(v: unknown): string {
  if (v === null || v === undefined) return 'null';
  if (typeof v === 'boolean') return 'boolean';
  if (typeof v === 'number') return Number.isInteger(v) ? 'integer' : 'number';
  if (typeof v === 'string') return 'string';
  if (Array.isArray(v)) return 'array';
  if (typeof v === 'object') return 'object';
  return 'unknown';
}

export function schemaTypes(s: JSONSchema | undefined): string[] {
  if (!s) return [];
  const t = s.type;
  if (typeof t === 'string') return [t];
  if (Array.isArray(t)) return t.filter((x) => typeof x === 'string');
  return [];
}

export function typeAllowed(allowed: string[], actual: string): boolean {
  if (allowed.length === 0) return true;
  return allowed.some((a) => a === actual || (a === 'number' && actual === 'integer'));
}

const join = (base: string, key: string) => (base ? `${base}.${key}` : key);

export function deepEqual(a: unknown, b: unknown): boolean {
  if (a === b) return true;
  if (typeof a !== typeof b || a === null || b === null || typeof a !== 'object') return false;
  if (Array.isArray(a) !== Array.isArray(b)) return false;
  if (Array.isArray(a)) {
    const bb = b as unknown[];
    return a.length === bb.length && a.every((x, i) => deepEqual(x, bb[i]));
  }
  const ka = Object.keys(a as object);
  const kb = Object.keys(b as object);
  return ka.length === kb.length && ka.every((k) => deepEqual((a as any)[k], (b as any)[k]));
}

const patternCache = new Map<string, RegExp | null>();
function pattern(p: string): RegExp | null {
  if (!patternCache.has(p)) {
    try {
      patternCache.set(p, new RegExp(p));
    } catch {
      patternCache.set(p, null);
    }
  }
  return patternCache.get(p)!;
}

function checkFormat(format: string, s: string): string {
  switch (format) {
    case 'email':
      return /^[^\s@<>()]+@[^\s@<>()]+\.[^\s@<>()]+$/.test(s) ? '' : 'must be an email address';
    case 'uri':
    case 'url':
      try {
        const u = new URL(s);
        return u.host ? '' : 'must be an absolute URL';
      } catch {
        return 'must be an absolute URL';
      }
    case 'date-time':
      return /^\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})$/.test(s) ? '' : 'must be an RFC 3339 date-time';
    case 'date':
      return /^\d{4}-\d{2}-\d{2}$/.test(s) ? '' : 'must be a date (YYYY-MM-DD)';
  }
  return '';
}

export function requiredKeys(s: JSONSchema | undefined): string[] {
  return Array.isArray(s?.required) ? s!.required.filter((x: unknown) => typeof x === 'string') : [];
}

/** Validates `v` against the JSON Schema subset the kit supports. */
export function validateValue(schema: JSONSchema | undefined, v: unknown, path = ''): SchemaError[] {
  const errs: SchemaError[] = [];
  walk(schema, v, path, errs);
  return errs;
}

function walk(s: JSONSchema | undefined, v: unknown, path: string, errs: SchemaError[]) {
  if (!s) return;
  const add = (message: string, p = path) => errs.push({ path: p, message });
  const actual = jsonType(v);
  const types = schemaTypes(s);
  if (!typeAllowed(types, actual)) {
    add(`expected ${types.join(' or ')}, got ${actual}`);
    return;
  }
  if (Array.isArray(s.enum) && !s.enum.some((e: unknown) => deepEqual(e, v))) {
    add(`must be one of ${s.enum.map((e: unknown) => JSON.stringify(e)).join(', ')}`);
  }
  if ('const' in s && !deepEqual(s.const, v)) add(`must be ${JSON.stringify(s.const)}`);
  if (typeof v === 'string') {
    const n = [...v].length;
    if (typeof s.minLength === 'number' && n < s.minLength) add(s.minLength === 1 ? 'is required' : `must be at least ${s.minLength} characters`);
    if (typeof s.maxLength === 'number' && n > s.maxLength) add(`must be at most ${s.maxLength} characters`);
    if (typeof s.pattern === 'string' && s.pattern) {
      const re = pattern(s.pattern);
      if (re && !re.test(v)) add(`does not match pattern ${s.pattern}`);
    }
    if (typeof s.format === 'string' && v !== '') {
      const msg = checkFormat(s.format, v);
      if (msg) add(msg);
    }
  } else if (typeof v === 'number') {
    if (typeof s.minimum === 'number' && v < s.minimum) add(`must be ≥ ${s.minimum}`);
    if (typeof s.maximum === 'number' && v > s.maximum) add(`must be ≤ ${s.maximum}`);
    if (typeof s.exclusiveMinimum === 'number' && v <= s.exclusiveMinimum) add(`must be > ${s.exclusiveMinimum}`);
    if (typeof s.exclusiveMaximum === 'number' && v >= s.exclusiveMaximum) add(`must be < ${s.exclusiveMaximum}`);
  } else if (Array.isArray(v)) {
    if (typeof s.minItems === 'number' && v.length < s.minItems) add(`must have at least ${s.minItems} items`);
    if (typeof s.maxItems === 'number' && v.length > s.maxItems) add(`must have at most ${s.maxItems} items`);
    if (s.items && typeof s.items === 'object') v.forEach((x, i) => walk(s.items, x, `${path}[${i}]`, errs));
  } else if (v && typeof v === 'object') {
    const obj = v as Record<string, unknown>;
    for (const r of requiredKeys(s)) {
      if (obj[r] === undefined || obj[r] === null) add('is required', join(path, r));
    }
    const props = (s.properties ?? {}) as Record<string, JSONSchema>;
    for (const k of Object.keys(obj).sort()) {
      const ps = props[k];
      if (!ps) {
        if (s.additionalProperties === false) add('is not allowed', join(path, k));
        else if (s.additionalProperties && typeof s.additionalProperties === 'object') walk(s.additionalProperties, obj[k], join(path, k), errs);
        continue;
      }
      if ((obj[k] === null || obj[k] === undefined) && !typeAllowed(schemaTypes(ps), 'null')) continue;
      walk(ps, obj[k], join(path, k), errs);
    }
  }
}

const isIndex = (s: string) => /^\d+$/.test(s);

/** Sub-schema at a path, or undefined when the schema does not describe it. */
export function schemaAt(s: JSONSchema | undefined, path: string[]): JSONSchema | undefined {
  let cur = s;
  for (const seg of path) {
    if (!cur) return undefined;
    if (cur.items && typeof cur.items === 'object' && isIndex(seg)) {
      cur = cur.items;
      continue;
    }
    let next = cur.properties?.[seg];
    if (!next && cur.additionalProperties && typeof cur.additionalProperties === 'object') next = cur.additionalProperties;
    cur = next;
  }
  return cur;
}

/** Short type label for autocomplete ("string", "number", "string[]"). */
export function schemaTypeName(s: JSONSchema | undefined): string {
  const types = schemaTypes(s);
  if (types.length === 0) return s?.properties ? 'object' : 'any';
  if (types[0] === 'array' && s?.items) return `${schemaTypeName(s.items)}[]`;
  return types[0];
}

/**
 * A faithful TypeScript port of `workflow.ParseCron` / `CronExpression.Next`
 * from pkg/workflow/cron.go, so the playground shows exactly what the Go
 * scheduler will do.
 */

export interface CronExpression {
  minute: number[];
  hour: number[];
  dayOfMonth: number[];
  month: number[];
  dayOfWeek: number[];
  /** `@every` interval in milliseconds; undefined for calendar expressions. */
  every?: number;
}

export type ParseResult = { ok: true; expr: CronExpression; normalized: string } | { ok: false; error: string };

const MACROS: Record<string, string> = {
  '@yearly': '0 0 1 1 *',
  '@annually': '0 0 1 1 *',
  '@monthly': '0 0 1 * *',
  '@weekly': '0 0 * * 0',
  '@daily': '0 0 * * *',
  '@midnight': '0 0 * * *',
  '@hourly': '0 * * * *',
};

const MONTH_NAMES: Record<string, number> = {
  JAN: 1, FEB: 2, MAR: 3, APR: 4, MAY: 5, JUN: 6, JUL: 7, AUG: 8, SEP: 9, OCT: 10, NOV: 11, DEC: 12,
};
const DAY_NAMES: Record<string, number> = { SUN: 0, MON: 1, TUE: 2, WED: 3, THU: 4, FRI: 5, SAT: 6 };

/** Most days a month can have (February counts 29). Index 1 = January. */
const MAX_DAYS_IN_MONTH = [0, 31, 29, 31, 30, 31, 30, 31, 31, 30, 31, 30, 31];

/** Go's strconv.Atoi: optional sign followed by decimal digits only. */
function atoi(s: string): number {
  if (!/^[+-]?\d+$/.test(s)) throw new Error(`strconv.Atoi: parsing "${s}": invalid syntax`);
  return Number.parseInt(s, 10);
}

function parseValue(s: string, names?: Record<string, number>): number {
  const named = names?.[s.toUpperCase()];
  return named ?? atoi(s);
}

/** Go's fmt %v of an []int, e.g. [4 6 9 11]. */
const goList = (values: number[]) => `[${values.join(' ')}]`;

function parseField(field: string, min: number, max: number, names?: Record<string, number>): number[] {
  const values = new Set<number>();
  for (const part of field.split(',')) {
    if (part === '') throw new Error(`empty list element in "${field}"`);
    const slash = part.indexOf('/');
    const hasStep = slash >= 0;
    const rangePart = hasStep ? part.slice(0, slash) : part;
    let step = 1;
    if (hasStep) {
      const n = atoi(part.slice(slash + 1));
      if (n <= 0) throw new Error(`invalid step ${n}: must be positive`);
      step = n;
    }

    let start: number;
    let end: number;
    if (rangePart === '*') {
      start = min;
      end = max;
    } else if (rangePart.includes('-')) {
      const bounds = rangePart.split('-');
      if (bounds.length !== 2) throw new Error(`invalid range: ${rangePart}`);
      start = parseValue(bounds[0], names);
      end = parseValue(bounds[1], names);
      if (start > end) throw new Error(`invalid range ${rangePart}: start > end`);
      if (start < min || end > max) throw new Error(`range ${rangePart} out of bounds [${min}, ${max}]`);
    } else {
      const v = parseValue(rangePart, names);
      if (v < min || v > max) throw new Error(`value ${v} out of range [${min}, ${max}]`);
      start = v;
      // "a/n" means a, a+n, ... up to the maximum.
      end = hasStep ? max : v;
    }
    for (let i = start; i <= end; i += step) values.add(i);
  }
  return [...values].sort((a, b) => a - b);
}

/** Day-of-week 7 is Sunday. */
const normalizeDow = (values: number[]) => [...new Set(values.map((v) => (v === 7 ? 0 : v)))].sort((a, b) => a - b);

const domRestricted = (c: CronExpression) => c.dayOfMonth.length < 31;
const dowRestricted = (c: CronExpression) => c.dayOfWeek.length < 7;

const UNIT_MS: Record<string, number> = {
  ns: 1e-6,
  us: 1e-3,
  'µs': 1e-3,
  ms: 1,
  s: 1000,
  m: 60_000,
  h: 3_600_000,
};

/** Go's time.ParseDuration (e.g. "90m", "1h30m", "1.5h"). Returns milliseconds. */
export function parseGoDuration(input: string): number {
  if (input === '0') return 0;
  const re = /(\d+(?:\.\d*)?|\.\d+)(ns|us|µs|ms|s|m|h)/gy;
  let total = 0;
  let consumed = 0;
  const sign = input.startsWith('-') ? -1 : 1;
  const body = input.replace(/^[+-]/, '');
  if (!body) throw new Error(`time: invalid duration "${input}"`);
  let match: RegExpExecArray | null;
  while ((match = re.exec(body))) {
    total += Number.parseFloat(match[1]) * UNIT_MS[match[2]];
    consumed = re.lastIndex;
  }
  if (consumed !== body.length) throw new Error(`time: invalid duration "${input}"`);
  return sign * total;
}

function parseEvery(duration: string): CronExpression {
  let ms: number;
  try {
    ms = parseGoDuration(duration);
  } catch (e) {
    throw new Error(`invalid duration: ${(e as Error).message}`);
  }
  if (ms < 1000) throw new Error('duration must be at least 1s');
  return { minute: [], hour: [], dayOfMonth: [], month: [], dayOfWeek: [], every: ms };
}

export function parseCron(input: string): ParseResult {
  let expression = input.trim();
  expression = MACROS[expression.toLowerCase()] ?? expression;
  try {
    if (expression.toLowerCase().startsWith('@every ')) {
      return { ok: true, expr: parseEvery(expression.slice('@every '.length).trim()), normalized: expression };
    }
    const parts = expression.split(/\s+/).filter(Boolean);
    if (parts.length !== 5) return { ok: false, error: `expected 5 fields, got ${parts.length}` };
    const labels = ['minute', 'hour', 'day of month', 'month', 'day of week'] as const;
    const bounds: [number, number][] = [[0, 59], [0, 23], [1, 31], [1, 12], [0, 7]];
    const names = [undefined, undefined, undefined, MONTH_NAMES, DAY_NAMES];
    const fields = parts.map((p, i) => {
      try {
        return parseField(p, bounds[i][0], bounds[i][1], names[i]);
      } catch (e) {
        throw new Error(`${labels[i]}: ${(e as Error).message}`);
      }
    });
    const expr: CronExpression = {
      minute: fields[0],
      hour: fields[1],
      dayOfMonth: fields[2],
      month: fields[3],
      dayOfWeek: normalizeDow(fields[4]),
    };
    // Reject expressions whose day-of-month never occurs in a selected month.
    if (domRestricted(expr) && !dowRestricted(expr) && !expr.month.some((m) => expr.dayOfMonth[0] <= MAX_DAYS_IN_MONTH[m])) {
      throw new Error(
        `expression never matches: day of month ${goList(expr.dayOfMonth)} never occurs in month(s) ${goList(expr.month)}`,
      );
    }
    return { ok: true, normalized: parts.join(' '), expr };
  } catch (e) {
    return { ok: false, error: (e as Error).message };
  }
}

/** Standard cron rule: OR when both day fields are restricted, else AND. */
function dayMatches(c: CronExpression, t: Date): boolean {
  const dom = c.dayOfMonth.includes(t.getDate());
  const dow = c.dayOfWeek.includes(t.getDay());
  return domRestricted(c) && dowRestricted(c) ? dom || dow : dom && dow;
}

/** Nine years covers the longest gap between February 29ths. */
const MAX_SEARCH_DAYS = 9 * 366;

/**
 * Next matching minute strictly after `from` (local time), or null if none
 * within nine years (like Go). `@every` returns from + interval: the Go
 * scheduler anchors the interval at the moment the schedule is added.
 */
export function nextRun(c: CronExpression, from: Date): Date | null {
  if (c.every) return new Date(from.getTime() + c.every);
  const base = new Date(from.getFullYear(), from.getMonth(), from.getDate(), from.getHours(), from.getMinutes());
  const t = new Date(base.getTime() + 60_000);
  const [y, m, d] = [t.getFullYear(), t.getMonth(), t.getDate()];
  for (let i = 0; i < MAX_SEARCH_DAYS; i++) {
    const day = new Date(y, m, d + i);
    if (!c.month.includes(day.getMonth() + 1) || !dayMatches(c, day)) continue;
    for (const h of c.hour) {
      for (const mi of c.minute) {
        const cand = new Date(day.getFullYear(), day.getMonth(), day.getDate(), h, mi);
        // Skipped by a DST transition.
        if (cand.getHours() !== h || cand.getMinutes() !== mi || cand.getDate() !== day.getDate()) continue;
        if (cand < t) continue;
        return cand;
      }
    }
  }
  return null;
}

export function nextRuns(c: CronExpression, from: Date, count: number): Date[] {
  const runs: Date[] = [];
  let cursor = from;
  for (let i = 0; i < count; i++) {
    const next = nextRun(c, cursor);
    if (!next) break;
    runs.push(next);
    cursor = next;
  }
  return runs;
}

/** Behaviours worth knowing before deploying a schedule. */
export function quirks(input: string, expr: CronExpression): string[] {
  const notes: string[] = [];
  if (expr.every) {
    notes.push(
      '@every runs at exactly this interval, anchored at the moment cron.Add (or Enable) is called, not at clock boundaries. The preview assumes the schedule is added now. Schedules live in memory: a process restart re-anchors them.',
    );
    return notes;
  }
  const fields = input.trim().split(/\s+/);
  if (domRestricted(expr) && dowRestricted(expr)) {
    notes.push(
      'Both day-of-month and day-of-week are restricted, so a day matches when EITHER field matches (standard cron OR rule). For example 0 9 1-7 * 1 runs on days 1–7 and on every Monday, not only on the first Monday.',
    );
  }
  if (fields.length === 5) {
    const fullDom = fields[2] !== '*' && !domRestricted(expr) && dowRestricted(expr);
    const fullDow = fields[4] !== '*' && !dowRestricted(expr) && domRestricted(expr);
    if (fullDom || fullDow) {
      notes.push(
        'A day field that covers its whole range (like 1-31 or 0-6) counts as unrestricted, so the other day field alone decides. Vixie cron would treat it as restricted and apply the OR rule.',
      );
    }
  }
  return notes;
}

const DOW = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'];
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** e.g. 5_400_000 -> "1h 30m"; sub-second remainders are dropped. */
function formatInterval(ms: number): string {
  const total = Math.floor(ms / 1000);
  const units: [number, string][] = [
    [Math.floor(total / 86_400), 'd'],
    [Math.floor((total % 86_400) / 3600), 'h'],
    [Math.floor((total % 3600) / 60), 'm'],
    [total % 60, 's'],
  ];
  return units
    .filter(([n]) => n > 0)
    .map(([n, u]) => `${n}${u}`)
    .join(' ');
}

function list(values: number[], all: number, fmt: (v: number) => string) {
  if (values.length === all) return null;
  if (values.length > 8) return `${values.length} values`;
  return values.map(fmt).join(', ');
}

/** Short human description of a parsed expression. */
export function describe(expr: CronExpression): string {
  if (expr.every) return `Every ${formatInterval(expr.every)}, counted from when the schedule is added`;
  const pad = (n: number) => String(n).padStart(2, '0');
  let when: string;
  if (expr.minute.length === 60 && expr.hour.length === 24) when = 'Every minute';
  else if (expr.hour.length === 24 && expr.minute.length > 1) {
    const step = expr.minute[1] - expr.minute[0];
    when = expr.minute.every((m, i) => m === i * step) ? `Every ${step} minutes` : `At minutes ${list(expr.minute, 60, String)}`;
  } else if (expr.hour.length === 24) when = `Every hour at :${pad(expr.minute[0])}`;
  else if (expr.minute.length === 1 && expr.hour.length <= 4) {
    when = `At ${expr.hour.map((h) => `${pad(h)}:${pad(expr.minute[0])}`).join(', ')}`;
  } else {
    when = `At minute ${list(expr.minute, 60, String) ?? 'every'} past hour ${list(expr.hour, 24, String)}`;
  }
  const parts = [when];
  const dom = list(expr.dayOfMonth, 31, String);
  const mon = list(expr.month, 12, (m) => MONTHS[m - 1]);
  const dow = list(expr.dayOfWeek, 7, (d) => DOW[d]);
  if (dom) parts.push(`on day ${dom} of the month`);
  if (dow) parts.push(`${dom ? 'or' : 'on'} ${dow}`);
  if (mon) parts.push(`in ${mon}`);
  return parts.join(' ');
}

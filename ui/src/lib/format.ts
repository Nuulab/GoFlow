// Number, token, time and duration formatters.
// Every function treats a missing or unparsable value as unknown and returns
// null, so callers render "Unknown" instead of a misleading zero.

const DAY_MS = 86_400_000;
const WEEKDAYS = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];
const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec'];

/** Parses an RFC 3339 string or epoch ms. Go's zero time ("0001-01-01T00:00:00Z") is treated as absent. */
export function parseTime(value: string | number | Date | null | undefined): Date | null {
  if (value === null || value === undefined || value === '') return null;
  const d = value instanceof Date ? value : new Date(value);
  if (Number.isNaN(d.getTime())) return null;
  if (d.getUTCFullYear() <= 1) return null;
  return d;
}

const pad = (n: number) => String(n).padStart(2, '0');

/** "10:41:07": log and feed lines. */
export function clockTime(value: string | number | Date | null | undefined, ms = false): string | null {
  const d = parseTime(value);
  if (!d) return null;
  const base = `${pad(d.getHours())}:${pad(d.getMinutes())}:${pad(d.getSeconds())}`;
  return ms ? `${base}.${String(d.getMilliseconds()).padStart(3, '0')}` : base;
}

function startOfDay(d: Date): number {
  return new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime();
}

/** "12 Nov", "12 Nov 2025", with the time when asked. */
export function shortDate(value: string | number | Date | null | undefined, withTime = false, now = new Date()): string | null {
  const d = parseTime(value);
  if (!d) return null;
  const day = `${d.getDate()} ${MONTHS[d.getMonth()]}`;
  const year = d.getFullYear() === now.getFullYear() ? '' : ` ${d.getFullYear()}`;
  const time = withTime ? ` ${pad(d.getHours())}:${pad(d.getMinutes())}` : '';
  return `${day}${year}${time}`;
}

/**
 * The relative forms: "just now", "4 min ago", "Today 08:15",
 * "Yesterday 17:02", "Mon 06:00", "12 Nov", "12 Nov 2025".
 */
export function relativeTime(value: string | number | Date | null | undefined, now = new Date()): string | null {
  const d = parseTime(value);
  if (!d) return null;
  const diff = now.getTime() - d.getTime();
  if (diff >= 0 && diff < 60_000) return 'just now';
  if (diff >= 0 && diff < 3_600_000) return `${Math.floor(diff / 60_000)} min ago`;
  const hm = `${pad(d.getHours())}:${pad(d.getMinutes())}`;
  const days = Math.round((startOfDay(now) - startOfDay(d)) / DAY_MS);
  if (days === 0) return `Today ${hm}`;
  if (days === 1) return `Yesterday ${hm}`;
  if (days > 1 && days < 7) return `${WEEKDAYS[d.getDay()]} ${hm}`;
  return shortDate(d, false, now);
}

/** Full RFC 3339 time with zone, for tooltips and `<time datetime>`. */
export function isoTime(value: string | number | Date | null | undefined): string | null {
  const d = parseTime(value);
  return d ? d.toISOString() : null;
}

/**
 * Durations: "4 s" under a minute (with ms precision under 1s: "320 ms"),
 * "1m 12s", "42m", "5h 32m", "2h 02m", "3 days" past 48 hours.
 */
export function duration(ms: number | null | undefined): string | null {
  if (ms === null || ms === undefined || !Number.isFinite(ms) || ms < 0) return null;
  if (ms < 1000) return `${Math.round(ms)} ms`;
  const s = ms / 1000;
  if (s < 10) return `${s.toFixed(1).replace(/\.0$/, '')} s`;
  if (s < 60) return `${Math.floor(s)} s`;
  const totalMin = Math.floor(s / 60);
  if (totalMin < 60) {
    const sec = Math.floor(s % 60);
    return sec ? `${totalMin}m ${pad(sec)}s` : `${totalMin}m`;
  }
  const h = Math.floor(totalMin / 60);
  if (h >= 48) return `${Math.floor(h / 24)} days`;
  return `${h}h ${pad(totalMin % 60)}m`;
}

/** Milliseconds between two times; `end` defaults to now for open spans. */
export function elapsed(start: string | null | undefined, end?: string | null, now = Date.now()): number | null {
  const s = parseTime(start);
  if (!s) return null;
  const e = parseTime(end ?? null);
  return (e ? e.getTime() : now) - s.getTime();
}

/** Tokens: "820", "412k", "1.5M". */
export function tokens(n: number | null | undefined): string | null {
  if (n === null || n === undefined || !Number.isFinite(n)) return null;
  const abs = Math.abs(n);
  if (abs < 1000) return String(Math.round(n));
  if (abs < 1_000_000) return `${trimZero((n / 1000).toFixed(abs < 10_000 ? 1 : 0))}k`;
  return `${trimZero((n / 1_000_000).toFixed(1))}M`;
}

function trimZero(s: string): string {
  return s.replace(/\.0$/, '');
}

/** Counts with thousands separators: "1,204". */
export function count(n: number | null | undefined): string | null {
  if (n === null || n === undefined || !Number.isFinite(n)) return null;
  return Math.round(n).toLocaleString('en-GB');
}

/** Whole percentages, one decimal under 10% where it matters ("2.4%"). */
export function percent(ratio: number | null | undefined, precise = false): string | null {
  if (ratio === null || ratio === undefined || !Number.isFinite(ratio)) return null;
  const p = ratio * 100;
  if (precise && p > 0 && p < 10) return `${p.toFixed(1)}%`;
  return `${Math.round(p)}%`;
}

/** Estimated cost in US dollars, as the gateway reports it. */
export function usd(n: number | null | undefined): string | null {
  if (n === null || n === undefined || !Number.isFinite(n)) return null;
  if (n === 0) return '$0';
  if (n < 0.01) return `$${n.toFixed(4)}`;
  return `$${n.toFixed(2)}`;
}

/** First 7 characters of a SHA. */
export function shortSha(sha: string | null | undefined): string | null {
  return sha ? sha.slice(0, 7) : null;
}

/** Shortens a long id in the middle: "9f2c4e1a…5f60". The full id goes in a tooltip. */
export function shortId(id: string | null | undefined, keep = 8): string | null {
  if (!id) return null;
  if (id.length <= keep * 2 + 1) return id;
  return `${id.slice(0, keep)}…${id.slice(-4)}`;
}

/** Pretty JSON for MonoBlocks; strings that hold JSON are parsed first. */
export function prettyJson(value: unknown): string {
  if (value === undefined) return '';
  if (typeof value === 'string') {
    const t = value.trim();
    if ((t.startsWith('{') && t.endsWith('}')) || (t.startsWith('[') && t.endsWith(']'))) {
      try {
        return JSON.stringify(JSON.parse(t), null, 2);
      } catch {
        return value;
      }
    }
    return value;
  }
  try {
    return JSON.stringify(value, null, 2);
  } catch {
    return String(value);
  }
}

/** Strips ANSI escape codes from log text (text only). */
export function stripAnsi(s: string): string {
  // eslint-disable-next-line no-control-regex
  return s.replace(/\u001b\[[0-9;?]*[ -/]*[@-~]/g, '');
}

/** "since" values for the trace filter: a relative window to an RFC 3339 time. */
export const timeWindows = [
  { value: '15m', label: 'Last 15 min', ms: 15 * 60_000 },
  { value: '1h', label: 'Last hour', ms: 3_600_000 },
  { value: '6h', label: 'Last 6 hours', ms: 6 * 3_600_000 },
  { value: '24h', label: 'Last 24 hours', ms: DAY_MS },
  { value: '7d', label: 'Last 7 days', ms: 7 * DAY_MS },
  { value: 'all', label: 'Any time', ms: 0 },
] as const;

export function sinceFromWindow(window: string, now = Date.now()): string | undefined {
  const w = timeWindows.find((x) => x.value === window);
  if (!w || !w.ms) return undefined;
  return new Date(now - w.ms).toISOString();
}

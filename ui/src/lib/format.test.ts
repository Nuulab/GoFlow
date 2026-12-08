import { describe, expect, it } from 'vitest';
import { count, duration, elapsed, parseTime, percent, prettyJson, relativeTime, shortDate, shortId, sinceFromWindow, stripAnsi, tokens, usd } from './format';

describe('format', () => {
  const now = new Date(2026, 11, 7, 14, 0, 0); // Mon 7 Dec 2026 14:00 local

  it('treats Go zero time and garbage as unknown', () => {
    expect(parseTime('0001-01-01T00:00:00Z')).toBeNull();
    expect(parseTime('nope')).toBeNull();
    expect(parseTime(undefined)).toBeNull();
    expect(duration(undefined)).toBeNull();
    expect(tokens(Number.NaN)).toBeNull();
  });

  it('formats durations', () => {
    expect(duration(320)).toBe('320 ms');
    expect(duration(4_000)).toBe('4 s');
    expect(duration(4_500)).toBe('4.5 s');
    expect(duration(42_000)).toBe('42 s');
    expect(duration(72_000)).toBe('1m 12s');
    expect(duration(42 * 60_000)).toBe('42m');
    expect(duration((5 * 60 + 32) * 60_000)).toBe('5h 32m');
    expect(duration((2 * 60 + 2) * 60_000)).toBe('2h 02m');
    expect(duration(72 * 3_600_000)).toBe('3 days');
    expect(duration(-5)).toBeNull();
  });

  it('formats relative times', () => {
    expect(relativeTime(new Date(now.getTime() - 20_000), now)).toBe('just now');
    expect(relativeTime(new Date(now.getTime() - 4 * 60_000), now)).toBe('4 min ago');
    expect(relativeTime(new Date(2026, 11, 7, 8, 15), now)).toBe('Today 08:15');
    expect(relativeTime(new Date(2026, 11, 6, 17, 2), now)).toBe('Yesterday 17:02');
    expect(relativeTime(new Date(2026, 11, 3, 6, 0), now)).toBe('Thu 06:00');
    expect(relativeTime(new Date(2026, 10, 12, 6, 0), now)).toBe('12 Nov');
    expect(relativeTime(new Date(2025, 10, 12, 6, 0), now)).toBe('12 Nov 2025');
    expect(shortDate(new Date(2026, 10, 12, 14, 5), true, now)).toBe('12 Nov 14:05');
  });

  it('formats tokens, counts, percentages and money', () => {
    expect(tokens(820)).toBe('820');
    expect(tokens(412_318)).toBe('412k');
    expect(tokens(1_500_000)).toBe('1.5M');
    expect(tokens(2_000_000)).toBe('2M');
    expect(count(1204)).toBe('1,204');
    expect(percent(0.27)).toBe('27%');
    expect(percent(0.024, true)).toBe('2.4%');
    expect(usd(0.04656)).toBe('$0.05');
    expect(usd(0.004)).toBe('$0.0040');
  });

  it('computes elapsed time for open spans against now', () => {
    expect(elapsed('2026-12-07T10:00:00Z', '2026-12-07T10:00:05Z')).toBe(5000);
    expect(elapsed('2026-12-07T10:00:00Z', null, Date.parse('2026-12-07T10:01:00Z'))).toBe(60_000);
    expect(elapsed(undefined)).toBeNull();
  });

  it('shortens ids, strips ANSI and pretty-prints JSON strings', () => {
    expect(shortId('9f2c4e1ab7d34c0f8e6a1b2c3d4e5f60')).toBe('9f2c4e1a…5f60');
    expect(shortId('short')).toBe('short');
    expect(stripAnsi('\u001b[31mred\u001b[0m')).toBe('red');
    expect(prettyJson('{"a":1}')).toBe('{\n  "a": 1\n}');
    expect(prettyJson('plain text')).toBe('plain text');
  });

  it('turns a time window into a since timestamp', () => {
    expect(sinceFromWindow('1h', Date.parse('2026-12-07T10:00:00Z'))).toBe('2026-12-07T09:00:00.000Z');
    expect(sinceFromWindow('all')).toBeUndefined();
  });
});

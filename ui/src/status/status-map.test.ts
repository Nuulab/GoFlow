import { describe, expect, it } from 'vitest';
import { statusMap, statusOf, statusOrder } from './status-map';

describe('status map', () => {
  it('maps known values to a tone, glyph and label', () => {
    expect(statusOf('span', 'error')).toMatchObject({ tone: 'danger', glyph: 'x', label: 'Error', known: true });
    expect(statusOf('mission', 'awaiting_plan_approval')).toMatchObject({ tone: 'warn', glyph: 'hand', label: 'Plan review' });
    expect(statusOf('job', 'FAILED').known).toBe(true);
  });

  it('never shows an unknown value as good', () => {
    const s = statusOf('mission', 'teleporting');
    expect(s.known).toBe(false);
    expect(s.tone).toBe('neutral');
    expect(s.glyph).toBe('unknown');
    expect(s.label).toBe('Teleporting');
    expect(statusOf('health', 'unknown').tone).not.toBe('success');
    expect(statusOf('check', 'error').tone).not.toBe('success');
    expect(statusOf('stage', 'error').label).toBe('Not tested');
  });

  it('keeps every entry complete and labels in sentence case', () => {
    for (const [machine, values] of Object.entries(statusMap)) {
      for (const [value, entry] of Object.entries(values)) {
        expect(entry.label, `${machine}.${value}`).toMatch(/^[A-Z0-9]/);
        expect(entry.label, `${machine}.${value}`).not.toMatch(/_/);
      }
    }
  });

  it('orders board columns by the map, not alphabetically', () => {
    const order = statusOrder('work_order');
    expect(order.indexOf('new')).toBeLessThan(order.indexOf('ready'));
    expect(order.indexOf('ready')).toBeLessThan(order.indexOf('done'));
  });
});

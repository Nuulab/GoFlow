// Derives a provider's health from the gateway's stats. Never "Up" without
// evidence: no traffic yet is "No traffic yet", not healthy.
import type { GatewayProviderSummary } from '@/types/api';
import { parseTime } from '@/lib/format';

export type ProviderHealth = 'up' | 'degraded' | 'cooling' | 'down' | 'idle' | 'unknown';

export function providerHealth(p: GatewayProviderSummary, now = Date.now()): { value: ProviderHealth; reason: string; successRate: number | null } {
  const s = p.stats;
  if (!s) return { value: 'unknown', reason: 'The gateway reported no stats for this provider.', successRate: null };
  const cooldown = parseTime(s.cooldown_until ?? null);
  const successRate = s.requests > 0 ? s.successes / s.requests : null;
  if (cooldown && cooldown.getTime() > now) {
    return { value: 'cooling', reason: `Cooling down after failures until ${cooldown.toLocaleTimeString()}.`, successRate };
  }
  if (!s.requests) return { value: 'idle', reason: 'No requests yet, so its health is not known.', successRate };
  if (successRate !== null && successRate < 0.5) return { value: 'down', reason: `${s.failures} of ${s.requests} requests failed.`, successRate };
  if (successRate !== null && successRate < 0.95) return { value: 'degraded', reason: `${s.failures} of ${s.requests} requests failed.`, successRate };
  return { value: 'up', reason: `${s.successes} of ${s.requests} requests succeeded.`, successRate };
}

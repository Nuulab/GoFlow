// The status map: every value of every state the console
// shows, with its tone, glyph and label. Screens pass the machine and the raw
// value; they never choose a colour, an icon or a word for a state.
// A value the map does not know renders as the neutral "unknown" glyph with
// the raw value, never as a known or a good state ("Unknown is never good").

export type Tone = 'info' | 'success' | 'warn' | 'danger' | 'neutral' | 'muted';

export type Glyph =
  | 'dashed'
  | 'ring'
  | 'dot'
  | 'pie-1'
  | 'pie-2'
  | 'pie-3'
  | 'check'
  | 'x'
  | 'slash'
  | 'pause'
  | 'hand'
  | 'alert'
  | 'back'
  | 'merge'
  | 'fork'
  | 'flask'
  | 'clock'
  | 'unknown'
  | 'hatch'
  | 'live'
  | 'shield'
  | 'shield-alert'
  | 'none';

export interface StatusEntry {
  glyph: Glyph;
  tone: Tone;
  label: string;
}

type Machine = Record<string, StatusEntry>;

const e = (glyph: Glyph, tone: Tone, label: string): StatusEntry => ({ glyph, tone, label });

export const statusMap = {
  /** Trace spans (pkg/trace Status). */
  span: {
    running: e('live', 'info', 'Running'),
    ok: e('check', 'success', 'Ok'),
    error: e('x', 'danger', 'Error'),
    cancelled: e('x', 'muted', 'Cancelled'),
  },
  /** Queue jobs. */
  job: {
    pending: e('ring', 'neutral', 'Pending'),
    queued: e('ring', 'neutral', 'Queued'),
    scheduled: e('clock', 'neutral', 'Scheduled'),
    running: e('pie-2', 'info', 'Running'),
    processing: e('pie-2', 'info', 'Running'),
    retrying: e('back', 'warn', 'Retrying'),
    completed: e('check', 'success', 'Completed'),
    succeeded: e('check', 'success', 'Succeeded'),
    failed: e('x', 'danger', 'Failed'),
    dead: e('alert', 'danger', 'Dead'),
    cancelled: e('x', 'muted', 'Cancelled'),
  },
  /** Workflow runs. */
  workflow: {
    pending: e('ring', 'neutral', 'Pending'),
    running: e('live', 'info', 'Running'),
    paused: e('pause', 'warn', 'Paused'),
    waiting: e('hand', 'warn', 'Waiting'),
    suspended: e('hand', 'warn', 'Waiting'),
    completed: e('check', 'success', 'Completed'),
    failed: e('x', 'danger', 'Failed'),
    cancelled: e('x', 'muted', 'Cancelled'),
  },
  /** Managed agents. */
  agent: {
    idle: e('ring', 'muted', 'Idle'),
    running: e('live', 'info', 'Running'),
    stopped: e('x', 'muted', 'Stopped'),
  },
  /** Factory missions: mission status plus the factory's run states. */
  mission: {
    draft: e('dashed', 'muted', 'Draft'),
    queued: e('ring', 'neutral', 'Queued'),
    pending: e('ring', 'neutral', 'Pending'),
    planning: e('pie-1', 'info', 'Planning'),
    awaiting_plan_approval: e('hand', 'warn', 'Plan review'),
    approved: e('ring', 'info', 'Approved'),
    running: e('pie-2', 'info', 'Running'),
    in_progress: e('pie-2', 'info', 'In progress'),
    validating: e('pie-2', 'info', 'Validating'),
    awaiting_review: e('hand', 'warn', 'Awaiting review'),
    awaiting_approval: e('hand', 'warn', 'Needs approval'),
    needs_approval: e('hand', 'warn', 'Needs approval'),
    merge_queued: e('pie-3', 'info', 'Merge queued'),
    merging: e('pie-3', 'info', 'Merging'),
    changes_requested: e('back', 'warn', 'Changes requested'),
    merged: e('merge', 'success', 'Merged'),
    succeeded: e('check', 'success', 'Succeeded'),
    completed: e('check', 'success', 'Completed'),
    done: e('check', 'success', 'Done'),
    in_uat: e('flask', 'info', 'In UAT'),
    released: e('check', 'success', 'Released'),
    blocked: e('slash', 'danger', 'Blocked'),
    failed: e('x', 'danger', 'Failed'),
    cancelled: e('x', 'muted', 'Cancelled'),
  },
  /** Mission stages (plan, implement, validate, critic, qa, merge). */
  stage: {
    pending: e('dashed', 'muted', 'Pending'),
    queued: e('ring', 'neutral', 'Queued'),
    running: e('pie-2', 'info', 'Running'),
    in_progress: e('pie-2', 'info', 'Running'),
    waiting: e('hand', 'warn', 'Waiting on a person'),
    awaiting_approval: e('hand', 'warn', 'Waiting on a person'),
    passed: e('check', 'success', 'Passed'),
    pass: e('check', 'success', 'Passed'),
    ok: e('check', 'success', 'Passed'),
    succeeded: e('check', 'success', 'Passed'),
    completed: e('check', 'success', 'Passed'),
    done: e('check', 'success', 'Passed'),
    failed: e('x', 'danger', 'Failed'),
    fail: e('x', 'danger', 'Failed'),
    error: e('alert', 'warn', 'Not tested'),
    blocked: e('slash', 'danger', 'Blocked'),
    skipped: e('hatch', 'muted', 'Skipped'),
    not_required: e('hatch', 'muted', 'Not required'),
    cancelled: e('x', 'muted', 'Cancelled'),
  },
  /** Factory work orders: work order status, plus common tracker states. */
  work_order: {
    draft: e('dashed', 'muted', 'Draft'),
    new: e('dashed', 'muted', 'New'),
    open: e('ring', 'neutral', 'Open'),
    todo: e('ring', 'neutral', 'To do'),
    backlog: e('dashed', 'muted', 'Backlog'),
    approved: e('ring', 'neutral', 'Approved'),
    ready: e('dot', 'info', 'Ready'),
    planning: e('pie-1', 'info', 'Planning'),
    plan_review: e('hand', 'warn', 'Plan review'),
    in_progress: e('pie-2', 'info', 'In progress'),
    in_mission: e('pie-2', 'info', 'In mission'),
    in_review: e('pie-3', 'info', 'In review'),
    review: e('pie-3', 'info', 'In review'),
    uat: e('flask', 'info', 'UAT'),
    done: e('check', 'success', 'Done'),
    completed: e('check', 'success', 'Done'),
    blocked: e('slash', 'danger', 'Blocked'),
    failed: e('x', 'danger', 'Failed'),
    cancelled: e('x', 'muted', 'Cancelled'),
    split: e('fork', 'neutral', 'Split'),
  },
  /** Approvals. */
  approval: {
    pending: e('hand', 'warn', 'Pending'),
    approved: e('check', 'success', 'Approved'),
    changes_requested: e('back', 'warn', 'Changes requested'),
    rejected: e('x', 'danger', 'Rejected'),
    superseded: e('ring', 'muted', 'Superseded'),
    waived: e('check', 'muted', 'Waived'),
    auto_approved: e('check', 'success', 'Approved by rule'),
    lapsed: e('clock', 'muted', 'Lapsed'),
    expired: e('clock', 'muted', 'Expired'),
  },
  /** One check of a receipt. */
  check: {
    pass: e('check', 'success', 'Passed'),
    fail: e('x', 'danger', 'Failed'),
    error: e('alert', 'warn', 'Not tested'),
    skipped: e('hatch', 'muted', 'Skipped'),
    running: e('pie-2', 'info', 'Running'),
    pending: e('dashed', 'muted', 'Not run'),
  },
  /** Receipt verdict, plus the derived signature states. */
  receipt: {
    pass: e('check', 'success', 'Receipt passed'),
    passed: e('check', 'success', 'Receipt passed'),
    fail: e('x', 'danger', 'Receipt failed'),
    failed: e('x', 'danger', 'Receipt failed'),
    error: e('alert', 'warn', 'Not tested'),
    not_testable: e('slash', 'danger', 'Not testable'),
    stale: e('clock', 'muted', 'Stale: new commit'),
    not_verified: e('alert', 'danger', 'Signature not verified'),
    verified: e('check', 'success', 'Signature verified'),
  },
  /** The merge decision of a mission. */
  merge_decision: {
    auto_merge: e('merge', 'success', 'Merge permitted'),
    permit: e('merge', 'success', 'Merge permitted'),
    needs_approval: e('hand', 'warn', 'Needs a person'),
    defer: e('hand', 'warn', 'Needs a person'),
    blocked: e('slash', 'danger', 'Not merging'),
    deny: e('slash', 'danger', 'Not merging'),
  },
  /** Risk tier of a work order or mission. */
  risk: {
    t0: e('shield', 'neutral', 'T0 · docs and tests'),
    t1: e('shield', 'info', 'T1 · display UI'),
    t2: e('shield-alert', 'warn', 'T2 · logic'),
    t3: e('shield-alert', 'danger', 'T3 · money, access, data, pipeline'),
  },
  /** Gateway provider and server health. */
  health: {
    up: e('check', 'success', 'Up'),
    ok: e('check', 'success', 'Healthy'),
    healthy: e('check', 'success', 'Healthy'),
    degraded: e('alert', 'warn', 'Degraded'),
    cooling: e('clock', 'warn', 'Cooling down'),
    down: e('x', 'danger', 'Down'),
    unknown: e('unknown', 'neutral', 'Unknown'),
    idle: e('ring', 'muted', 'No traffic yet'),
  },
  /** Upstream MCP servers. */
  mcp: {
    connected: e('check', 'success', 'Connected'),
    connecting: e('pie-1', 'info', 'Connecting'),
    disconnected: e('x', 'danger', 'Not connected'),
  },
  /** Generic on/off for settings and features. */
  feature: {
    on: e('check', 'success', 'On'),
    off: e('ring', 'muted', 'Off'),
    unavailable: e('unknown', 'neutral', 'Not available'),
  },
} satisfies Record<string, Machine>;

export type MachineName = keyof typeof statusMap;

const UNKNOWN: StatusEntry = { glyph: 'unknown', tone: 'neutral', label: 'Unknown' };

/** Looks a value up in a machine. Unknown values keep their raw text so nothing is hidden. */
export function statusOf(machine: MachineName, value: string | null | undefined): StatusEntry & { known: boolean; raw: string } {
  const raw = (value ?? '').toString();
  const key = raw.toLowerCase().trim();
  const entry = (statusMap[machine] as Machine)[key];
  if (entry) return { ...entry, known: true, raw };
  if (!raw) return { ...UNKNOWN, known: false, raw };
  return { ...UNKNOWN, label: humanize(raw), known: false, raw };
}

/** Order of a machine's values, used for board columns and list groups (never alphabetical). */
export function statusOrder(machine: MachineName): string[] {
  return Object.keys(statusMap[machine]);
}

export function humanize(raw: string): string {
  const s = raw.replace(/[_-]+/g, ' ').trim();
  return s.charAt(0).toUpperCase() + s.slice(1);
}

/** Tone classes: text colour for the label form, fill and text for the pill form. */
export const toneText: Record<Tone, string> = {
  info: 'text-info-text',
  success: 'text-success-text',
  warn: 'text-warn-text',
  danger: 'text-danger-text',
  neutral: 'text-neutral-text',
  muted: 'text-muted-foreground',
};

export const tonePill: Record<Tone, string> = {
  info: 'bg-info-subtle text-info-text',
  success: 'bg-success-subtle text-success-text',
  warn: 'bg-warn-subtle text-warn-text',
  danger: 'bg-danger-subtle text-danger-text',
  neutral: 'bg-neutral-subtle text-neutral-text',
  muted: 'bg-muted text-muted-foreground',
};

export const toneSolid: Record<Tone, string> = {
  info: 'bg-info text-info-foreground',
  success: 'bg-success text-success-foreground',
  warn: 'bg-warn text-warn-foreground',
  danger: 'bg-danger text-danger-foreground',
  neutral: 'bg-neutral text-neutral-foreground',
  muted: 'bg-muted text-muted-foreground',
};

/** Solid fill only (bars, dots), for SVG and timeline bars. */
export const toneFill: Record<Tone, string> = {
  info: 'bg-info',
  success: 'bg-success',
  warn: 'bg-warn',
  danger: 'bg-danger',
  neutral: 'bg-neutral',
  muted: 'bg-neutral',
};

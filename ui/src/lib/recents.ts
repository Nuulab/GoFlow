// The last items opened, for the command palette's Recent group.
export interface Recent {
  kind: 'trace' | 'job' | 'workflow' | 'agent' | 'mission' | 'project';
  id: string;
  label: string;
  to: string;
}

const KEY = 'goflow.console.recents';

export function getRecents(): Recent[] {
  try {
    const raw = JSON.parse(localStorage.getItem(KEY) ?? '[]') as unknown;
    if (!Array.isArray(raw)) return [];
    return raw.filter((r): r is Recent => !!r && typeof r === 'object' && typeof (r as Recent).to === 'string' && typeof (r as Recent).label === 'string').slice(0, 5);
  } catch {
    return [];
  }
}

export function pushRecent(r: Recent) {
  try {
    const next = [r, ...getRecents().filter((x) => x.to !== r.to)].slice(0, 5);
    localStorage.setItem(KEY, JSON.stringify(next));
  } catch {
    /* storage unavailable */
  }
}

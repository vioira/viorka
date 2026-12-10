import type { Session } from '@/api/auth';

const key = 'viorka.recent_visits';
export interface RecentVisit {
  path: string;
  label: string;
  description?: string;
}

type History = { owner: string; items: RecentVisit[] };
let memory: History | undefined;

// The fixed expiry identifies a login without storing its cookie or CSRF token.
export function recentVisitOwner(session: Session) {
  return JSON.stringify([session.user.id, session.user.role, session.expires_at]);
}

function validVisit(value: RecentVisit) {
  return (
    value &&
    typeof value.label === 'string' &&
    typeof value.path === 'string' &&
    /^\/[a-z]/.test(value.path) &&
    (value.description === undefined || typeof value.description === 'string')
  );
}

type Role = Session['user']['role'];

function allowedVisit(visit: RecentVisit, role: Role) {
  if (!validVisit(visit)) return false;
  if (role === 'admin') return true;
  const { pathname, searchParams } = new URL(visit.path, 'https://panel.invalid');
  const path = pathname.replace(/\/+$/, '');
  if (
    [
      '/nodes/public-status',
      '/operations/audit-logs',
      '/notification-settings',
      '/subscriptions',
    ].includes(path) ||
    path.startsWith('/subscriptions/members/') ||
    path.startsWith('/subscriptions/templates/')
  )
    return false;
  if (
    (path === '/nodes' && searchParams.has('create')) ||
    (path === '/proxy/certificates' && searchParams.has('upload')) ||
    (path.startsWith('/nodes/') &&
      (searchParams.get('tab') === 'ports' || searchParams.get('section') === 'security'))
  )
    return false;
  return (
    role !== 'viewer' ||
    !(
      ['/subscriptions/recovery', '/proxy/protocol-presets/new', '/proxy/outbounds/new'].includes(
        path,
      ) ||
      (path === '/proxy/relays' && searchParams.has('create'))
    )
  );
}

export function getRecentVisits(owner: string, role: Role): RecentVisit[] {
  if (memory?.owner === owner) return memory.items.filter((item) => allowedVisit(item, role));
  try {
    const raw = sessionStorage.getItem(key);
    const stored = raw ? JSON.parse(raw) : null;
    return stored?.owner === owner && Array.isArray(stored.items)
      ? stored.items.filter((item: RecentVisit) => allowedVisit(item, role)).slice(0, 5)
      : [];
  } catch {
    return [];
  }
}

export function recordRecentVisit(owner: string, role: Role, visit: RecentVisit) {
  if (!allowedVisit(visit, role)) return;
  const items = [
    visit,
    ...getRecentVisits(owner, role).filter((item) => item.path !== visit.path),
  ].slice(0, 5);
  memory = { owner, items };
  try {
    sessionStorage.setItem(key, JSON.stringify(memory));
  } catch {
    // Storage may be unavailable in private browsing.
  }
}

export function clearRecentVisits() {
  memory = undefined;
  try {
    sessionStorage.removeItem(key);
  } catch {
    // The in-memory history is already cleared.
  }
}

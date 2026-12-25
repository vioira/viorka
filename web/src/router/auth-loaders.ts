import { type LoaderFunctionArgs, redirect, type ShouldRevalidateFunction } from 'react-router';
import { getLoginSiteKey, getSession } from '@/api/auth';

export async function requireSession({ request }: LoaderFunctionArgs) {
  const session = await getSession(request.signal);
  if (!session) throw redirect('/login');
  return session;
}

export async function loginLoader({ request }: LoaderFunctionArgs) {
  const session = await getSession(request.signal);
  if (session) throw redirect('/overview');
  // 判定是否需要验证后再显示表单，避免首屏插入或移除整行。
  try {
    return { siteKey: await getLoginSiteKey(request.signal), error: null };
  } catch (error) {
    if (request.signal.aborted) throw error;
    return {
      siteKey: null,
      error: error instanceof Error ? error.message : '读取登录验证配置失败，请重试。',
    };
  }
}

const filterKeys: Record<string, readonly string[]> = {
  '/nodes': [
    'q',
    'state',
    'group',
    'tag',
    'tag_mode',
    'kind',
    'country',
    'engine',
    'billing',
    'shared',
    'sort',
    'pageIndex',
    'pageSize',
  ],
  '/proxy/protocol-presets': ['q', 'compat', 'pageIndex', 'pageSize'],
  '/proxy/outbounds': ['q', 'protocol', 'pageIndex', 'pageSize'],
  '/proxy/certificates': ['q', 'source', 'status', 'pageIndex', 'pageSize'],
  '/subscriptions': ['q', 'status', 'tags', 'tag_mode', 'untagged', 'pageIndex', 'pageSize'],
  '/subscriptions/rules': ['q'],
  '/subscriptions/templates': ['q', 'format', 'sort'],
  '/subscriptions/recovery': ['q', 'lens'],
  '/operations/tasks': ['q', 'state', 'node', 'op', 'window', 'pageIndex', 'pageSize'],
  '/operations/audit-logs': [
    'q',
    'actor',
    'kind',
    'action',
    'resource',
    'window',
    'pageIndex',
    'pageSize',
  ],
  '/users': ['q', 'lens', 'pageIndex', 'pageSize'],
  '/overview': ['range', 'traffic', 'insight'],
  '/proxy/services': ['q', 'status', 'node', 'engine', 'access', 'pageIndex', 'pageSize'],
  '/proxy/relays': ['q', 'status', 'sort', 'filterEntry', 'filterLanding', 'pageIndex', 'pageSize'],
};

// Keep typing and filter changes local. Mutations, explicit revalidation and
// navigation to another resource still refresh the authoritative session.
export const revalidateSession: ShouldRevalidateFunction = ({
  currentUrl,
  nextUrl,
  formMethod,
  defaultShouldRevalidate,
}) => {
  if (
    !formMethod &&
    currentUrl.pathname === nextUrl.pathname &&
    currentUrl.search !== nextUrl.search
  ) {
    const before = new URLSearchParams(currentUrl.search);
    const after = new URLSearchParams(nextUrl.search);
    const path = currentUrl.pathname.replace(/\/$/, '') || '/';
    const localKeys =
      filterKeys[path] ?? (/^\/nodes\/[^/]+$/.test(path) ? ['range', 'section'] : []);
    for (const key of ['tab', 'view', ...localKeys]) {
      before.delete(key);
      after.delete(key);
    }
    if (before.toString() === after.toString()) return false;
  }
  return defaultShouldRevalidate;
};

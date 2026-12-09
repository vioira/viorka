import { type LoaderFunctionArgs, redirect, type ShouldRevalidateFunction } from 'react-router';
import { getSession } from '@/api/auth';

export async function requireSession({ request }: LoaderFunctionArgs) {
  const session = await getSession(request.signal);
  if (!session) throw redirect('/login');
  return session;
}

export async function loginLoader({ request }: LoaderFunctionArgs) {
  const session = await getSession(request.signal);
  if (session) throw redirect('/overview');
  return null;
}

const filterKeys: Record<string, readonly string[]> = {
  '/overview': ['range', 'traffic', 'insight'],
  '/proxy/services': ['q', 'status', 'node', 'engine', 'access', 'after'],
  '/proxy/relays': ['q', 'status', 'sort', 'filterEntry', 'filterLanding'],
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
    const localKeys = filterKeys[path] ?? (/^\/nodes\/[^/]+$/.test(path) ? ['range'] : []);
    for (const key of ['tab', 'view', ...localKeys]) {
      before.delete(key);
      after.delete(key);
    }
    if (before.toString() === after.toString()) return false;
  }
  return defaultShouldRevalidate;
};

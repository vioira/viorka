import { type LoaderFunctionArgs, redirect, type ShouldRevalidateFunction } from 'react-router';
import { getSession } from '@/api/auth';

export async function requireSession({ request }: LoaderFunctionArgs) {
  const session = await getSession(request.signal);
  if (!session) throw redirect('/login');
  if (session.user.role === 'member') throw redirect('/member');
  return { ...session, user: { ...session.user, role: session.user.role } };
}

export async function requireMember({ request }: LoaderFunctionArgs) {
  const session = await getSession(request.signal);
  if (!session) throw redirect('/login');
  if (session.user.role !== 'member') throw redirect('/');
  return session;
}

export async function loginLoader({ request }: LoaderFunctionArgs) {
  const session = await getSession(request.signal);
  if (session) throw redirect(session.user.role === 'member' ? '/member' : '/');
  return null;
}

// A page tab changes local content only; explicit revalidation and navigation
// to another resource still refresh the authoritative session loader.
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
    for (const key of ['tab', 'view']) {
      before.delete(key);
      after.delete(key);
    }
    if (before.toString() === after.toString()) return false;
  }
  return defaultShouldRevalidate;
};

import { useLocation, useNavigate } from 'react-router';

type ListOrigin = { pathname: string; search: string; cursorPage?: unknown };

export function listReturnTarget(origin: ListOrigin | undefined, fallback: string) {
  if (
    typeof origin?.pathname !== 'string' ||
    origin.pathname.replace(/\/+$/, '') !== fallback ||
    typeof origin.search !== 'string' ||
    (origin.search !== '' && !origin.search.startsWith('?'))
  ) {
    return { to: fallback, state: null };
  }
  return {
    to: fallback + origin.search,
    state: origin.cursorPage ? { cursorPage: origin.cursorPage } : null,
  };
}

export function useOpenListItem() {
  const { pathname, search, state } = useLocation();
  const navigate = useNavigate();
  return (to: string, options?: { state?: Record<string, unknown> }) =>
    navigate(to, {
      state: { ...options?.state, listReturn: { pathname, search, cursorPage: state?.cursorPage } },
    });
}

export function useReturnToList(fallback: string) {
  const { state } = useLocation();
  const navigate = useNavigate();
  const target = listReturnTarget(state?.listReturn, fallback);
  return (replace = false) => navigate(target.to, { state: target.state, replace });
}

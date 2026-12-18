import { useCallback, useMemo } from 'react';
import { useLocation, useNavigate } from 'react-router';

type ListOrigin = { pathname: string; search: string; key?: string };

export function listReturnTarget(origin: ListOrigin | undefined, fallback: string) {
  if (
    typeof origin?.pathname !== 'string' ||
    (origin.pathname !== fallback && origin.pathname.replace(/\/+$/, '') !== fallback) ||
    typeof origin.search !== 'string' ||
    (origin.search !== '' && !origin.search.startsWith('?'))
  ) {
    return { to: fallback, state: null };
  }
  const { key, search } = origin;
  return {
    to: fallback + search,
    state: typeof key === 'string' ? { restoreList: { pathname: fallback, search, key } } : null,
  };
}

export function useListItemState() {
  const { pathname, search, key } = useLocation();
  return useMemo(() => ({ listReturn: { pathname, search, key } }), [pathname, search, key]);
}

export function useOpenListItem() {
  const origin = useListItemState();
  const navigate = useNavigate();
  return useCallback(
    (to: string, options?: { state?: Record<string, unknown> }) =>
      navigate(to, { state: { ...options?.state, ...origin } }),
    [navigate, origin],
  );
}

export function useReturnToList(fallback: string) {
  const { state } = useLocation();
  const navigate = useNavigate();
  const target = listReturnTarget(state?.listReturn, fallback);
  return (replace = false) => navigate(target.to, { state: target.state, replace });
}

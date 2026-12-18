import { useLayoutEffect, useRef } from 'react';
import { type createBrowserRouter, type Location, matchPath, useLocation } from 'react-router';

type Position = {
  top: number;
  anchor?: { id: string; offset: number; focused: boolean };
};

function nodeElement(panel: HTMLElement, id?: string) {
  if (!id) return;
  const marker = panel.querySelector<HTMLElement>(`[data-node-id="${CSS.escape(id)}"]`);
  return marker?.closest('tr') ?? marker;
}

function viewport(panel: HTMLElement) {
  const desktop = getComputedStyle(panel).overflowY === 'auto';
  return {
    top: desktop ? panel.scrollTop : window.scrollY,
    start: desktop
      ? panel.getBoundingClientRect().top
      : (document.getElementById('panel-top-header')?.getBoundingClientRect().bottom ?? 0),
    scroll: (top: number) => (desktop ? panel : window).scrollTo({ top, behavior: 'instant' }),
  };
}

function capture(panel: HTMLElement, from: string, to: string): Position {
  const { top, start } = viewport(panel);
  const id =
    from === '/'
      ? matchPath('/status/:id', to)?.params.id
      : matchPath('/nodes', from) && matchPath('/nodes/:id', to)?.params.id;
  const row = id && nodeElement(panel, id);
  if (!row) return { top };
  return {
    top,
    anchor: {
      id,
      offset: row.getBoundingClientRect().top - start,
      focused: !!row.querySelector('a:focus-visible'),
    },
  };
}

export function restorationKey(location: Location, pop: boolean) {
  if (pop) return location.key;
  const origin = location.state?.restoreList;
  if (
    origin?.pathname === location.pathname &&
    origin.search === location.search &&
    typeof origin.key === 'string'
  )
    return origin.key;
}

function restore(panel: HTMLElement, position: Position) {
  const { anchor, top } = position;
  const apply = () => {
    const view = viewport(panel);
    const row = nodeElement(panel, anchor?.id);
    if (row && anchor) {
      view.scroll(view.top + row.getBoundingClientRect().top - view.start - anchor.offset);
      if (anchor.focused && document.activeElement === document.body) {
        row.querySelector('a')?.focus({ preventScroll: true });
      }
    } else {
      view.scroll(top);
    }
  };
  apply();
  const publicStatus = panel.hasAttribute('data-public-status');
  const page = publicStatus ? panel : panel.querySelector('[data-panel-page]');
  if (!page || (!top && !anchor)) return;
  if (publicStatus && panel.dataset.publicStatus !== 'pending') return;
  // A cold list may still be a skeleton. Reapply on layout changes only until
  // the user takes control, the route changes or the bounded restore window ends.
  const observer = new ResizeObserver(apply);
  observer.observe(page);
  // Reordering equally tall rows leaves the page height unchanged.
  const list = anchor && panel.querySelector('[data-node-list]');
  const order = new MutationObserver(() => {
    apply();
    // The first authoritative snapshot can reorder the cached rows. Later
    // live updates must not keep scrolling the visitor back to the same node.
    if (publicStatus && panel.dataset.publicStatus === 'ready') stop();
  });
  if (publicStatus) order.observe(panel, { attributeFilter: ['data-public-status'] });
  else if (list) order.observe(list, { childList: true, subtree: true });
  const controller = new AbortController();
  const stop = () => {
    order.disconnect();
    observer.disconnect();
    controller.abort();
    window.clearTimeout(timer);
  };
  const timer = window.setTimeout(stop, list || publicStatus ? 15_000 : 5000);
  for (const event of ['wheel', 'pointerdown', 'touchstart', 'keydown']) {
    window.addEventListener(event, stop, {
      capture: true,
      passive: true,
      signal: controller.signal,
    });
  }
  return stop;
}

function scrollRoot() {
  return (
    document.getElementById('panel-content') ??
    document.querySelector<HTMLElement>('main[data-public-status]')
  );
}

export function useRouteScroll(router: ReturnType<typeof createBrowserRouter>, owner?: string) {
  const location = useLocation();
  const scope =
    owner ??
    (location.pathname === '/' || matchPath('/status/:id', location.pathname)
      ? 'public-status'
      : undefined);
  const previous = useRef(location);
  const positions = useRef(new Map<string, Position>());

  useLayoutEffect(() => {
    if (!scope) return;
    const saved = positions.current;
    const original = history.scrollRestoration;
    history.scrollRestoration = 'manual';
    // Capture before React swaps the outlet and the browser clamps scrollTop.
    const unsubscribe = router.subscribe(({ location: next, historyAction }) => {
      const from = previous.current;
      if (next.key === from.key || historyAction === 'REPLACE') return;
      const panel = scrollRoot();
      if (!panel) return;
      saved.delete(from.key);
      saved.set(from.key, capture(panel, from.pathname, next.pathname));
      if (saved.size > 64) {
        const first = saved.keys().next();
        if (!first.done) saved.delete(first.value);
      }
    });
    return () => {
      unsubscribe();
      saved.clear();
      history.scrollRestoration = original;
    };
  }, [router, scope]);

  useLayoutEffect(() => {
    const { historyAction, preventScrollReset } = router.state;
    if (router.state.location.key !== location.key) return;
    const from = previous.current;
    previous.current = location;
    if (from.key === location.key || preventScrollReset) return;
    const key = restorationKey(location, historyAction === 'POP');
    const saved = key && positions.current.get(key);
    const panel = scrollRoot();
    if (panel && saved) return restore(panel, saved);
    if (from.pathname === location.pathname) return;
    if (panel?.id === 'panel-content') panel.scrollTo({ top: 0, behavior: 'instant' });
    window.scrollTo({ top: 0, behavior: 'instant' });
  }, [location, router]);
}

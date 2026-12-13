import { useEffect } from 'react';
import { matchRoutes } from 'react-router';
import { panelRoutes } from './panel-routes';

export function panelDestination(path: string, admin: boolean) {
  if (path === '/proxy') return '/proxy/services';
  if (path === '/operations') return '/operations/tasks';
  if (path === '/subscriptions' && !admin) return '/subscriptions/rules';
  return path;
}

type ImportPage = () => Promise<unknown>;

export function routeImports(path: string, admin: boolean): ImportPage[] {
  const destination = panelDestination(path.replace(/\/+$/, ''), admin);
  const matches = matchRoutes(panelRoutes, destination) ?? [];
  return matches.flatMap(({ route }) =>
    'lazy' in route && typeof route.lazy?.Component === 'function' ? [route.lazy.Component] : [],
  );
}

export function canPreload(connection?: { saveData?: boolean; effectiveType?: string }) {
  return (
    !connection?.saveData && !['slow-2g', '2g', '3g'].includes(connection?.effectiveType ?? '')
  );
}

export function createPreloader(allowed: () => boolean) {
  const queued = new Set<ImportPage>();
  const started = new Set<ImportPage>();
  let active = 0;
  function drain() {
    if (!allowed()) return queued.clear();
    for (const load of queued) {
      if (active >= 2) break;
      queued.delete(load);
      started.add(load);
      active++;
      // Speculation is optional. Real navigation owns retry and route error feedback.
      void load()
        .catch(() => started.delete(load))
        .finally(() => {
          active--;
          drain();
        });
    }
  }
  return {
    enqueue(loads: ImportPage[]) {
      for (const load of loads) {
        if (!started.has(load) && queued.size < 4) queued.add(load);
      }
      drain();
    },
    cancel: () => queued.clear(),
  };
}

// One listener also covers the portalled mobile menu, Arc route tabs and table rows.
function intent(target: EventTarget | null) {
  if (!(target instanceof Element)) return;
  const trigger = target.closest<HTMLElement>(
    '[data-route-intent], [role="tab"][data-value^="/"], a[href^="/"], [data-card="node"], [data-node-list] tbody tr',
  );
  if (!trigger) return;
  const link =
    trigger instanceof HTMLAnchorElement
      ? trigger
      : trigger.querySelector<HTMLAnchorElement>('a[href^="/nodes/"]');
  return (
    trigger.dataset.routeIntent ??
    trigger.dataset.value ??
    (link?.origin === location.origin ? link.pathname : undefined)
  );
}

export function useRoutePreload(admin: boolean) {
  useEffect(() => {
    const network = navigator as Navigator & { connection?: Parameters<typeof canPreload>[0] };
    const allowed = () =>
      !document.hidden && navigator.onLine !== false && canPreload(network.connection);
    const queue = createPreloader(allowed);
    const preload = (path?: string) => {
      if (path && path !== location.pathname && allowed()) queue.enqueue(routeImports(path, admin));
    };
    let hover: number | undefined;
    const leave = (event: PointerEvent) => {
      if (intent(event.target) !== intent(event.relatedTarget)) window.clearTimeout(hover);
    };
    const enter = (event: PointerEvent) => {
      if (event.pointerType === 'touch') return;
      const path = intent(event.target);
      if (!path || path === intent(event.relatedTarget)) return;
      window.clearTimeout(hover);
      hover = window.setTimeout(() => preload(path), 100);
    };
    const immediate = (event: Event) => {
      window.clearTimeout(hover);
      preload(intent(event.target));
    };
    document.addEventListener('pointerover', enter, true);
    document.addEventListener('pointerout', leave, true);
    document.addEventListener('pointerdown', immediate, true);
    document.addEventListener('focusin', immediate, true);

    const warm = () => {
      preload('/nodes');
      preload('/overview');
    };
    const idle = window.requestIdleCallback?.(warm);
    const timer = idle === undefined ? window.setTimeout(warm, 1500) : undefined;
    return () => {
      if (idle !== undefined) window.cancelIdleCallback(idle);
      window.clearTimeout(timer);
      window.clearTimeout(hover);
      queue.cancel();
      document.removeEventListener('pointerover', enter, true);
      document.removeEventListener('pointerout', leave, true);
      document.removeEventListener('pointerdown', immediate, true);
      document.removeEventListener('focusin', immediate, true);
    };
  }, [admin]);
}

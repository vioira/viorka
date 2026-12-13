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

// Warm a single likely next route. A deep link to another workspace should
// not download the inventory and overview while its own data is still loading.
export function idleDestination(pathname: string) {
  const path = pathname.replace(/\/+$/, '');
  if (path === '/nodes') return '/overview';
  if (path === '/overview' || /^\/nodes\/[^/]+$/.test(path)) return '/nodes';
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
      // An import already in progress is shared with navigation. Only the
      // latest destination should occupy the remaining slots.
      queued.clear();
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
    '[data-route-intent], [role="tab"][data-value^="/"], a[href^="/"], [data-card="node"], [data-node-list] tbody tr, button, input, select, textarea, [data-card-interactive]',
  );
  if (!trigger) return;
  if (trigger.dataset.routeIntent) return trigger.dataset.routeIntent;
  if (trigger.matches('[role="tab"][data-value^="/"]')) return trigger.dataset.value;
  if (trigger.matches('button, input, select, textarea')) return;
  const link =
    trigger instanceof HTMLAnchorElement
      ? trigger
      : trigger.querySelector<HTMLAnchorElement>('a[href^="/nodes/"]');
  return link?.origin === location.origin ? link.pathname : undefined;
}

export function useRoutePreload(admin: boolean) {
  useEffect(() => {
    const network = navigator as Navigator & { connection?: Parameters<typeof canPreload>[0] };
    const allowed = () =>
      !document.hidden && navigator.onLine !== false && canPreload(network.connection);
    const queue = createPreloader(allowed);
    let hasIntent = false;
    const preload = (path?: string) => {
      if (!path || path === location.pathname || !allowed()) return;
      hasIntent = true;
      queue.enqueue(routeImports(path, admin));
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
    // A touch starting on a card is often a scroll. The browser cancels the
    // pointer during a pan and emits pointerup before a tap's click.
    const press = (event: PointerEvent) => {
      const trigger = event.pointerType === 'touch' ? 'pointerup' : 'pointerdown';
      if (event.type === trigger) immediate(event);
    };
    document.addEventListener('pointerover', enter, true);
    document.addEventListener('pointerout', leave, true);
    document.addEventListener('pointerdown', press, true);
    document.addEventListener('pointerup', press, true);
    document.addEventListener('focusin', immediate, true);

    const warm = () => {
      if (!hasIntent) preload(idleDestination(location.pathname));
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
      document.removeEventListener('pointerdown', press, true);
      document.removeEventListener('pointerup', press, true);
      document.removeEventListener('focusin', immediate, true);
    };
  }, [admin]);
}

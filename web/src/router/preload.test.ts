import { createMemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import { panelRoutes, routeComponent } from './panel-routes';
import { canPreload, createPreloader, idleDestination, routeImports } from './preload';

describe('panel route code preloading', () => {
  it('only warms the adjacent overview or inventory on an idle landing', () => {
    expect(idleDestination('/overview')).toBe('/nodes');
    expect(idleDestination('/nodes/')).toBe('/overview');
    expect(idleDestination('/nodes/a')).toBe('/nodes');
    for (const path of ['/operations/tasks', '/subscriptions', '/proxy/services', '/settings'])
      expect(idleDestination(path)).toBeUndefined();
  });

  it('matches parent layouts, default children and role redirects without fetching data', () => {
    const fetch = vi.spyOn(globalThis, 'fetch');
    try {
      for (const [path, child] of [
        ['/proxy', 'services'],
        ['/operations', 'tasks'],
      ]) {
        const loads = routeImports(path, true);
        expect(loads).toHaveLength(2);
        expect(loads).toEqual(routeImports(`${path}/${child}`, true));
      }
      const members = routeImports('/subscriptions', true);
      const rules = routeImports('/subscriptions/rules', false);
      expect(members).toHaveLength(2);
      expect(members[0]).toBe(rules[0]);
      expect(members[1]).not.toBe(rules[1]);
      expect(routeImports('/subscriptions/', false)).toEqual(rules);
      expect(routeImports('/nodes/a', true)).toEqual(routeImports('/nodes/b', true));
      expect(routeImports('/nodes/a', true)).not.toEqual(
        routeImports('/nodes/public-status', true),
      );
      expect(routeImports('/login', false)).toEqual([]);
      expect(fetch).not.toHaveBeenCalled();
    } finally {
      fetch.mockRestore();
    }
  });

  it('skips consumed lazy slots and keeps sibling editor aliases callable', async () => {
    const proxy = panelRoutes.find((route) => route.path === 'proxy');
    const create = proxy?.children?.find((route) => route.path === 'outbounds/new');
    const edit = proxy?.children?.find((route) => route.path === 'outbounds/:outboundId/edit');
    expect(create?.lazy).not.toBe(edit?.lazy);
    expect(create?.lazy?.Component).toBe(edit?.lazy?.Component);
    const route = panelRoutes.find((route) => route.path === 'nodes');
    if (!route?.lazy) throw new Error('Missing nodes route');
    const original = route.lazy;
    const load = vi.fn(async () => ({ default: () => null }));
    route.lazy = routeComponent(load);
    const router = createMemoryRouter([{ path: '/' }, route]);
    try {
      const [preload] = routeImports('/nodes', false);
      await Promise.all([preload(), router.navigate('/nodes')]);
      expect(load).toHaveBeenCalledTimes(1);
      expect(routeImports('/nodes', false)).toEqual([]);
    } finally {
      route.lazy = original;
      router.dispose();
    }
  });

  it('shares the same promise and retries a failed speculative import', async () => {
    const component = () => null;
    const load = vi
      .fn()
      .mockRejectedValueOnce(new Error('offline'))
      .mockResolvedValue({ default: component });
    const lazy = routeComponent(load);
    const failed = lazy.Component();
    expect(lazy.Component()).toBe(failed);
    await expect(failed).rejects.toThrow('offline');
    expect(await lazy.Component()).toBe(component);
    expect(load).toHaveBeenCalledTimes(2);
  });

  it('limits concurrent loads, deduplicates aliases, and cancels queued work', async () => {
    let finish!: () => void;
    const first = vi.fn(
      () =>
        new Promise<void>((resolve) => {
          finish = resolve;
        }),
    );
    const second = vi.fn(() => new Promise<void>(() => {}));
    const third = vi.fn(async () => {});
    const last = vi.fn(async () => {});
    const queue = createPreloader(() => true);
    queue.enqueue([first, second, third, last]);
    queue.enqueue([first, second, third, last]);
    expect(first).toHaveBeenCalledTimes(1);
    expect(second).toHaveBeenCalledTimes(1);
    expect(third).not.toHaveBeenCalled();
    finish();
    await Promise.resolve();
    await Promise.resolve();
    expect(third).toHaveBeenCalledTimes(1);
    queue.cancel();
    await Promise.resolve();
    await Promise.resolve();
    expect(last).not.toHaveBeenCalled();
  });

  it('drops superseded intents and rechecks the network before draining the queue', async () => {
    let allowed = true;
    const queue = createPreloader(() => allowed);
    let finishFirst!: () => void;
    let finishSecond!: () => void;
    const first = new Promise<void>((resolve) => {
      finishFirst = resolve;
    });
    const second = new Promise<void>((resolve) => {
      finishSecond = resolve;
    });
    const obsolete = vi.fn(async () => {});
    const recent = vi.fn(async () => {});
    const blocked = vi.fn(async () => {});
    queue.enqueue([() => first, () => second]);
    queue.enqueue([obsolete]);
    queue.enqueue([recent, blocked]);
    finishFirst();
    await first;
    await Promise.resolve();
    expect(recent).toHaveBeenCalledTimes(1);
    expect(obsolete).not.toHaveBeenCalled();
    allowed = false;
    finishSecond();
    await second;
    await Promise.resolve();
    expect(blocked).not.toHaveBeenCalled();
  });

  it('respects data saver and slow connections', () => {
    expect(canPreload()).toBe(true);
    expect(canPreload({ saveData: true })).toBe(false);
    for (const effectiveType of ['slow-2g', '2g', '3g'])
      expect(canPreload({ effectiveType })).toBe(false);
    const load = vi.fn();
    createPreloader(() => false).enqueue([load]);
    expect(load).not.toHaveBeenCalled();
  });
});

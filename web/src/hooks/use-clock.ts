import { useCallback, useSyncExternalStore } from 'react';

interface ClockPool {
  now: number;
  timer: ReturnType<typeof setInterval> | null;
  listeners: Set<() => void>;
}

const pools = new Map<number, ClockPool>();
let visibilityWired = false;

function notifyPool(pool: ClockPool) {
  pool.now = Date.now();
  for (const listener of pool.listeners) {
    listener();
  }
}

function wireVisibility() {
  if (visibilityWired || typeof document === 'undefined') return;
  visibilityWired = true;
  document.addEventListener('visibilitychange', () => {
    if (document.hidden) return;
    for (const pool of pools.values()) {
      if (pool.listeners.size > 0) notifyPool(pool);
    }
  });
}

function getPool(intervalMs: number): ClockPool {
  let pool = pools.get(intervalMs);
  if (!pool) {
    pool = { now: Date.now(), timer: null, listeners: new Set() };
    pools.set(intervalMs, pool);
  }
  return pool;
}

function subscribePool(intervalMs: number, listener: () => void): () => void {
  wireVisibility();
  const pool = getPool(intervalMs);
  pool.now = Date.now();
  pool.listeners.add(listener);
  if (pool.timer === null) {
    pool.timer = setInterval(() => {
      if (typeof document !== 'undefined' && document.hidden) return;
      notifyPool(pool);
    }, intervalMs);
  }
  return () => {
    pool.listeners.delete(listener);
    if (pool.listeners.size === 0 && pool.timer !== null) {
      clearInterval(pool.timer);
      pool.timer = null;
    }
  };
}

/**
 * Subscribes to a shared module-level clock pooled by intervalMs.
 * Multiple callers (e.g. grouped NodeInventory lists) share a single timer,
 * and ticks automatically pause while the tab is hidden.
 */
export function useSharedClock(intervalMs: number, active = true): number {
  const subscribe = useCallback(
    (onStoreChange: () => void) => {
      if (!active) return () => {};
      return subscribePool(intervalMs, onStoreChange);
    },
    [intervalMs, active],
  );
  const getSnapshot = useCallback(() => {
    const pool = getPool(intervalMs);
    if (pool.listeners.size === 0) pool.now = Date.now();
    return pool.now;
  }, [intervalMs]);
  return useSyncExternalStore(subscribe, getSnapshot, () => 0);
}

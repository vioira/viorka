import { expect, it, vi } from 'vitest';
import { useSharedClock } from './use-clock';

const clock = vi.hoisted(() => ({
  subscribe: (_notify: () => void) => () => {},
  read: () => 0,
}));
vi.mock('react', () => ({
  useCallback: (fn: unknown) => fn,
  useSyncExternalStore(subscribe: typeof clock.subscribe, read: typeof clock.read) {
    Object.assign(clock, { subscribe, read });
    return read();
  },
}));

function renderClock(active: boolean) {
  // biome-ignore lint/correctness/useHookAtTopLevel: Exercise the external store through substituted hooks.
  return useSharedClock(1000, active);
}

it('keeps idle snapshots stable and resumes receipt age with a single shared timer', () => {
  vi.useFakeTimers();
  try {
    const initial = renderClock(false);
    const off = clock.subscribe(vi.fn());
    vi.advanceTimersByTime(5000);
    expect(clock.read()).toBe(initial);
    expect(vi.getTimerCount()).toBe(0);
    off();

    renderClock(true);
    const tick = vi.fn();
    const stop = clock.subscribe(tick);
    expect(clock.read()).toBe(initial + 5000);
    vi.advanceTimersByTime(300);
    const other = clock.subscribe(vi.fn());
    expect(clock.read()).toBe(initial + 5000);
    expect(vi.getTimerCount()).toBe(1);
    vi.advanceTimersByTime(700);
    expect(tick).toHaveBeenCalledOnce();
    expect(clock.read()).toBe(initial + 6000);
    stop();
    other();
    expect(vi.getTimerCount()).toBe(0);
  } finally {
    vi.useRealTimers();
  }
});

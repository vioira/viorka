import { afterEach, expect, it, vi } from 'vitest';
import { observeNodeCards } from './use-visible-node-scope';

afterEach(() => {
  vi.unstubAllGlobals();
  vi.useRealTimers();
});

it('leases only intersecting cards and drops removed cards despite queued observer events', () => {
  vi.useFakeTimers();
  let update!: (entries: { target: HTMLElement; isIntersecting: boolean }[]) => void;
  const disconnect = vi.fn();
  vi.stubGlobal(
    'IntersectionObserver',
    class {
      constructor(cb: typeof update) {
        update = cb;
      }
      observe() {}
      unobserve() {}
      disconnect = disconnect;
    },
  );
  const change = vi.fn();
  const track = observeNodeCards(change);
  const a = { dataset: { nodeId: 'a' } } as unknown as HTMLElement;
  const b = { dataset: { nodeId: 'b' } } as unknown as HTMLElement;
  const unmountA = track(a);
  const unmountB = track(b);
  update([
    { target: a, isIntersecting: true },
    { target: b, isIntersecting: false },
  ]);
  vi.advanceTimersByTime(100);
  expect(change).toHaveBeenLastCalledWith('id=a');
  update([{ target: b, isIntersecting: true }]);
  vi.advanceTimersByTime(100);
  expect(change).toHaveBeenLastCalledWith('id=a&id=b');
  unmountA?.();
  update([{ target: a, isIntersecting: true }]);
  vi.advanceTimersByTime(100);
  expect(change).toHaveBeenLastCalledWith('id=b');
  unmountB?.();
  expect(change).toHaveBeenLastCalledWith('');
  expect(disconnect).toHaveBeenCalledTimes(1);
});

import { afterEach, describe, expect, it, vi } from 'vitest';
import { observeListEnd } from '@/components/scroll-list-end';
import { appendScrollPage, optionId } from './use-scroll-list';

describe('选择器滚动加载', () => {
  const a = { id: 'a' };
  const b = { id: 'b' };
  const c = { id: 'c' };
  const first = appendScrollPage(null, { items: [a, b], total: 5 }, 2, optionId);

  it('保留原顺序，按接口偏移量推进，列表增长时仍在原末批停止', () => {
    const next = appendScrollPage(first, { items: [b, c], total: 7 }, 2, optionId);
    expect(first.items).toEqual([a, b]);
    expect(next.items).toEqual([a, b, c]);
    expect(next.nextPage).toBe(3);
    const last = appendScrollPage(
      next,
      { items: [{ id: 'd' }, { id: 'e' }], total: 7 },
      2,
      optionId,
    );
    expect(last.nextPage).toBeNull();
    expect(appendScrollPage(last, { items: [a], total: 10 }, 2, optionId)).toBe(last);
  });

  it('空批次和不足一批时停止，整批重复时保留前一批供重试', () => {
    expect(appendScrollPage(first, { items: [], total: 2 }, 2, optionId).nextPage).toBeNull();
    expect(appendScrollPage(first, { items: [c], total: 5 }, 2, optionId).nextPage).toBeNull();
    expect(() => appendScrollPage(first, first, 2, optionId)).toThrow(/重复/);
    expect(first.nextPage).toBe(2);
  });

  afterEach(() => vi.unstubAllGlobals());

  it('只监听当前列表，忽略重复通知和搜索重置后才送达的通知', () => {
    const callbacks: ((entries: { isIntersecting: boolean }[]) => void)[] = [];
    const root = {};
    const end = { parentElement: root } as HTMLElement;
    const load = vi.fn();
    vi.stubGlobal(
      'IntersectionObserver',
      class {
        constructor(cb: (typeof callbacks)[number], options: IntersectionObserverInit) {
          expect(options.root).toBe(root);
          callbacks.push(cb);
        }
        observe = vi.fn();
        disconnect = vi.fn();
      },
    );
    const stop = observeListEnd(end, load);
    callbacks[0]([{ isIntersecting: false }]);
    stop();
    callbacks[0]([{ isIntersecting: true }]);
    expect(load).not.toHaveBeenCalled();

    observeListEnd(end, load);
    callbacks[1]([{ isIntersecting: true }]);
    callbacks[1]([{ isIntersecting: true }]);
    expect(load).toHaveBeenCalledTimes(1);
  });
});

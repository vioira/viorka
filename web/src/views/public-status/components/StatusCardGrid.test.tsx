import { afterEach, expect, it, vi } from 'vitest';
import { captureGrid, matchesGrid, nextGridFrame } from './StatusCardGrid';

function gridAt(tops: number[]) {
  const children = tops.map((_, index) => ({
    getAttribute: (name: string) => (name === 'data-node-id' ? String(index) : null),
    getBoundingClientRect: () => ({ top: tops[index], bottom: tops[index] + 500, height: 500 }),
  }));
  return { children } as unknown as HTMLDivElement;
}

afterEach(() => vi.unstubAllGlobals());

it('仅在原始历史记录、视口和节点顺序一致时复用卡片高度，视口附近完整渲染', () => {
  vi.stubGlobal('window', { innerWidth: 390, innerHeight: 800 });
  const nodes = Array.from({ length: 5 }, (_, i) => ({ id: String(i) }));
  const layout = captureGrid('list', gridAt([-1050, -550, -50, 450, 950]));
  expect(layout.cards.map((card) => card.deferredHeight)).toEqual([500, 0, 0, 0, 500]);
  expect(matchesGrid(layout, 'list', nodes)).toBe(true);
  expect(matchesGrid(layout, 'new', nodes)).toBe(false);
  expect(matchesGrid(layout, 'list', nodes.slice(1))).toBe(false);
  expect(matchesGrid(layout, 'list', [...nodes].reverse())).toBe(false);
  vi.stubGlobal('window', { innerWidth: 800, innerHeight: 390 });
  expect(matchesGrid(layout, 'list', nodes)).toBe(false);
});

it('用户滚动后优先补齐新视口附近的卡片并结束调度，不改写出发时的布局', () => {
  vi.stubGlobal('window', { innerWidth: 390, innerHeight: 800 });
  const tops = Array.from({ length: 10 }, (_, i) => 500 * i);
  const grid = gridAt(tops);
  const previous = captureGrid('list', grid);
  tops.forEach((top, i) => {
    tops[i] = top - 4200;
  });
  const next = nextGridFrame(previous, grid, true);
  expect(next?.cards.filter((c) => c.deferredHeight).map((c) => c.id)).toEqual([
    '2',
    '3',
    '4',
    '5',
  ]);
  expect(previous.cards[9].deferredHeight).toBe(500);
  expect(next && nextGridFrame(next, grid, true)).toBeUndefined();
});

it('首包等待期间不反复挂载远处的旧图表，同步完成或失败后可以继续补齐', () => {
  vi.stubGlobal('window', { innerWidth: 390, innerHeight: 800 });
  const grid = gridAt([0, 500, 2000, 2500, 3000, 3500, 4000]);
  const layout = captureGrid('list', grid);
  expect(nextGridFrame(layout, grid, true)).toBe(layout);
  expect(nextGridFrame(layout, grid, false)?.cards.filter((c) => c.deferredHeight)).toHaveLength(1);
});

import { act, type MouseEvent, type PointerEvent } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { ButtonProps } from '@/components/arc/button/button';
import type { TooltipProps } from '@/components/arc/tooltip/tooltip';
import { TCPProbeRow } from './tcp-probe-row';

// Capture the Arc boundary so each gesture exercises the timeline's real React state.
let tooltip: TooltipProps;
vi.mock('@/components/arc/tooltip/tooltip', () => ({
  Tooltip(props: TooltipProps) {
    const trigger = props.children.props as ButtonProps;
    if (trigger['aria-label']?.includes('丢包率')) tooltip = props;
    return null;
  },
}));

const button = () => tooltip.children.props as ButtonProps;
const reading = () => renderToStaticMarkup(tooltip.content);
const target = {
  getBoundingClientRect: () => ({ left: 10, width: 120 }),
  setPointerCapture: vi.fn(),
};
const touch = (clientX: number, pointerId = 1) =>
  ({
    currentTarget: target,
    clientX,
    pointerId,
    isPrimary: pointerId === 1,
    pointerType: 'touch',
  }) as unknown as PointerEvent<HTMLButtonElement>;

const slots = [0, undefined, 25].map((loss, i) => ({
  start: i * 180,
  end: (i + 1) * 180,
  point: loss === undefined ? undefined : { loss, ping: 12 },
}));
let root: Root;
beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  vi.stubGlobal('window', { HTMLIFrameElement: class {} });
  const doc = Object.assign(new EventTarget(), {
    createElement: () => ({
      style: {},
      setAttribute() {},
      removeAttribute() {},
      appendChild() {},
      removeChild() {},
    }),
    createTextNode: () => ({}),
  });
  vi.stubGlobal('document', doc);
  root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
      appendChild() {},
      removeChild() {},
    }) as unknown as HTMLElement,
  );
  act(() => root.render(<TCPProbeRow name="电信" period={180} slots={slots} loaded />));
});
afterEach(() => {
  act(() => root.unmount());
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

it('按下即显示，滑过缺测格和边界时更新读数，松手及合成点击保留最后一格', () => {
  expect(button().className).toContain('touch-pan-y');
  act(() => button().onPointerDown?.(touch(15)));
  expect(target.setPointerCapture).toHaveBeenCalledWith(1);
  expect(tooltip.open).toBe(true);
  const touchOffset = tooltip.sideOffset;
  expect(touchOffset).toBeGreaterThan(28);
  expect(reading()).toContain('0 %');
  expect(tooltip.anchorOffset).toBeLessThan(40);
  act(() => button().onPointerMove?.(touch(70)));
  expect(reading()).toContain('无探测数据');
  expect(tooltip.anchorOffset).toBe(60);
  act(() => button().onPointerMove?.(touch(160)));
  expect(reading()).toContain('25 %');
  expect(tooltip.anchorOffset).toBeGreaterThan(80);
  act(() => button().onPointerUp?.(touch(-5)));
  act(() => button().onLostPointerCapture?.(touch(-5)));
  act(() => button().onPointerLeave?.(touch(-5)));
  const click = { detail: 1, preventDefault: vi.fn() };
  act(() => button().onClick?.(click as unknown as MouseEvent<HTMLButtonElement>));
  expect(click.preventDefault).toHaveBeenCalled();
  expect(tooltip.open).toBe(true);
  expect(tooltip.sideOffset).toBe(touchOffset);
  expect(reading()).toContain('0 %');
  act(() => tooltip.onOpenChange?.(false));
  expect(tooltip.open).toBe(false);
});

it('再次按下时保持显示，忽略第二根手指，手势取消或意外失去捕获时收起提示', () => {
  act(() => button().onPointerDown?.(touch(15)));
  act(() => button().onPointerUp?.(touch(15)));
  act(() => button().onPointerDown?.(touch(110)));
  act(() => tooltip.onOpenChange?.(false));
  act(() => button().onPointerDown?.(touch(15, 2)));
  act(() => button().onPointerMove?.(touch(15, 2)));
  act(() => button().onPointerCancel?.(touch(15, 2)));
  expect(tooltip.open).toBe(true);
  expect(reading()).toContain('25 %');
  act(() => button().onPointerCancel?.(touch(110)));
  expect(tooltip.open).toBe(false);
  act(() => button().onPointerDown?.(touch(70)));
  act(() => button().onLostPointerCapture?.(touch(70)));
  expect(tooltip.open).toBe(false);
});

it('切换到尚未读取的窗口后，不再显示上个窗口的读数', () => {
  act(() => button().onPointerDown?.(touch(15)));
  act(() => button().onPointerUp?.(touch(15)));
  expect(tooltip.open).toBe(true);
  act(() => root.render(<TCPProbeRow name="电信" period={3600} slots={[]} loaded={false} />));
  act(() => root.render(<TCPProbeRow name="电信" period={180} slots={slots} loaded />));
  expect(tooltip.open).toBe(false);
});

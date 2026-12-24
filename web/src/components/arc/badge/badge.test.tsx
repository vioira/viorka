import { animate } from 'motion/react';
import { act, type ComponentProps, StrictMode } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import { Badge } from './badge';

// Exercise the real layout effects and ResizeObserver without running a spring in Node.
vi.mock('motion/react', async (importOriginal) => ({
  ...(await importOriginal<typeof import('motion/react')>()),
  motion: {
    span: ({ ref, children }: ComponentProps<'span'>) => <span ref={ref}>{children}</span>,
  },
  AnimatePresence: ({ children }: ComponentProps<'span'>) => children,
  useReducedMotion: () => false,
  animate: vi.fn(() => ({ stop() {} })),
}));

afterEach(() => {
  vi.unstubAllGlobals();
  vi.restoreAllMocks();
});

it('首次字体加载直接适应字宽，切换文字才播放宽度过渡', () => {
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
  });
  vi.stubGlobal('document', doc);
  let report: (entries: { borderBoxSize: { inlineSize: number }[] }[]) => void;
  const resize = (inlineSize: number) => report([{ borderBoxSize: [{ inlineSize }] }]);
  vi.stubGlobal(
    'ResizeObserver',
    class {
      constructor(callback: typeof report) {
        report = callback;
      }
      observe() {}
      disconnect() {}
    },
  );
  const root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
      appendChild() {},
      removeChild() {},
    }) as unknown as HTMLElement,
  );
  const render = (label: string) =>
    act(() => {
      root.render(
        <StrictMode>
          <Badge>{label}</Badge>
        </StrictMode>,
      );
    });
  const now = vi.spyOn(performance, 'now').mockReturnValue(10);
  try {
    render('原生IP');
    resize(34);
    now.mockReturnValue(70);
    resize(35);
    expect(animate).not.toHaveBeenCalled();

    render('三网精品');
    resize(48);
    expect(animate).toHaveBeenCalledExactlyOnceWith(expect.anything(), [35, 48], expect.anything());
  } finally {
    act(() => root.unmount());
  }
});

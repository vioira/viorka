import { useLayoutEffect, useRef } from 'react';

/** Reveal a selected filter on deep links and resize without moving the page vertically. */
export function useActiveStrip(activeKey: string) {
  const strip = useRef<HTMLDivElement>(null);

  useLayoutEffect(() => {
    const container = strip.current;
    if (!container || !activeKey) return;
    const selected = container.querySelector<HTMLElement>(
      '[aria-pressed="true"], [aria-current="page"]',
    );
    if (!selected) return;
    const reveal = () => {
      if (container.scrollWidth <= container.clientWidth) return;
      const bounds = container.getBoundingClientRect();
      const item = selected.getBoundingClientRect();
      const offset =
        item.left < bounds.left ? item.left - bounds.left : Math.max(0, item.right - bounds.right);
      if (offset) container.scrollLeft += offset;
    };
    reveal();
    const observer = new ResizeObserver(reveal);
    observer.observe(container);
    observer.observe(selected);
    return () => observer.disconnect();
  }, [activeKey]);

  return strip;
}

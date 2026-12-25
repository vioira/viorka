import { useLayoutEffect, useRef } from 'react';

// A cached directory may be replaced after the menu opens, moving the current row.
export function useSwitcherList(currentIndex: number, activeIndex: number) {
  const list = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    if (currentIndex < 0 || activeIndex !== currentIndex) return;
    const options = list.current;
    const viewport = options?.parentElement;
    const option = options?.children[currentIndex];
    if (!viewport || !option || !options) return;
    // Adjust for name wrapping or a soft keyboard, but never pull someone
    // back to the current row as they scroll into another batch of results.
    let position = viewport.scrollTop;
    const reveal = () => {
      if (viewport.scrollTop !== position) return;
      const row = option.getBoundingClientRect();
      const bounds = viewport.getBoundingClientRect();
      if (row.top < bounds.top || row.height > bounds.height) {
        viewport.scrollTop += row.top - bounds.top;
      } else if (row.bottom > bounds.bottom) {
        viewport.scrollTop += row.bottom - bounds.bottom;
      }
      position = viewport.scrollTop;
    };
    reveal();
    const observer = new ResizeObserver(reveal);
    observer.observe(options);
    observer.observe(viewport);
    return () => observer.disconnect();
  }, [currentIndex, activeIndex]);
  return list;
}

// Keep the keyboard out of the way until someone taps the search field.
export function focusSwitcher(event: Event, search: HTMLInputElement | null) {
  event.preventDefault();
  const target = window.matchMedia('(pointer: fine)').matches ? search : event.target;
  if (target instanceof HTMLElement) target.focus({ preventScroll: true });
}

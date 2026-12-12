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
    // The list can get taller when names reflow, or shorter when the keyboard opens.
    const reveal = () => {
      const row = option.getBoundingClientRect();
      const bounds = viewport.getBoundingClientRect();
      if (row.top < bounds.top || row.height > bounds.height) {
        viewport.scrollTop += row.top - bounds.top;
      } else if (row.bottom > bounds.bottom) {
        viewport.scrollTop += row.bottom - bounds.bottom;
      }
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

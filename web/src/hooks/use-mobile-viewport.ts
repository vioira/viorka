import { useEffect, useState, useSyncExternalStore } from 'react';

// Match Tailwind's max-sm breakpoint for controls that change interaction model.
let mobile: MediaQueryList | undefined;
function mediaQuery() {
  mobile ??= window.matchMedia('(width < 40rem)');
  return mobile;
}

function subscribe(change: () => void) {
  const media = mediaQuery();
  media.addEventListener('change', change);
  return () => media.removeEventListener('change', change);
}

export function useMobileViewport() {
  return useSyncExternalStore(
    subscribe,
    () => mediaQuery().matches,
    () => false,
  );
}

/** Keep the same editor mounted when the phone rotates with a draft in progress. */
export function useResponsiveOverlay() {
  const mobile = useMobileViewport();
  const [drawer, setDrawer] = useState<boolean | null>(null);
  return {
    open: drawer !== null,
    useDrawer: drawer ?? mobile,
    onOpenChange: (open: boolean) => setDrawer(open ? mobile : null),
  };
}

/** Keep the active field in view when a soft keyboard shrinks either viewport. */
export function useMobileFieldVisibility() {
  useEffect(() => {
    const desktop = window.matchMedia('(min-width: 64rem)');
    const viewport = window.visualViewport;
    let frame = 0;
    function revealField() {
      if (desktop.matches) return;
      const field = document.activeElement;
      // Dialogs, drawers and popovers render outside the page and scroll independently.
      if (
        !(field instanceof HTMLInputElement || field instanceof HTMLTextAreaElement) ||
        !field.closest('#root main') ||
        field.matches('[type=checkbox], [type=radio], [type=range], [type=file]')
      )
        return;

      cancelAnimationFrame(frame);
      frame = requestAnimationFrame(() => {
        if (document.activeElement !== field || (viewport && viewport.scale !== 1)) return;
        const padding = getComputedStyle(document.documentElement);
        const top = Math.max(
          parseFloat(padding.scrollPaddingTop) || 8,
          (viewport?.offsetTop ?? 0) + 8,
        );
        const bottom = Math.min(
          window.innerHeight - (parseFloat(padding.scrollPaddingBottom) || 8),
          viewport ? viewport.offsetTop + viewport.height - 8 : window.innerHeight,
        );
        const box = field.getBoundingClientRect();
        if (!box.height || bottom <= top) return;
        if (box.height > bottom - top) {
          // Avoid fighting the browser's caret positioning inside a tall editor.
          if (box.top >= bottom || box.bottom <= top) window.scrollBy(0, box.top - top);
        } else if (box.top < top || box.bottom > bottom) {
          // Leave space for the label and the next action instead of pinning text to the keyboard.
          window.scrollBy(0, (box.top + box.bottom - top - bottom) / 2);
        }
      });
    }
    document.addEventListener('focusin', revealField);
    window.addEventListener('resize', revealField);
    viewport?.addEventListener('resize', revealField);
    return () => {
      document.removeEventListener('focusin', revealField);
      window.removeEventListener('resize', revealField);
      viewport?.removeEventListener('resize', revealField);
      cancelAnimationFrame(frame);
    };
  }, []);
}

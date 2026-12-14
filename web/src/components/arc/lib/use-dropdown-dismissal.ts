import type { DismissableLayerProps } from '@radix-ui/react-dismissable-layer';
import { useEffect, useRef, useState } from 'react';

type OpenProps = {
  open?: boolean;
  defaultOpen?: boolean;
  onOpenChange?: (open: boolean) => void;
};

/** Keep the menu or select modal until the browser has targeted the tap's click. */
export function useDropdownDismissal(props: OpenProps = {}) {
  const [internalOpen, setInternalOpen] = useState(props.defaultOpen ?? false);
  const open = props.open ?? internalOpen;
  const pending = useRef<AbortController | null>(null);
  useEffect(() => {
    if (open) return () => pending.current?.abort();
  }, [open]);

  function onOpenChange(next: boolean) {
    if (props.open === undefined) setInternalOpen(next);
    props.onOpenChange?.(next);
  }

  const onPointerDownOutside: DismissableLayerProps['onPointerDownOutside'] = (event) => {
    if (!open || event.detail.originalEvent.pointerType !== 'touch') return;
    // Closing on pointerdown lets the subsequent click hit an underlying card or button.
    event.preventDefault();
    pending.current?.abort();
    const tap = new AbortController();
    pending.current = tap;
    const options = { capture: true, signal: tap.signal };
    const cancel = () => tap.abort();
    document.addEventListener('pointerdown', cancel, options);
    document.addEventListener('pointercancel', cancel, options);
    document.addEventListener(
      'click',
      () => {
        cancel();
        onOpenChange(false);
      },
      options,
    );
  };

  return { open, onOpenChange, onPointerDownOutside };
}

import { act, createElement } from 'react';
import { createRoot } from 'react-dom/client';
import { afterEach, expect, it, vi } from 'vitest';
import { useDropdownDismissal } from './use-dropdown-dismissal';

afterEach(() => vi.unstubAllGlobals());

function renderDropdown(controlled = false) {
  const doc = new EventTarget();
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  vi.stubGlobal('window', { HTMLIFrameElement: class {} });
  vi.stubGlobal('document', doc);
  const root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
    }) as unknown as HTMLElement,
  );
  const onOpenChange = vi.fn();
  let dropdown: ReturnType<typeof useDropdownDismissal>;
  function Dropdown() {
    dropdown = useDropdownDismissal({
      open: controlled ? true : undefined,
      defaultOpen: true,
      onOpenChange,
    });
    return null;
  }
  act(() => root.render(createElement(Dropdown)));
  return {
    onOpenChange,
    isOpen: () => dropdown.open,
    press(pointerType = 'touch') {
      const event = new CustomEvent('pointerdownoutside', {
        cancelable: true,
        detail: { originalEvent: { pointerType } as PointerEvent },
      });
      dropdown.onPointerDownOutside(event);
      return event.defaultPrevented;
    },
    dispatch(type: string) {
      act(() => {
        doc.dispatchEvent(new Event(type));
      });
    },
    unmount: () => act(() => root.unmount()),
  };
}

it('keeps the dropdown open until the outside touch click has a target', () => {
  const dropdown = renderDropdown();
  expect(dropdown.press('mouse')).toBe(false);
  expect(dropdown.press()).toBe(true);
  expect(dropdown.isOpen()).toBe(true);
  dropdown.dispatch('click');
  expect(dropdown.isOpen()).toBe(false);
  expect(dropdown.onOpenChange).toHaveBeenCalledExactlyOnceWith(false);
  dropdown.unmount();
});

it('discards cancelled and superseded taps and respects controlled state', () => {
  const dropdown = renderDropdown(true);
  for (const type of ['pointercancel', 'pointerdown']) {
    dropdown.press();
    dropdown.dispatch(type);
    dropdown.dispatch('click');
    expect(dropdown.onOpenChange).not.toHaveBeenCalled();
  }
  dropdown.press();
  dropdown.dispatch('click');
  expect(dropdown.isOpen()).toBe(true);
  dropdown.press();
  dropdown.unmount();
  dropdown.dispatch('click');
  expect(dropdown.onOpenChange).toHaveBeenCalledExactlyOnceWith(false);
});

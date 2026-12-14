import type { MouseEvent } from 'react';
import { afterEach, expect, it, vi } from 'vitest';
import { shouldHandleCardClick } from './index';

afterEach(() => vi.unstubAllGlobals());

it('ignores portal clicks from a dialog or its backdrop while keeping the card clickable', () => {
  class TestElement {
    closest() {
      return null;
    }
  }
  vi.stubGlobal('Element', TestElement);
  const content = new TestElement();
  const card = { contains: (target: TestElement) => target === content };
  const click = (target: TestElement) =>
    shouldHandleCardClick({ currentTarget: card, target } as unknown as MouseEvent<HTMLElement>);

  expect(click(new TestElement())).toBe(false);
  expect(click(content)).toBe(true);
});

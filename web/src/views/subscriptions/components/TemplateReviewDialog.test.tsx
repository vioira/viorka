import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import { Comparison } from './TemplateReviewDialog';

it('marks added and removed lines while keeping shared context neutral', () => {
  const html = renderToStaticMarkup(
    <Comparison
      value={{
        services: 1,
        changed: true,
        start_line: 3,
        before: 'removed\nshared\nold\n',
        after: 'added\nshared\nnew\n',
        truncated: false,
        before_invalid: false,
        after_invalid: false,
      }}
    />,
  );
  expect(html).toContain('第 3 行');
  expect(html).toMatch(/bg-\(--danger-muted\)[^>]*>− removed/);
  expect(html).toMatch(/bg-\(--success-muted\)[^>]*>\+ added/);
  expect(html).toMatch(/class="block px-3 "> +shared/);
});

import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import type { Catalog } from '@/api/public-status';
import { RegistrationCategorySummary } from './CreateRegistrationToken';

const catalog: Catalog = {
  revision: 3,
  items: [
    { kind: 'group', id: 'g1', name: '亚太', shared: false },
    { kind: 'tag', id: 't1', name: '中转', shared: true },
    { kind: 'tag', id: 't2', name: '香港', shared: false },
    { kind: 'tag', id: 't3', name: '测试', shared: false },
  ],
};

it('shows only the selected group and tags, resolving their current names in catalog order', () => {
  const html = renderToStaticMarkup(
    <RegistrationCategorySummary ids={['t2', 'g1', 't1']} catalog={catalog} />,
  );
  expect(html).toContain('亚太');
  expect(html).toContain('中转、香港');
  expect(html).not.toContain('测试');
  expect(
    renderToStaticMarkup(<RegistrationCategorySummary ids={['t2']} catalog={catalog} />),
  ).not.toContain('分组');
});

it('distinguishes a legacy token without defaults from an unavailable classification', () => {
  expect(renderToStaticMarkup(<RegistrationCategorySummary catalog={null} />)).toBe('');
  for (const current of [null, catalog]) {
    const html = renderToStaticMarkup(
      <RegistrationCategorySummary ids={['g1', 'removed-id']} catalog={current} />,
    );
    expect(html).toContain('待刷新');
    expect(html).not.toContain('removed-id');
  }
});

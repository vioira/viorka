import { act } from 'react';
import { createRoot } from 'react-dom/client';
import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import type { AlertRule } from '@/api/alerts';
import { type ApiTransport, installApiTransport } from '@/api/client';
import type { Catalog } from '@/api/public-status';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import RuleScopePicker, { useRuleOptions } from './RuleScopePicker';
import { ruleScope, scopedRule, scopeOf } from './rule-condition';

const rule: AlertRule = {
  id: 'cpu',
  name: 'CPU 告警',
  metric: 'cpu',
  mode: 'average',
  threshold: 90,
  window_minutes: 5,
  repeat_minutes: 0,
  enabled: true,
  recovery: true,
  nodes: [],
  channels: [],
  template: 'default',
};
const exceptions = { exclude_nodes: ['lab'], exclude_categories: ['maintenance'] };

describe('alert rule scope', () => {
  it('opens a legacy rule unchanged and keeps an all-server rule dynamic after adding exclusions', () => {
    expect(scopeOf(rule)).toBe('all');
    expect(scopedRule(rule, 'all')).toEqual(rule);
    expect(ruleScope(rule)).toBe('全部服务器（含后续新增）');
    const dynamic = { ...rule, ...exceptions };
    expect(scopeOf(dynamic)).toBe('all');
    expect(scopedRule(dynamic, 'all')).toEqual(dynamic);
    expect(ruleScope(dynamic)).toBe('全部服务器（含后续新增），排除 1 台服务器、1 个分组或标签');
  });

  it('never converts an empty restricted selection into all servers', () => {
    expect(scopedRule({ ...rule, ...exceptions }, 'category')).toBeNull();
    expect(scopedRule({ ...rule, categories: [], nodes: ['old'] }, 'category')).toBeNull();
    expect(scopedRule({ ...rule, categories: ['edge'] }, 'some')).toBeNull();
  });

  it('retains inactive choices in the draft and saves only the visible scope', () => {
    const categories = ['edge', 'production'];
    const nodes = ['one'];
    const draft = { ...rule, ...exceptions, nodes, categories };
    expect(scopedRule(draft, 'all')).toEqual({ ...rule, ...exceptions });
    expect(scopedRule(draft, 'some')).toEqual({ ...rule, nodes });
    const byCategory = { ...rule, ...exceptions, categories };
    expect(scopedRule(draft, 'category')).toEqual(byCategory);
    expect(scopeOf(byCategory)).toBe('category');
    expect(ruleScope(byCategory)).toBe('匹配 2 个分组或标签，排除 1 台服务器、1 个分组或标签');
    expect(scopeOf({ ...rule, nodes })).toBe('some');
    expect(ruleScope({ ...rule, nodes })).toBe('1 台指定服务器');
  });

  it('does not mark the form dirty after clearing an optional exclusion', () => {
    const initial = { ...rule, categories: ['edge'] };
    const cleared = { ...initial, exclude_nodes: [], exclude_categories: [] };
    expect(JSON.stringify(scopedRule(cleared, 'category'))).toBe(
      JSON.stringify(scopedRule(initial, 'category')),
    );
  });
});

describe('scope picker selection labels', () => {
  const catalog: Catalog = {
    revision: 1,
    items: [
      { id: 'edge', name: '边缘', kind: 'group', shared: false },
      { id: 'edge-tag', name: '边缘', kind: 'tag', shared: false },
    ],
  };
  function render(
    mode: 'category' | 'exclude',
    patch: Partial<AlertRule>,
    directory: Catalog | null = catalog,
  ) {
    return renderToStaticMarkup(
      <ToastStackProvider>
        <RuleScopePicker
          mode={mode}
          disabled={false}
          rule={{ ...rule, ...patch }}
          options={{
            saved: {
              items: [],
              total: 0,
              hasMore: false,
              loading: false,
              failed: false,
              loadMore: undefined,
            },
            nodeNames: new Map([['edge', '边缘节点']]),
            catalog: directory,
            loading: !directory,
            refresh: vi.fn(),
            rememberNode: vi.fn(),
            openCategories: vi.fn(),
            ready: !!directory,
          }}
          onChange={vi.fn()}
        />
      </ToastStackProvider>,
    );
  }
  it('distinguishes identical names and IDs across server, group and tag branches', () => {
    expect(render('category', { categories: ['edge'] })).toContain('分组 / 边缘');
    expect(render('category', { categories: ['edge-tag'] })).toContain('标签 / 边缘');
    const html = render('exclude', { exclude_nodes: ['edge'], exclude_categories: ['edge'] });
    expect(html).toContain('服务器 / 边缘节点');
    expect(html).toContain('共 2 项');
  });
  it('only marks missing categories as removed after the catalog has loaded', () => {
    const patch = { exclude_categories: ['missing'] };
    expect(render('exclude', patch, null)).not.toContain('已移除');
    expect(render('exclude', patch)).toContain('已移除 / missing');
  });
});

let options: ReturnType<typeof useRuleOptions>;
function OptionsHarness({ ids }: { ids: string[] }) {
  options = useRuleOptions('all', { ...rule, exclude_nodes: ids });
  return null;
}

it('looks up saved exceptions by ID or page and keeps new selections across searches', async () => {
  const doc = new EventTarget();
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  vi.stubGlobal('document', doc);
  vi.stubGlobal('window', { HTMLIFrameElement: class {} });
  const root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
    }) as unknown as HTMLElement,
  );
  const transport = vi.fn<ApiTransport>();
  const uninstall = installApiTransport(transport);
  const render = (ids: string[]) =>
    root.render(
      <ToastStackProvider>
        <OptionsHarness ids={ids} />
      </ToastStackProvider>,
    );
  try {
    await act(async () => render([]));
    expect(transport).not.toHaveBeenCalled();
    const last = { id: 'n21', name: '末尾服务器' };
    transport.mockResolvedValueOnce({ items: [last], total: 1 });
    await act(async () => render(['n21']));
    expect(transport.mock.calls[0][0]).toBe('listNodeOptions');
    expect(transport.mock.calls[0][1].query).toEqual({ q: 'n21', pageIndex: '1', pageSize: '20' });
    expect(options.nodeNames.get('n21')).toBe(last.name);
    transport
      .mockResolvedValueOnce({
        items: Array.from({ length: 20 }, (_, i) => ({ id: `n${i + 1}`, name: '服务器' })),
        total: 21,
      })
      .mockResolvedValueOnce({ items: [last], total: 21 });
    await act(async () => render(['n1', 'n21']));
    expect(transport.mock.calls[2][1].query).toEqual({ pageIndex: '2', pageSize: '20' });
    expect(options.ready).toBe(true);
    await act(async () => {
      options.rememberNode({ id: 'n22', name: '新服务器' });
      render(['n1', 'n21', 'n22']);
    });
    expect(transport).toHaveBeenCalledTimes(3);
    expect(options.nodeNames.get('n22')).toBe('新服务器');
    expect(options.nodeNames.get('n21')).toBe(last.name);
  } finally {
    await act(async () => root.unmount());
    uninstall();
    vi.unstubAllGlobals();
  }
});

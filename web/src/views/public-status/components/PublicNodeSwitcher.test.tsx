import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it } from 'vitest';
import type { StatusDirectoryNode, StatusNode } from '@/api/public-status';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import {
  filterPublicNodes,
  nextPublicNodeActiveIndex,
  PublicNodeSwitcherList,
  PublicNodeSwitcherMenu,
  resolveInitialPublicNodeIndex,
} from './PublicNodeSwitcher';

function makePublicNode(overrides: Partial<StatusDirectoryNode> = {}): StatusDirectoryNode {
  return {
    id: 'n-1',
    alias: 'xn',
    group: '',
    kind: 'vps',
    online: true,
    country: 'AU',
    subdivision: '',
    city: '悉尼',
    ...overrides,
  };
}

describe('PublicNodeSwitcher helpers', () => {
  it('filters public nodes by keyword and onlineOnly', () => {
    const nodes = [
      makePublicNode({ id: 'n-1', alias: 'xn', group: '亚太', online: true }),
      makePublicNode({
        id: 'n-2',
        alias: 'niu',
        group: '美西',
        country: 'US',
        city: '',
        online: false,
      }),
    ];

    expect(filterPublicNodes(nodes, '', false).map((n) => n.id)).toEqual(['n-1', 'n-2']);
    expect(filterPublicNodes(nodes, '', true).map((n) => n.id)).toEqual(['n-1']);
    expect(filterPublicNodes(nodes, '美西', false).map((n) => n.id)).toEqual(['n-2']);
    expect(filterPublicNodes(nodes, '悉尼', false).map((n) => n.id)).toEqual(['n-1']);
  });

  it('wraps keyboard navigation and resolves initial active index', () => {
    const nodes = [makePublicNode({ id: 'n-1' }), makePublicNode({ id: 'n-2', alias: 'niu' })];
    expect(nextPublicNodeActiveIndex(-1, 0, 1)).toBe(-1);
    expect(nextPublicNodeActiveIndex(0, 2, -1)).toBe(1);
    expect(nextPublicNodeActiveIndex(1, 2, 1)).toBe(0);
    expect(resolveInitialPublicNodeIndex(nodes, 'n-2')).toBe(1);
    expect(resolveInitialPublicNodeIndex(nodes, 'missing')).toBe(0);
    expect(resolveInitialPublicNodeIndex([], 'n-2')).toBe(-1);
  });
  it('matches both original and displayed region codes', () => {
    const hk = makePublicNode({ country: 'HK', city: '' });
    for (const query of ['HK', 'cnhk', '中国香港']) {
      expect(filterPublicNodes([hk], query, false)).toEqual([hk]);
    }
  });
});

describe('PublicNodeSwitcher rendering', () => {
  it('renders unified listbox options and highlights the pending target distinctly', () => {
    const xn = makePublicNode({ id: 'n-1', alias: 'xn', online: true });
    const niu = makePublicNode({
      id: 'n-2',
      alias: 'niu',
      country: 'US',
      city: '',
      online: true,
    });
    const nodes = [xn, niu];

    const html = renderToStaticMarkup(
      <PublicNodeSwitcherList
        listboxId="public-nodes-listbox"
        directory={nodes}
        nodes={nodes}
        filtered={nodes}
        currentId="n-1"
        query=""
        onlineOnly={false}
        loading={false}
        activeIndex={1}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearFilter={() => {}}
      />,
    );

    const buttons = html.match(/<button[\s\S]*?<\/button>/g) ?? [];
    expect(buttons).toHaveLength(2);
    expect(html).toContain('role="listbox"');
    expect(html).toContain('共 2 个节点');
    expect(buttons[0]).toContain('aria-current="page"');
    expect(buttons[0]).not.toContain('data-active="true"');
    expect(buttons[0]).not.toContain('bg-(--table-row-selected)');
    expect(buttons[1]).toContain('data-active="true"');
    expect(buttons[1]).toContain('border-(--table-row-selected-border)');
    expect(buttons[1]).toContain('bg-(--table-row-selected)');
    expect(buttons[1]).toContain('lucide-corner-down-left');
  });

  it('shows clear-filter action for no results and reload action for unknown directory', () => {
    const noResultsHtml = renderToStaticMarkup(
      <PublicNodeSwitcherList
        listboxId="public-nodes-listbox"
        directory={[makePublicNode()]}
        nodes={[makePublicNode()]}
        filtered={[]}
        currentId="n-1"
        query=""
        onlineOnly
        loading={false}
        activeIndex={-1}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearFilter={() => {}}
      />,
    );
    expect(noResultsHtml).toContain('没有匹配的公开节点');
    expect(noResultsHtml).toContain('清除筛选');

    const unknownHtml = renderToStaticMarkup(
      <PublicNodeSwitcherList
        listboxId="public-nodes-listbox"
        directory={null}
        nodes={[]}
        filtered={[]}
        currentId="n-1"
        query=""
        onlineOnly={false}
        loading={false}
        activeIndex={-1}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearFilter={() => {}}
      />,
    );
    expect(unknownHtml).toContain('公开节点列表尚未读取');
    expect(unknownHtml).toContain('重新加载');
  });

  it('renders trigger with chevron and matched-height adjacent buttons', () => {
    const current = {
      ...makePublicNode({ id: 'n-1', alias: 'xn' }),
      tags: [],
      last_seen_at: '2026-12-04T07:00:00Z',
    } as unknown as StatusNode;
    const sibling = makePublicNode({ id: 'n-2', alias: 'niu', country: 'US', city: '' });

    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <PublicNodeSwitcherMenu
            current={current}
            directory={[current, sibling]}
            onOpen={() => {}}
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );

    expect(html).toContain('切换公开节点');
    expect(html).toContain('lucide-chevron-down');
    expect(html).toContain('上一节点：niu');
    expect(html).toContain('下一节点：niu');
  });
});

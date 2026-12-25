import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { NodeRecord } from '@/api/nodes';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import NodeSwitcher, {
  filterSwitcherNodes,
  NodeSwitcherList,
  nextNodeActiveIndex,
  resolveInitialNodeIndex,
} from './NodeSwitcher';

vi.mock('@/hooks/session-snapshots-context', () => ({
  useNodeSnapshots: () => ({ list: () => undefined }),
}));

function makeNode(overrides: Partial<NodeRecord> = {}): NodeRecord {
  return {
    id: 'n-1',
    name: 'xn',
    kind: 'vps',
    state: 'online',
    last_seen_at: '2026-12-04T07:00:00Z',
    os: 'linux',
    arch: 'amd64',
    agent_version: '0.3.3',
    location: {
      country_code: 'AU',
      subdivision: '',
      city: '悉尼',
    },
    ...overrides,
  };
}

describe('NodeSwitcher helpers', () => {
  it('matches public IPs and connection state, including a pasted mixed-case IPv6 address', () => {
    const inventory = {
      sampled_at: '',
      os_id: 'debian',
      os_name: 'Debian',
      os_version: '12',
      public_ipv4: '203.0.113.15',
      public_ipv6: '2001:db8::abc',
      errors: [],
    };
    const target = makeNode({ id: 'other', state: 'offline', inventory });
    for (const query of ['203.0.113', ' 2001:DB8::ABC ', '离线']) {
      expect(filterSwitcherNodes([makeNode(), target], query)).toEqual([target]);
    }
    expect(filterSwitcherNodes([target], '在线')).toEqual([]);
    const prefix = makeNode({
      inventory: { ...inventory, public_ipv4: '203.0.113.150' },
    });
    expect(filterSwitcherNodes([prefix, target], '203.0.113.15')).toEqual([target, prefix]);
  });

  it('filters nodes by name, region, kind, domain, or category', () => {
    const nodes = [
      makeNode({ id: 'n-1', name: 'xn', kind: 'vps', domain: 'syd.example.com' }),
      makeNode({
        id: 'n-2',
        name: 'niu',
        kind: 'nat',
        location: { country_code: 'US', subdivision: '', city: '' },
        categories: [{ id: 'c-1', kind: 'group', name: '美西直连', shared: false }],
      }),
    ];

    expect(filterSwitcherNodes(nodes, '').map((n) => n.id)).toEqual(['n-1', 'n-2']);
    expect(filterSwitcherNodes(nodes, '悉尼').map((n) => n.id)).toEqual(['n-1']);
    expect(filterSwitcherNodes(nodes, 'nat').map((n) => n.id)).toEqual(['n-2']);
    expect(filterSwitcherNodes(nodes, '美西').map((n) => n.id)).toEqual(['n-2']);
    expect(filterSwitcherNodes(nodes, 'syd.example').map((n) => n.id)).toEqual(['n-1']);
  });

  it('wraps keyboard navigation and resolves initial active index', () => {
    const nodes = [makeNode({ id: 'n-1' }), makeNode({ id: 'n-2', name: 'niu' })];
    expect(nextNodeActiveIndex(-1, 0, 1)).toBe(-1);
    expect(nextNodeActiveIndex(0, 2, -1)).toBe(1);
    expect(nextNodeActiveIndex(1, 2, 1)).toBe(0);
    expect(resolveInitialNodeIndex(nodes, 'n-2')).toBe(1);
    expect(resolveInitialNodeIndex(nodes, 'unknown')).toBe(0);
    expect(resolveInitialNodeIndex([], 'n-2')).toBe(-1);
  });
});

describe('NodeSwitcher rendering', () => {
  it('bounds the first render, exposes the current row and shows matched addresses', () => {
    const nodes = Array.from({ length: 86 }, (_, i) =>
      makeNode({ id: `node-${i}`, domain: `node-${i}.example.com` }),
    );
    const list = (index: number, query = '') =>
      renderToStaticMarkup(
        <NodeSwitcherList
          listboxId="directory"
          nodes={nodes}
          filteredNodes={filterSwitcherNodes(nodes, query)}
          currentNode={nodes[index]}
          query={query}
          loading
          activeIndex={index}
          switchingId={null}
          onActiveIndexChange={vi.fn()}
          onSelect={vi.fn()}
          onRetry={vi.fn()}
          onClearSearch={vi.fn()}
        />,
      );
    const first = list(0);
    expect(first.match(/role="option"/g)).toHaveLength(30);
    expect(first.match(/tabindex="0"/g)).toHaveLength(1);
    expect(first).toContain('aria-setsize="86"');
    expect(first).toContain('aria-busy="true"');
    const later = list(72, 'example.com');
    expect(later).toContain('aria-posinset="73"');
    expect(later).toContain('aria-current="page"');
    expect(later).toContain('>node-72.example.com<');
    const none = list(-1, 'nomatch');
    expect(none).toContain('正在读取节点');
    expect(none).not.toContain('没有匹配的节点');
  });

  it('shows the full region in the trigger and matches either region code', () => {
    const node = makeNode({ location: { country_code: 'HK', subdivision: '香港', city: '' } });
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <NodeSwitcher node={node} missing={false} />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('title="中国香港"');
    expect(html).toContain('>中国香港</span>');
    expect(html).toMatch(/aria-label="切换节点，当前[^"]+，中国香港"/);
    for (const query of ['香港', '中国香港', 'HK', 'cnhk']) {
      expect(filterSwitcherNodes([node], query)).toEqual([node]);
    }
  });

  it('renders unified listbox options and highlights the pending target distinctly', () => {
    const xn = makeNode({ id: 'n-1', name: 'xn', state: 'online' });
    const niu = makeNode({
      id: 'n-2',
      name: 'niu',
      state: 'online',
      location: { country_code: 'US', subdivision: '', city: '' },
    });
    const nodes = [xn, niu];

    const html = renderToStaticMarkup(
      <NodeSwitcherList
        listboxId="nodes-listbox"
        nodes={nodes}
        filteredNodes={nodes}
        currentNode={niu}
        query=""
        loading={false}
        activeIndex={0}
        switchingId={null}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearSearch={() => {}}
      />,
    );

    const buttons = html.match(/<button[\s\S]*?<\/button>/g) ?? [];
    expect(buttons).toHaveLength(2);
    expect(html).toContain('role="listbox"');
    expect(html).toContain('共 2 个节点');
    expect(buttons[0]).toContain('data-active="true"');
    expect(buttons[0]).toContain('border-(--accent-strong)');
    expect(buttons[0]).toContain('bg-(--table-row-selected)');
    expect(buttons[0]).toContain('lucide-corner-down-left');
    expect(buttons[1]).toContain('aria-current="page"');
    expect(buttons[1]).not.toContain('data-active="true"');
    expect(buttons[1]).not.toContain('bg-(--table-row-selected)');
  });

  it('shows clear-filter action for no results and reload action for unknown state', () => {
    const noResultsHtml = renderToStaticMarkup(
      <NodeSwitcherList
        listboxId="nodes-listbox"
        nodes={[makeNode()]}
        filteredNodes={[]}
        currentNode={null}
        query="jp"
        loading={false}
        activeIndex={-1}
        switchingId={null}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearSearch={() => {}}
      />,
    );
    expect(noResultsHtml).toContain('没有匹配的节点');
    expect(noResultsHtml).toContain('清除筛选');

    const unknownHtml = renderToStaticMarkup(
      <NodeSwitcherList
        listboxId="nodes-listbox"
        nodes={null}
        filteredNodes={[]}
        currentNode={null}
        query=""
        loading={false}
        activeIndex={-1}
        switchingId={null}
        onActiveIndexChange={() => {}}
        onSelect={() => {}}
        onRetry={() => {}}
        onClearSearch={() => {}}
      />,
    );
    expect(unknownHtml).toContain('节点列表尚未读取');
    expect(unknownHtml).toContain('重新加载');
  });

  it('renders trigger safely on initial SSR render', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <NodeSwitcher node={null} missing={false} />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('正在读取节点');
    expect(html).toContain('切换节点');
    expect(html).not.toContain('地区未知');
  });

  it('keeps the switcher accessible after a failed initial detail read', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <NodeSwitcher node={null} missing={false} loading={false} />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('切换节点，节点尚未读取');
    expect(html).not.toContain('正在读取节点');
  });
});

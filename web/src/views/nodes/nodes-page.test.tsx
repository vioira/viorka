import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { Session } from '@/api/auth';
import type { Category } from '@/api/public-status';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { BatchCategoryBar } from '@/components/node-classification';
import NodeSummaryTable from '@/components/node-summary-table';
import type { ListedNode } from '@/hooks/use-nodes';
import NodeFilterBar from './components/NodeFilterBar';
import NodeGroupedList from './components/NodeGroupedList';
import NodeInventoryTable from './components/NodeInventoryTable';
import { countNodeFacets, defaultNodeFilters } from './node-filters';

const adminSession: Session = {
  csrf_token: 'csrf-token',
  expires_at: '2026-12-31T00:00:00Z',
  user: { id: 'u1', username: 'admin', role: 'admin' },
};

const groupA: Category = { id: 'grp-a', kind: 'group', name: '日本生产', shared: true };
const tag1: Category = { id: 'tag-1', kind: 'tag', name: 'CN2', shared: true };
const tag2: Category = { id: 'tag-2', kind: 'tag', name: 'BGP', shared: false };
const tag3: Category = { id: 'tag-3', kind: 'tag', name: '原生IP', shared: false };

describe('nodes refactored views', () => {
  it('renders dedicated group/tag column with overflow indicator and selection checkboxes', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <MemoryRouter>
          <NodeSummaryTable
            showAll
            selectable
            selectedKeys={['n1']}
            onSelectionChange={vi.fn()}
            onRowClick={vi.fn()}
            onFilterByGroup={vi.fn()}
            onFilterByTag={vi.fn()}
            renderCategoryEditor={() => <button type="button">行内编辑</button>}
            nodes={[
              {
                id: 'n1',
                name: '东京-01',
                group: groupA,
                tags: [tag1, tag2, tag3],
                region: '日本',
                os: 'Debian 13',
                kind: '公网 VPS',
                state: 'online',
                uptime: '1 天',
                cost: '50 CNY / 月',
                expiry: '2026-12-30',
                expiryDate: '2026-12-30',
                cpu: 20,
                memory: 40,
                traffic: 5,
                trafficQuotaPercent: 0,
                trafficQuotaSummary: '本月计费流量 5 GB / 配额 3 TB',
                trafficUploadLabel: '2.0 GB',
                trafficDownloadLabel: '3.0 GB',
              },
            ]}
          />
        </MemoryRouter>
      </ToastStackProvider>,
    );
    expect(html).toContain('分组与标签');
    expect(html).toContain('日本生产');
    expect(html).toContain('CN2');
    expect(html).toContain('BGP');
    expect(html).toContain('+1');
    expect(html).toContain('行内编辑');
    expect(html).toContain('查看东京-01的每日流量');
    expect(html).toContain('aria-description="本月计费流量 5 GB / 配额 3 TB"');
    expect(html).toContain('配额 0%');
    expect(html).not.toContain('每日上下行流量');
    expect(html).toContain('data-card="node"');
    expect(html).toContain('data-selected="true"');
    expect(html).toContain('data-clickable="true"');
    expect(html).toContain('data-select-cell=""');
  });

  it('renders pending node install action without empty progress bars', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <MemoryRouter>
          <NodeSummaryTable
            showAll
            nodes={[
              {
                id: 'n-pending',
                name: 'de-frankfurt-05',
                region: '待探测地区',
                os: '待上报',
                kind: '公网 VPS',
                state: 'pending',
                uptime: '暂无数据',
                cost: '未设置',
                expiry: '永不过期',
                expiryDate: '永不过期',
                installAction: <button type="button">查看安装命令</button>,
                cpu: null,
                memory: null,
                traffic: null,
              },
            ]}
          />
        </MemoryRouter>
      </ToastStackProvider>,
    );
    expect(html).toContain('等待 Agent 注册接入');
    expect(html).toContain('查看安装命令');
    expect(html).not.toContain('role="progressbar"');
  });

  it('renders host address, hardware specs, disk usage, TCP probes, and omits placeholder quota label', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <MemoryRouter>
          <NodeSummaryTable
            showAll
            nodes={[
              {
                id: 'n-sg',
                name: 'sg-edge-01',
                region: '新加坡',
                os: 'Debian 13',
                arch: 'amd64',
                agentVersion: '0.4.2',
                engine_capable: true,
                publicHost: '203.0.113.10',
                ipv4: '203.0.113.10',
                ipv6: '2001:db8::10',
                kind: '公网 VPS',
                state: 'online',
                uptime: '9 天 3 小时',
                cost: '免费',
                expiry: '永不过期',
                expiryDate: '永不过期',
                engines: ['Realm 2.9.6'],
                cpu: 0.5,
                cpuCores: 2,
                memory: 30.1,
                ramTotalLabel: '2.0 GB',
                disk: 42,
                diskTotalLabel: '40.0 GB',
                traffic: 0.013,
                trafficUnlimited: true,
                monthlyTrafficLabel: '154 GB',
                trafficUploadLabel: '7.8 MB',
                trafficDownloadLabel: '5.5 MB',
                tcpProbes: {
                  sampled_at: '2026-11-29T10:00:00Z',
                  expires_at: '2026-11-29T10:02:00Z',
                  targets: [
                    { name: '浙江电信', target: '202.96.128.86:443', ping: 347.2, loss: 0 },
                    { name: '浙江联通', target: '112.17.0.1:443', ping: 452.1, loss: 10 },
                    { name: '浙江移动', target: '211.140.13.188:443', ping: 69.4, loss: 0 },
                  ],
                },
              },
            ]}
          />
        </MemoryRouter>
      </ToastStackProvider>,
    );
    expect(html).toContain('203.0.113.10');
    expect(html).toContain('双栈');
    expect(html).toContain('amd64');
    expect(html).not.toContain('可管理引擎');
    expect(html).toContain('Realm 2.9.6');
    expect(html).toContain('title="Agent 版本 v0.4.2"');
    expect(html).toContain('>v0.4.2<');
    expect(html).toContain('2 核');
    expect(html).toContain('2.0 GB');
    expect(html).toContain('40.0 GB');
    expect(html).toContain('42%');
    expect(html).toContain('浙江电信');
    expect(html).toContain('347 ms');
    expect(html).toContain('浙江联通');
    expect(html).toContain('10%');
    expect(html).toContain('浙江移动');
    expect(html).toContain('69 ms');
    expect(html).toContain('查看sg-edge-01的每日流量');
    expect(html).toContain('aria-description="无限流量，本月已用 154 GB"');
    expect(html).toContain('本月 154 GB');
    expect(html).not.toContain('>无<');
  });

  it('keeps the TCP row on offline cards with or without a sample', () => {
    const offline = {
      id: 'offline',
      region: '日本',
      os: 'Debian',
      kind: '公网 VPS',
      state: 'offline',
      uptime: '暂无数据',
      cost: '免费',
      expiry: '永不过期',
      expiryDate: '永不过期',
      cpu: null,
      memory: null,
      traffic: null,
    };
    const sample = {
      sampled_at: '2026-11-29T10:00:00Z',
      expires_at: '2026-11-29T10:02:00Z',
      targets: [{ name: '自定义线路', target: 'example.test:443', ping: 23, loss: 5 }],
    };
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <NodeSummaryTable
          nodes={[
            { ...offline, tcpProbes: sample },
            { ...offline, id: 'no-sample', tcpProbes: null },
          ]}
        />
      </MemoryRouter>,
    );
    expect(html.match(/aria-label="延迟探测"/g)).toHaveLength(2);
    expect(html).toContain('自定义线路');
    expect(html).toContain('23 ms');
    expect(html).toContain('5%');
    const emptyProbe = html.slice(html.lastIndexOf('aria-label="延迟探测"')).split('</article>')[0];
    expect(emptyProbe).toContain('暂无数据');
    expect(emptyProbe).not.toMatch(/超时|丢包|\d ms/);
  });

  it('renders active filter chips and matched count in NodeFilterBar', () => {
    const categories = [groupA, tag1, tag2];
    const counts = countNodeFacets([], categories, Date.parse('2026-11-25T00:00:00Z'));
    const html = renderToStaticMarkup(
      <NodeFilterBar
        filters={{
          ...defaultNodeFilters,
          query: 'tokyo',
          states: ['online'],
          group: 'grp-a',
          tags: ['tag-1', 'tag-2'],
          tagMode: 'all',
        }}
        counts={counts}
        categories={categories}
        matchedCount={2}
        totalCount={10}
        disabled={false}
        onChange={vi.fn()}
      />,
    );
    expect(html).toContain('搜索：tokyo');
    expect(html).toContain('状态：在线');
    expect(html).toContain('分组：日本生产');
    expect(html).toContain('标签（全部匹配）：CN2、BGP');
    expect(html).toContain('显示 2 / 10 台节点');
    expect(html).toContain('清除全部');
  });

  it('renders inventory rows in page order with a single Agent version prefix', () => {
    const base: ListedNode = {
      id: 'z',
      name: 'Zeta',
      kind: 'vps',
      state: 'online',
      last_seen_at: '',
      os: 'debian',
      arch: 'amd64',
      agent_version: 'v0.4.2',
      engine_capable: false,
    };
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <MemoryRouter>
          <NodeInventoryTable
            loaded
            loading={false}
            nodes={[
              base,
              { ...base, id: 'a', name: 'Alpha', engine_capable: true, engine_profile: 'xray' },
            ]}
          />
        </MemoryRouter>
      </ToastStackProvider>,
    );
    expect(Array.from(html.matchAll(/href="\/nodes\/([^"]+)"/g), (match) => match[1])).toEqual([
      'z',
      'a',
    ]);
    expect(html).toContain('>v0.4.2<');
    expect(html).not.toContain('无引擎管理');
    expect(html).toContain('仅 xray');
    expect(html).not.toContain('data-has-sortable=');
  });

  it('renders collapsible group sections in NodeGroupedList', () => {
    const nodes: ListedNode[] = [
      {
        id: 'n1',
        name: '东京-01',
        kind: 'vps',
        state: 'online',
        last_seen_at: '',
        os: 'debian',
        arch: 'amd64',
        agent_version: '0.4.2',
        engine_capable: false,
        engines: [],
        categories: [groupA, tag1],
      },
      {
        id: 'n2',
        name: '未分组测试',
        kind: 'nat',
        state: 'offline',
        last_seen_at: '',
        os: 'alpine',
        arch: 'amd64',
        agent_version: '0.4.2',
        categories: [],
      },
    ];
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <MemoryRouter>
          <NodeGroupedList
            nodes={nodes}
            categories={[groupA, tag1]}
            loaded
            loading={false}
            selectable
            selectedKeys={[]}
            onSelectionChange={vi.fn()}
            onFilterByGroup={vi.fn()}
            onFilterByTag={vi.fn()}
          />
        </MemoryRouter>
      </ToastStackProvider>,
    );
    expect(html).toContain('日本生产');
    expect(html).toContain('公开');
    expect(html).toContain('在线 1 / 1');
    expect(html).not.toContain('无引擎管理');
    expect(html).toContain('引擎历史：无记录');
    expect(html).toContain('未分组');
    expect(html).toContain('在线 0 / 1');
  });

  it('renders BatchCategoryBar as a fixed floating dock with mobile dock clearance and omits markup when closed', () => {
    const selected: ListedNode[] = [
      {
        id: 'n1',
        name: '东京-01',
        kind: 'vps',
        state: 'online',
        last_seen_at: '',
        os: 'debian',
        arch: 'amd64',
        agent_version: '0.4.2',
        categories: [groupA, tag1],
      },
    ];
    const openHtml = renderToStaticMarkup(
      <ToastStackProvider>
        <BatchCategoryBar
          open
          session={adminSession}
          selectedNodes={selected}
          filteredCount={3}
          catalog={{ revision: 1, items: [groupA, tag1] }}
          onCatalogChange={vi.fn()}
          onSelectAllFiltered={vi.fn()}
          onClearSelection={vi.fn()}
          onExitBatchMode={vi.fn()}
          onChange={vi.fn()}
        />
      </ToastStackProvider>,
    );
    expect(openHtml).toContain('fixed');
    expect(openHtml).toContain('--mobile-dock-offset');
    expect(openHtml).toContain('已选 1 台');
    expect(openHtml).toContain('全选 (3)');
    expect(openHtml).toContain('分配分组');
    expect(openHtml).toContain('管理标签');
    expect(openHtml).toContain('删除节点');
    expect(openHtml).toContain('aria-label="退出批量选择"');
    expect(openHtml).toContain('sm:hidden!');
    expect(openHtml).toContain('max-sm:hidden!');

    const closedHtml = renderToStaticMarkup(
      <ToastStackProvider>
        <BatchCategoryBar
          open={false}
          session={adminSession}
          selectedNodes={[]}
          filteredCount={3}
          catalog={{ revision: 1, items: [groupA, tag1] }}
          onCatalogChange={vi.fn()}
          onSelectAllFiltered={vi.fn()}
          onClearSelection={vi.fn()}
          onExitBatchMode={vi.fn()}
          onChange={vi.fn()}
        />
      </ToastStackProvider>,
    );
    expect(closedHtml).not.toContain('批量节点操作');
  });
});

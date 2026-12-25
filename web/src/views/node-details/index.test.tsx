import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Outlet, Route, Routes } from 'react-router';
import { expect, it, vi } from 'vitest';
import OverviewResources from './components/OverviewResources';
import NodeDetailsPage from './index';

const loads = vi.hoisted(() => ({ engines: vi.fn(), settings: vi.fn(), catalog: vi.fn() }));
vi.mock('./components/EngineServices', () => {
  loads.engines();
  return { default: () => null };
});
vi.mock('./components/NodeSettings', () => {
  loads.settings();
  return { default: () => null };
});
vi.mock('./components/NodeOverview', () => ({ default: () => 'overview' }));
vi.mock('./use-node', () => ({
  useNode: (id: string) => ({
    node: { id, name: 'test', kind: 'vps', state: 'online' },
    metrics: { state: 'connecting' },
  }),
}));
vi.mock('@/components/node-classification', () => ({ useCategoryCatalog: loads.catalog }));

function render(tab: string) {
  return renderToStaticMarkup(
    <MemoryRouter initialEntries={[`/nodes/n1?tab=${tab}`]}>
      <Routes>
        <Route element={<Outlet context={{ user: { id: 'u', role: 'admin' } }} />}>
          <Route path="/nodes/:nodeId" element={<NodeDetailsPage />} />
        </Route>
      </Routes>
    </MemoryRouter>,
  );
}

it('保留独立的计费说明，离线时仍能从当月流量查看历史', () => {
  const html = renderToStaticMarkup(<OverviewResources node={{ id: 'n1', name: '测试节点' }} />);
  expect(html).toContain('aria-label="查看测试节点的每日流量"');
  expect(html).toContain('>每日流量</span>');
  expect(html).not.toContain('after:inset-0');
  expect(html).toContain('查看流量计费信息');
  expect(html).not.toContain('每日上下行流量');
});

it('opens the overview without evaluating editors and only loads the requested tab', async () => {
  expect(render('overview')).toContain('overview');
  await vi.dynamicImportSettled();
  expect(loads.engines).not.toHaveBeenCalled();
  expect(loads.settings).not.toHaveBeenCalled();
  expect(loads.catalog).toHaveBeenLastCalledWith(false);
  render('engines');
  await vi.dynamicImportSettled();
  expect(loads.engines).toHaveBeenCalledOnce();
  expect(loads.settings).not.toHaveBeenCalled();
  expect(loads.catalog).toHaveBeenLastCalledWith(false);
  render('settings');
  await vi.dynamicImportSettled();
  expect(loads.settings).toHaveBeenCalledOnce();
  expect(loads.catalog).toHaveBeenLastCalledWith(true);
});

import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { expect, it, vi } from 'vitest';
import type { MeterHealthItem } from '@/api/meter-health';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import MeterHealth from './MeterHealth';

const item = {
  user_id: 'u',
  username: 'alice',
  engine_id: 'e',
  engine: 'xray',
  service_id: 's',
  kind: 'subscription',
  required: true,
  state: 'waiting',
  used_bytes: '1024',
} satisfies MeterHealthItem;

let meters: MeterHealthItem[] = [];
let loaded = false;
vi.mock('@/hooks/use-page-list', () => ({
  usePageList: ({ errorMessage }: { errorMessage: string }) => {
    const items = errorMessage.includes('计量') ? meters : [];
    return { items, loaded, loading: !loaded, total: items.length, pageSize: 10, page: 1 };
  },
}));

const render = () =>
  renderToStaticMarkup(
    <ToastStackProvider>
      <MemoryRouter>
        <MeterHealth nodeID="node" serviceMeter="permission_denied" />
      </MemoryRouter>
    </ToastStackProvider>,
  );

it('keeps the two lists separate and does not report empty while loading', () => {
  const pending = render();
  expect(pending).toContain('正在加载当前授权和线路计量');
  expect(pending).toContain('NET_ADMIN');
  expect(pending).not.toContain('暂无流量校准记录');
  loaded = true;
  meters = [
    item,
    { ...item, user_id: 'v', state: 'error', reason: 'counter_gap' },
    { ...item, user_id: 'w', state: 'error', reason: 'table_error' },
  ];
  const html = render();
  for (const label of [
    '等待首次计量',
    '尚未收到有效读数',
    '计量异常',
    '计数器不连续',
    '服务计量表异常',
    '订阅 1 KB',
    '重新检查计量',
    '暂无流量校准记录',
  ]) {
    expect(html).toContain(label);
  }
  expect(html).toContain('/subscriptions/members/u');
});

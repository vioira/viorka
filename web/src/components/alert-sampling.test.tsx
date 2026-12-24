import { act, type ReactElement } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { SamplingCheck, SamplingRisk } from '@/api/alerts';
import { ApiError, type ApiTransport, installApiTransport } from '@/api/client';
import { SamplingAdvice, useAlertSampling } from './alert-sampling';

const risk: SamplingRisk = {
  node_id: 'node-1',
  node_name: '边缘节点',
  metric: 'disk',
  window_minutes: 1,
  interval_seconds: 60,
  suggested_minutes: 2,
};
const draft: SamplingCheck = {
  rule: {
    metric: 'disk',
    window_minutes: 1,
    nodes: [],
    categories: ['edge'],
    exclude_nodes: ['lab'],
    exclude_categories: ['maintenance'],
  },
};

it('distinguishes a tight boundary, a short window and a probe snapshot gap', () => {
  const render = (patch: Partial<SamplingRisk>) =>
    renderToStaticMarkup(<SamplingAdvice risk={{ ...risk, ...patch }} />);
  expect(render({})).toContain('节点 ID node-1');
  expect(render({})).toContain('遇到采样延迟');
  const short = render({
    rule_id: 'r',
    rule_name: '磁盘告警',
    interval_seconds: 180,
    suggested_minutes: 4,
  });
  for (const s of ['边缘节点', '磁盘告警', '规则 ID r', '180 秒', '通常只有一个', '至少 4 分钟'])
    expect(short).toContain(s);
  const probe = render({
    metric: 'probe_latency',
    interval_seconds: 119,
    snapshot_gap_seconds: 120,
    window_minutes: 2,
    suggested_minutes: 3,
  });
  expect(probe).toContain('119 秒上报一次，相邻快照可能相隔 120 秒');
  expect(probe).toContain('遇到采样延迟');
});

const transport = vi.fn<ApiTransport>();
const report = vi.fn();
vi.mock('@/hooks/use-toast-feedback', () => ({ useToastFeedback: () => ['', report] }));
let root: Root;
let uninstall: () => void;
let review: ReturnType<typeof useAlertSampling>;
function Harness() {
  review = useAlertSampling('csrf');
  return null;
}
beforeEach(async () => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  vi.stubGlobal('HTMLElement', class {});
  const doc = new EventTarget();
  vi.stubGlobal('document', doc);
  vi.stubGlobal('window', { HTMLIFrameElement: class {} });
  root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
    }) as unknown as HTMLElement,
  );
  uninstall = installApiTransport(transport);
  await act(async () => root.render(<Harness />));
});
afterEach(async () => {
  await act(async () => root.unmount());
  uninstall();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});

it('checks the exact rule scope over WS before saving and allows returning without a write', async () => {
  const save = vi.fn();
  transport
    .mockResolvedValueOnce({ items: [risk], total: 1 })
    .mockResolvedValueOnce({ items: [], total: 0 });
  await act(async () => review.check(draft, save));
  expect(transport.mock.calls[0].slice(0, 2)).toEqual([
    'checkAlertSampling',
    { body: draft, query: { pageIndex: '1', pageSize: '10' } },
  ]);
  expect(save).not.toHaveBeenCalled();
  expect(review.dialog.props.open).toBe(true);
  act(() => review.dialog.props.onOpenChange(false));
  expect(save).not.toHaveBeenCalled();
  await act(async () => review.check(draft, save));
  expect(review.dialog.props.open).toBe(false);
  expect(save).toHaveBeenCalledOnce();
});

it('keeps node timing changes pending until the user chooses to proceed', async () => {
  const save = vi.fn();
  const node = { id: 'n', collection_seconds: 60, http_report_seconds: 180, wss_report_seconds: 5 };
  transport.mockResolvedValueOnce({ items: [risk], total: 1 });
  await act(async () => review.check({ node }, save));
  expect(transport.mock.calls[0][1].body).toEqual({ node });
  expect(save).not.toHaveBeenCalled();
  const footer = review.dialog.props.children.props.footer;
  const accept = footer.props.children.find(
    (child: ReactElement<{ children: string }>) => child.props.children === '仍然保存',
  );
  act(() => accept.props.onClick());
  expect(save).toHaveBeenCalledOnce();
  expect(review.dialog.props.open).toBe(false);
});

it('does not silently approve a failed check or allow a rejected input to pass', async () => {
  const save = vi.fn();
  transport
    .mockRejectedValueOnce(new Error('offline'))
    .mockRejectedValueOnce(new ApiError('invalid', 'http', 400));
  await act(async () => review.check(draft, save));
  expect(report).toHaveBeenCalledWith(expect.stringContaining('offline'));
  expect(review.dialog.props.open).toBe(true);
  act(() => review.dialog.props.onOpenChange(false));
  await act(async () => review.check(draft, save));
  expect(review.dialog.props.open).toBe(false);
  expect(save).not.toHaveBeenCalled();
});

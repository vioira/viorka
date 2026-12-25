import { act } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { ApiError } from '@/api/client';
import type { MonitoringSnapshot } from '@/api/monitoring';
import { getNode, type NodeListItem, type NodeRecord } from '@/api/nodes';
import { NodeSnapshots } from '@/hooks/node-snapshots';
import type { Listener } from '@/hooks/realtime-context';
import { useNode } from './use-node';

let snapshots: NodeSnapshots;
let listener: Listener;
let root: Root;
let view: ReturnType<typeof useNode>;
let frames: Record<string, MonitoringSnapshot>;
const report = vi.fn();

vi.mock('@/api/nodes', () => ({ getNode: vi.fn() }));
vi.mock('@/hooks/realtime', () => ({
  useServerEvent: (callback: Listener) => {
    listener = callback;
  },
  useRealtimeConnection: () => ({ initialized: true, enabled: true, generation: 1 }),
}));
vi.mock('@/hooks/session-snapshots-context', () => ({ useNodeSnapshots: () => snapshots }));
vi.mock('@/hooks/use-live-metrics', () => ({
  useLiveMetrics: () => ({ items: frames, refresh: vi.fn() }),
}));
vi.mock('@/hooks/use-toast-feedback', () => ({ useToastFeedback: () => ['', report] }));

const received = '2026-12-04T08:00:00Z';
const empty = { received_at: received, stale: false, history: [] };
function item(id: string, cpu: number): NodeListItem {
  return {
    id,
    name: id,
    kind: 'vps',
    state: 'online',
    last_seen_at: received,
    os: 'linux',
    arch: 'arm64',
    agent_version: '1',
    metrics: { received_at: received, expires_at: '2026-12-04T08:01:30Z', cpu, memory: null },
  };
}

function View({ id }: { id: string }) {
  view = useNode(id, () => 'live');
  return null;
}
const render = (id: string) => act(async () => root.render(<View id={id} />));

function pendingRead() {
  let finish!: (value: NodeRecord) => void;
  const response = new Promise<NodeRecord>((resolve) => {
    finish = resolve;
  });
  vi.mocked(getNode).mockReturnValueOnce(response);
  return finish;
}

beforeEach(() => {
  snapshots = new NodeSnapshots();
  snapshots.saveList([item('a', 0), item('b', 82)], snapshots.version);
  frames = {};
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  const doc = Object.assign(new EventTarget(), { hidden: false });
  vi.stubGlobal('document', doc);
  vi.stubGlobal('window', Object.assign(new EventTarget(), { HTMLIFrameElement: class {} }));
  root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
    }) as unknown as HTMLElement,
  );
});

afterEach(async () => {
  await act(async () => root.unmount());
  vi.unstubAllGlobals();
  vi.mocked(getNode).mockReset();
  report.mockClear();
});

it('switches previews before the new read, preserving the latest name and rejecting late replies', async () => {
  const first = pendingRead();
  const next = pendingRead();
  await render('a');
  expect(view.initialMetrics?.cpu).toBe(0);
  expect(view.node?.monitoring).toBeUndefined();
  await render('b');
  expect(vi.mocked(getNode).mock.calls[0][1]?.aborted).toBe(true);
  await act(async () => first({ ...item('a', 0), monitoring: empty }));
  await act(async () =>
    listener({ type: 'change', change: { kind: 'node', node: { ...item('b', 82), name: 'new' } } }),
  );
  expect(view).toMatchObject({
    node: { id: 'b', name: 'new' },
    loading: true,
    initialMetrics: { cpu: 82 },
  });
  await act(async () => next({ ...item('b', 82), monitoring: empty }));
  expect(view).toMatchObject({ node: { id: 'b', name: 'new', monitoring: empty }, loading: false });
  expect(view.initialMetrics).toBeUndefined();
});

it('lets an empty live snapshot supersede the preview before the detail request finishes', async () => {
  pendingRead();
  frames.b = empty;
  await render('a');
  expect(view.initialMetrics?.cpu).toBe(0);
  frames.a = empty;
  await render('a');
  expect(view.node?.monitoring).toMatchObject(empty);
  expect(view.loading).toBe(true);
  expect(view.initialMetrics).toBeUndefined();
});

it('keeps the preview after a network failure but drops it after access is denied', async () => {
  vi.mocked(getNode)
    .mockRejectedValueOnce(new ApiError('请求失败', 'network'))
    .mockRejectedValueOnce(new ApiError('权限不足', 'http', 403));
  await render('b');
  expect(view.loading).toBe(false);
  expect(view.initialMetrics?.cpu).toBe(82);
  expect(report).toHaveBeenCalledWith('请求失败');
  await act(async () => view.refresh());
  expect(view.node).toBeNull();
  expect(view.initialMetrics).toBeUndefined();
  expect(snapshots.list()).toBeUndefined();
});

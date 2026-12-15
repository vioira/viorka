import { act, type ComponentProps } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { type ApiTransport, installApiTransport } from '@/api/client';
import type ScrollPicker from '@/components/scroll-picker';
import TaskNodeFilter from './TaskNodeFilter';

const toast = vi.fn();
const dismiss = vi.fn();
vi.mock('@/components/arc/toast-stack/toast-stack', () => ({
  useToastStack: () => ({ toast, dismiss }),
}));

// Capture the picker props while running the real list effects and WS request mapping.
let picker: ComponentProps<typeof ScrollPicker>;
vi.mock('@/components/scroll-picker', () => ({
  default: (props: typeof picker) => {
    picker = props;
    return null;
  },
}));
const transport = vi.fn<ApiTransport>();
const select = vi.fn();
let root: Root;
let uninstall: () => void;
beforeEach(() => {
  vi.useFakeTimers({ toFake: ['setTimeout', 'clearTimeout'] });
  const doc = new EventTarget();
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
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
});
afterEach(async () => {
  await act(async () => root.unmount());
  uninstall();
  vi.useRealTimers();
  vi.unstubAllGlobals();
  vi.clearAllMocks();
});
const render = (id = '') =>
  act(async () => root.render(<TaskNodeFilter hideLabel value={id} onValueChange={select} />));
const search = (query: string | null) => act(async () => picker.remoteSearch?.onChange(query));
const debounce = () =>
  act(async () => {
    await vi.advanceTimersByTimeAsync(200);
  });
const page = (start: number) => ({
  items: Array.from({ length: 20 }, (_, i) => ({ id: `n${start + i}`, name: '同名节点' })),
  total: 1000,
});

it('retains a deep link, reads a single batch on open and retries only the failed page', async () => {
  await render('n1000');
  expect(picker.placeholder).toBe('节点 n1000');
  expect(transport).not.toHaveBeenCalled();
  transport
    .mockResolvedValueOnce(page(1))
    .mockRejectedValueOnce(new Error('offline'))
    .mockResolvedValueOnce(page(21));
  await search('');
  await debounce();
  expect(transport).toHaveBeenCalledTimes(1);
  expect(transport.mock.calls[0][0]).toBe('listNodeOptions');
  expect(transport.mock.calls[0][1].query).toEqual({ pageIndex: '1', pageSize: '20' });
  expect(picker.options[1].value).toBe('n1000');
  await act(async () => picker.list.loadMore?.());
  expect(picker.list.failed).toBe(true);
  expect(picker.options.at(-1)?.value).toBe('n20');
  expect(toast).toHaveBeenCalledTimes(1);
  await act(async () => picker.list.loadMore?.());
  expect(picker.options.at(-1)?.value).toBe('n40');
  expect(transport.mock.calls.map(([, params]) => params.query.pageIndex)).toEqual(['1', '2', '2']);
  act(() => picker.onValueChange(''));
  expect(select).toHaveBeenCalledWith('');
  await search(null);
  await render();
  expect(picker.placeholder).toBe('全部节点');
  expect(transport).toHaveBeenCalledTimes(3);
});

it('searches by ID on the server, discards stale responses and retains the chosen name', async () => {
  let resolve!: (value: unknown) => void;
  const old = new Promise((done) => {
    resolve = done;
  });
  transport
    .mockReturnValueOnce(old)
    .mockResolvedValueOnce({ items: [{ id: 'n1000', name: '末尾节点' }], total: 1 });
  await render();
  await search('');
  await search('n1');
  await search(' n1000 ');
  expect(transport.mock.calls[0][2].signal?.aborted).toBe(true);
  await debounce();
  expect(transport).toHaveBeenCalledTimes(2);
  expect(transport.mock.calls[1][1].query).toEqual({ pageIndex: '1', pageSize: '20', q: 'n1000' });
  await act(async () => resolve(page(1)));
  expect(picker.options).toEqual([{ value: 'n1000', label: '末尾节点', detail: 'n1000' }]);
  act(() => picker.onValueChange('n1000'));
  await search(null);
  await render('n1000');
  expect(picker.placeholder).toBe('末尾节点');
  expect(toast).not.toHaveBeenCalled();
});

it('recovers from a malformed first page and resets a search to the first batch', async () => {
  transport
    .mockResolvedValueOnce({ items: [{}], total: 1 })
    .mockResolvedValueOnce({ items: [], total: 0 })
    .mockResolvedValueOnce(page(1));
  await render();
  await search('');
  expect(picker.list.failed).toBe(true);
  await search('missing');
  await debounce();
  expect(picker.list.failed).toBe(false);
  expect(picker.options).toEqual([]);
  await search('');
  expect(picker.options.at(-1)?.value).toBe('n20');
  expect(transport.mock.calls[2][1].query).toEqual({ pageIndex: '1', pageSize: '20' });
});

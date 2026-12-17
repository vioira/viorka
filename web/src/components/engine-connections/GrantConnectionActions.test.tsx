import { act, type MouseEvent, useRef } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import type { ButtonProps } from '@/components/arc/button/button';
import GrantConnectionActions from './GrantConnectionActions';

// Keep React's real update and cleanup order, capturing only the Arc controls.
const buttons = new Map<string, ButtonProps>();
const showDialog = vi.fn();
const copy = vi.fn();
const fallback = vi.fn(() => false);
const toast = vi.fn();
vi.mock('@/components/arc/button/button', () => ({
  Button(props: ButtonProps) {
    buttons.set(props['aria-label'] ?? '', props);
    return null;
  },
}));
vi.mock('@/components/arc/dialog/dialog', () => ({
  Dialog({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
    if (open) showDialog(onOpenChange);
    return null;
  },
  DialogContent: () => null,
}));
vi.mock('@/components/arc/toast-stack/toast-stack', () => ({
  useToastStack: () => ({ toast, dismiss: vi.fn() }),
}));

let root: Root;
const requests: { signal: AbortSignal; finish: (url: string) => void }[] = [];
function loadLink(signal: AbortSignal) {
  // Deliberately let a cancelled request resolve after its replacement.
  return new Promise<{ url: string }>((resolve) => {
    requests.push({ signal, finish: (url) => resolve({ url }) });
  });
}
function Rows({ disabled = false }) {
  const requestRef = useRef<AbortController | null>(null);
  return ['Alice', 'Bob'].map((name) => (
    <GrantConnectionActions
      key={name}
      name={name}
      loadLink={loadLink}
      requestRef={requestRef}
      disabled={disabled}
    />
  ));
}
async function press(label: string) {
  const button = buttons.get(label);
  if (!button?.onClick) throw new Error(`Missing button: ${label}`);
  const click = button.onClick;
  await act(async () => {
    click({ currentTarget: {} } as MouseEvent<HTMLButtonElement>);
  });
}

beforeEach(async () => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  vi.stubGlobal('navigator', { clipboard: { writeText: copy } });
  const doc = Object.assign(new EventTarget(), {
    activeElement: null as unknown,
    body: { appendChild: vi.fn() },
    getSelection: () => null,
    execCommand: fallback,
    createElement: () => ({
      style: {},
      setAttribute: vi.fn(),
      select: vi.fn(),
      setSelectionRange: vi.fn(),
      focus() {
        doc.activeElement = this;
      },
      remove() {
        doc.activeElement = null;
      },
    }),
  });
  vi.stubGlobal('document', doc);
  vi.stubGlobal('window', { HTMLIFrameElement: class {} });
  root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
    }) as unknown as HTMLElement,
  );
  await act(async () => root.render(<Rows />));
});
afterEach(async () => {
  await act(async () => root.unmount());
  vi.unstubAllGlobals();
  vi.resetAllMocks();
  buttons.clear();
  requests.length = 0;
});

it('keeps the active button focusable and ignores a late copy from another row', async () => {
  copy.mockResolvedValueOnce(undefined);
  await press('复制 Alice 的连接链接');
  expect(buttons.get('复制 Alice 的连接链接')).toMatchObject({ loading: true, disabled: false });
  expect(buttons.get('查看 Alice 的连接二维码')?.disabled).toBe(true);
  await press('复制 Bob 的连接链接');
  expect(requests[0].signal.aborted).toBe(true);
  expect(buttons.get('复制 Alice 的连接链接')?.loading).toBe(false);
  await act(async () => requests[1].finish('vless://bob'));
  await act(async () => requests[0].finish('vless://alice'));
  expect(copy.mock.calls).toEqual([['vless://bob']]);
  expect(toast).toHaveBeenCalledOnce();
  expect(JSON.stringify(toast.mock.calls)).not.toContain('vless://');
  expect(showDialog).not.toHaveBeenCalled();
  expect(buttons.get('复制 Alice 的连接链接')?.loading).toBe(false);
});

it('skips the clipboard fallback if the permission prompt outlasts the selected row', async () => {
  let deny!: (error: Error) => void;
  const permission = new Promise<void>((_, reject) => {
    deny = reject;
  });
  copy.mockReturnValueOnce(permission).mockResolvedValueOnce(undefined);
  await press('复制 Alice 的连接链接');
  await act(async () => requests[0].finish('vless://alice'));
  await press('复制 Bob 的连接链接');
  await act(async () => requests[1].finish('vless://bob'));
  await act(async () => deny(new Error('denied')));
  expect(copy.mock.calls).toEqual([['vless://alice'], ['vless://bob']]);
  expect(fallback).not.toHaveBeenCalled();
  expect(toast).toHaveBeenCalledOnce();
  expect(showDialog).not.toHaveBeenCalled();
});

it('opens only the latest QR dialog, even when switching back to the first row', async () => {
  await press('查看 Alice 的连接二维码');
  await press('查看 Bob 的连接二维码');
  await press('查看 Alice 的连接二维码');
  expect(requests).toHaveLength(3);
  await act(async () => requests[0].finish('vless://alice'));
  await act(async () => requests[1].finish('vless://bob'));
  expect(showDialog).not.toHaveBeenCalled();
  expect(buttons.get('查看 Alice 的连接二维码')?.loading).toBe(true);
  await act(async () => requests[2].finish('vless://alice'));
  expect(showDialog).toHaveBeenCalledOnce();
  expect(copy).not.toHaveBeenCalled();
});

it('cancels pending reads when actions become unavailable', async () => {
  await press('复制 Alice 的连接链接');
  await act(async () => root.render(<Rows disabled />));
  expect(requests[0].signal.aborted).toBe(true);
  await act(async () => requests[0].finish('vless://alice'));
  expect(copy).not.toHaveBeenCalled();
  expect(toast).not.toHaveBeenCalled();
});

it('offers manual copy without fetching the link again when the clipboard is unavailable', async () => {
  copy.mockRejectedValueOnce(new Error('denied'));
  await press('复制 Alice 的连接链接');
  await act(async () => requests[0].finish('vless://alice'));
  expect(fallback).toHaveBeenCalledWith('copy');
  expect(toast).toHaveBeenCalledWith(expect.objectContaining({ type: 'error' }));
  expect(showDialog).toHaveBeenCalledOnce();
  await act(async () => showDialog.mock.calls[0][0](false));
  expect(requests[0].signal.aborted).toBe(true);
  expect(requests).toHaveLength(1);
});

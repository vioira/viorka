import { act, type MouseEvent, useState } from 'react';
import { createRoot, type Root } from 'react-dom/client';
import { afterEach, beforeEach, expect, it, vi } from 'vitest';
import { getLoginSiteKey } from '@/api/auth';
import type { ButtonProps } from '@/components/arc/button/button';
import TurnstileChallenge from './TurnstileChallenge';

const report = vi.fn();
const button = vi.fn<(props: ButtonProps) => null>(() => null);
vi.mock('@/api/auth', () => ({ getLoginSiteKey: vi.fn(async () => 'login-key') }));
vi.mock('@/hooks/use-theme', () => ({ useTheme: () => ({ dark: false }) }));
vi.mock('@/hooks/use-toast-feedback', () => ({ useToastFeedback: () => ['', report] }));
vi.mock('@/components/initial-skeleton', () => ({ default: () => null }));
vi.mock('@/components/arc/button/button', () => ({
  Button: (props: ButtonProps) => button(props),
}));

const render = vi.fn<NonNullable<Window['turnstile']>['render']>();
const remove = vi.fn();
const detach = vi.fn();
const ready = vi.fn();
const status = vi.fn();
let root: Root;

const initialLogin = { siteKey: 'initial', error: null };
function LoginChallenge() {
  const [attempt, setAttempt] = useState(0);
  return (
    <TurnstileChallenge
      initialLogin={initialLogin}
      attempt={attempt}
      size="flexible"
      onReady={ready}
      onRetry={() => setAttempt((value) => value + 1)}
      onStatusChange={status}
    />
  );
}

beforeEach(() => {
  vi.stubGlobal('IS_REACT_ACT_ENVIRONMENT', true);
  vi.stubGlobal('window', { HTMLIFrameElement: class {}, turnstile: { render, remove } });
  const doc = Object.assign(new EventTarget(), {
    createElement: () => ({
      setAttribute() {},
      removeAttribute() {},
      appendChild() {},
      insertBefore() {},
      removeChild: detach,
    }),
  });
  vi.stubGlobal('document', doc);
  root = createRoot(
    Object.assign(new EventTarget(), {
      nodeType: 1,
      tagName: 'DIV',
      ownerDocument: doc,
      appendChild() {},
      insertBefore() {},
      removeChild: detach,
    }) as unknown as HTMLElement,
  );
  render.mockReturnValueOnce('first').mockReturnValue('second');
});

afterEach(() => {
  act(() => root.unmount());
  vi.unstubAllGlobals();
  vi.resetAllMocks();
});

async function retry() {
  const props = button.mock.lastCall?.[0];
  expect(props?.type).toBe('button');
  await act(async () => props?.onClick?.({} as MouseEvent<HTMLButtonElement>));
}

it.each(['expired-callback', 'timeout-callback', 'error-callback'] as const)(
  '%s 移除旧验证，重试前后都忽略旧回调',
  async (failure) => {
    await act(async () => root.render(<LoginChallenge />));
    expect(getLoginSiteKey).not.toHaveBeenCalled();
    const [container, first] = render.mock.calls[0];
    expect(first).toMatchObject({
      action: 'login',
      sitekey: 'initial',
      size: 'flexible',
      'refresh-expired': 'never',
      'refresh-timeout': 'never',
    });
    if (failure === 'expired-callback') act(() => first.callback('original'));
    act(() => {
      first[failure]();
      first.callback('stale');
      first['error-callback']();
    });
    expect(status).toHaveBeenLastCalledWith('failed');
    expect(ready).toHaveBeenLastCalledWith(null);
    expect(report.mock.calls.filter(([message]) => message)).toHaveLength(1);
    expect(detach).toHaveBeenCalledWith(container);
    expect(remove).toHaveBeenCalledExactlyOnceWith('first');
    expect(render).toHaveBeenCalledOnce();

    await retry();
    expect(report).toHaveBeenLastCalledWith('');
    expect(getLoginSiteKey).toHaveBeenCalledOnce();
    expect(render).toHaveBeenCalledTimes(2);
    const [nextContainer, second] = render.mock.calls[1];
    expect(nextContainer).not.toBe(container);
    expect(second.sitekey).toBe('login-key');
    act(() => first.callback('stale'));
    expect(ready).toHaveBeenLastCalledWith(null);
    act(() => second.callback('fresh'));
    act(() => first['expired-callback']());
    expect(ready).toHaveBeenLastCalledWith('fresh');
    expect(status).toHaveBeenLastCalledWith('verified');
    expect(remove).toHaveBeenCalledOnce();
  },
);

it('空令牌不能放行，重试后仅在服务端明确关闭验证时跳过', async () => {
  await act(async () => root.render(<LoginChallenge />));
  act(() => render.mock.calls[0][1].callback(''));
  expect(ready).toHaveBeenLastCalledWith(null);
  expect(report).toHaveBeenLastCalledWith('人机验证失败，请重新验证。');
  vi.mocked(getLoginSiteKey).mockResolvedValueOnce('');
  await retry();
  expect(ready).toHaveBeenLastCalledWith('');
  expect(render).toHaveBeenCalledOnce();
});

it('首次访问验证同步失败时仍清理组件，重试交给访问页重新读取配置', async () => {
  const reload = vi.fn();
  render.mockReset().mockImplementationOnce((_, options) => {
    options['error-callback']();
    return 'access';
  });
  await act(async () =>
    root.render(
      <TurnstileChallenge
        accessSiteKey="access-key"
        onReady={ready}
        onRetry={reload}
        onStatusChange={status}
      />,
    ),
  );
  expect(status).toHaveBeenLastCalledWith('failed');
  expect(remove).toHaveBeenCalledExactlyOnceWith('access');
  await retry();
  expect(reload).toHaveBeenCalledOnce();
  expect(getLoginSiteKey).not.toHaveBeenCalled();
  expect(render).toHaveBeenCalledOnce();
});

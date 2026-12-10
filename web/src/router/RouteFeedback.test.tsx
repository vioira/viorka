import { renderToStaticMarkup } from 'react-dom/server';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { ApiError } from '@/api/client';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { RouteError, RoutePending } from './RouteFeedback';

const mockUseRouteError = vi.fn();
const mockUseRevalidator = vi.fn();

vi.mock('react-router', () => ({
  useRouteError: () => mockUseRouteError(),
  useRevalidator: () => mockUseRevalidator(),
}));

function renderMarkup(node: React.ReactElement) {
  return renderToStaticMarkup(<ToastStackProvider>{node}</ToastStackProvider>);
}

beforeEach(() => {
  mockUseRouteError.mockReset();
  mockUseRevalidator.mockReset();
  mockUseRevalidator.mockReturnValue({ state: 'idle', revalidate: vi.fn() });
});

describe('RouteFeedback', () => {
  it('renders RoutePending with inline mark, active telemetry rail, and accessible status', () => {
    const html = renderMarkup(<RoutePending />);
    expect(html).toContain('页面加载中');
    expect(html).toContain('正在加载当前页面…');
    expect(html).toContain('初始化中');
    expect(html).toContain('aria-busy="true"');
    expect(html).toContain('role="status"');
    expect(html).toContain('<svg');
    expect(html).not.toContain('<img');
  });

  it('renders fatal RouteError with reload action and danger state', () => {
    mockUseRouteError.mockReturnValue(new Error('chunk failed'));
    const html = renderMarkup(<RouteError />);
    expect(html).toContain('页面加载失败');
    expect(html).toContain('请重新加载当前页面。');
    expect(html).toContain('加载失败');
    expect(html).toContain('重新加载页面');
    expect(html).toContain('aria-busy="false"');
  });

  it('renders ApiError session failure in idle and revalidating states', () => {
    mockUseRouteError.mockReturnValue(new ApiError('会话不可用', 'http', 503));

    const idleHtml = renderMarkup(<RouteError />);
    expect(idleHtml).toContain('登录状态');
    expect(idleHtml).toContain('连接中断');
    expect(idleHtml).toContain('暂时无法确认当前会话，请重试。');
    expect(idleHtml).toContain('重新连接');
    expect(idleHtml).toContain('aria-busy="false"');

    mockUseRevalidator.mockReturnValue({ state: 'loading', revalidate: vi.fn() });
    const loadingHtml = renderMarkup(<RouteError />);
    expect(loadingHtml).toContain('校验会话');
    expect(loadingHtml).toContain('正在检查当前会话…');
    expect(loadingHtml).toContain('aria-busy="true"');
  });
});

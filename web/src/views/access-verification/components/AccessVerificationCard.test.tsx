import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { TooltipProvider } from '@/components/arc/tooltip/tooltip';
import AccessVerificationCard, { GateFallback } from './AccessVerificationCard';

function renderMarkup(node: React.ReactElement) {
  return renderToStaticMarkup(<TooltipProvider>{node}</TooltipProvider>);
}

describe('AccessVerificationCard', () => {
  it('renders checking phase with brand header, appearance switch, and active rail', () => {
    const html = renderMarkup(<AccessVerificationCard phase="checking" onRetry={vi.fn()} />);
    expect(html).toContain('Viorka');
    expect(html).toContain('访问验证');
    expect(html).toContain('检查状态');
    expect(html).toContain('正在检查访问状态');
    expect(html).toContain('切换主题色');
    expect(html).toContain('aria-busy="true"');
    expect(html).toContain('小时内同浏览器有效');
    expect(html).toContain('需允许站点 Cookie');
    expect(html).not.toContain('<img');
  });

  it('renders ready and loading-challenge phases with embedded challenge slot', () => {
    const loadingHtml = renderMarkup(
      <AccessVerificationCard
        phase="loading-challenge"
        onRetry={vi.fn()}
        challenge={<div data-testid="turnstile-slot">widget</div>}
      />,
    );
    expect(loadingHtml).toContain('加载验证');
    expect(loadingHtml).toContain('aria-busy="true"');
    expect(loadingHtml).toContain('data-testid="turnstile-slot"');

    const readyHtml = renderMarkup(
      <AccessVerificationCard
        phase="ready"
        onRetry={vi.fn()}
        challenge={<div data-testid="turnstile-slot">widget</div>}
      />,
    );
    expect(readyHtml).toContain('待验证');
    expect(readyHtml).toContain('aria-busy="false"');
    expect(readyHtml).toContain('完成下方 Cloudflare Turnstile 人机验证后即可继续访问页面。');
    expect(readyHtml).toContain('data-testid="turnstile-slot"');
  });

  it('renders verifying phase with credential check status', () => {
    const html = renderMarkup(<AccessVerificationCard phase="verifying" onRetry={vi.fn()} />);
    expect(html).toContain('正在验证');
    expect(html).toContain('正在核验访问凭证…');
    expect(html).toContain('aria-busy="true"');
  });

  it('renders challenge-failed and error phases with recovery guidance', () => {
    const interruptedHtml = renderMarkup(
      <AccessVerificationCard
        phase="challenge-failed"
        onRetry={vi.fn()}
        challenge={<button type="button">重新加载验证</button>}
      />,
    );
    expect(interruptedHtml).toContain('验证中断');
    expect(interruptedHtml).toContain('aria-busy="false"');
    expect(interruptedHtml).toContain('人机验证未完成或已失效，请重新加载验证后再试。');

    const errorHtml = renderMarkup(<AccessVerificationCard phase="error" onRetry={vi.fn()} />);
    expect(errorHtml).toContain('验证失败');
    expect(errorHtml).toContain('aria-busy="false"');
    expect(errorHtml).toContain('重新加载验证');
  });

  it('renders GateFallback inside a centered viewport shell', () => {
    const html = renderMarkup(<GateFallback label="正在打开页面" />);
    expect(html).toContain('正在打开页面');
    expect(html).toContain('min-h-svh');
  });
});

import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';
import { AnimatedCounter } from './arc/animated-counter/animated-counter';
import { FilterSearch, MobileFilters } from './mobile-filters';
import { ObservationControls } from './observation-controls';
import { UsagePercent } from './usage/UsageBar';

vi.mock('@/hooks/use-mobile-viewport', () => ({ useMobileViewport: vi.fn() }));

describe('responsive controls', () => {
  it('keeps mobile readings static by default, with zero and missing samples distinct', () => {
    vi.mocked(useMobileViewport).mockReturnValue(true);
    for (const [value, expected] of [
      [0, '0.0%'],
      [0.75, '0.8%'],
      [100, '100.0%'],
      [undefined, '未知'],
    ] as const) {
      const html = renderToStaticMarkup(<UsagePercent value={value} />);
      expect(html.replace(/<[^>]*>/g, '')).toBe(expected);
    }
  });

  it('arms the same counter on mobile and desktop for a new node overview', () => {
    for (const mobile of [true, false]) {
      vi.mocked(useMobileViewport).mockReturnValue(mobile);
      const viewMargin = mobile ? '0px 0px -100px' : undefined;
      const html = renderToStaticMarkup(
        <UsagePercent value={27.8} animateOnView viewMargin={viewMargin} />,
      );
      expect(html).toContain('>27.8%<');
      expect(html).toBe(
        renderToStaticMarkup(
          <AnimatedCounter
            value={27.8}
            decimals={1}
            suffix="%"
            animateOnView
            viewMargin={viewMargin}
          />,
        ),
      );
      expect(renderToStaticMarkup(<UsagePercent animateOnView />)).toBe('未知');
    }
  });

  it('keeps the full search scope accessible when the mobile hint is shortened', () => {
    for (const mobile of [true, false]) {
      vi.mocked(useMobileViewport).mockReturnValue(mobile);
      const html = renderToStaticMarkup(
        <FilterSearch
          label="搜索证书"
          placeholder="名称、覆盖域名、签发者或子目录"
          compactPlaceholder="名称或域名"
          value="test"
          onValueChange={() => {}}
        />,
      );
      expect(html).toContain('>搜索证书</label>');
      expect(html).toContain('value="test"');
      expect(html).toContain(
        mobile ? 'placeholder="名称或域名"' : 'placeholder="名称、覆盖域名、签发者或子目录"',
      );
      if (mobile) expect(html).toContain('aria-description="名称、覆盖域名、签发者或子目录"');
    }
  });

  function filters(mobile: boolean, count: number) {
    vi.mocked(useMobileViewport).mockReturnValue(mobile);
    return renderToStaticMarkup(
      <MobileFilters title="筛选任务" count={count} onReset={() => {}}>
        {(inDrawer) => <input aria-label={inDrawer ? '抽屉内筛选' : '行内筛选'} />}
      </MobileFilters>,
    );
  }

  it('keeps the active count on the closed drawer trigger without mounting hidden form fields', () => {
    const html = filters(true, 2);
    expect(html).toContain('aria-label="筛选任务，已选 2 项"');
    expect(html).toContain('aria-haspopup="dialog"');
    expect(html).not.toContain('<input');
    expect(filters(true, 0)).toContain('aria-label="筛选任务"');
  });

  it('renders only one inline set of filters on a wide screen', () => {
    const html = filters(false, 2);
    expect(html.match(/<input/g)).toHaveLength(1);
    expect(html).toContain('行内筛选');
    expect(html).not.toContain('筛选任务');
  });

  function observation(mobile: boolean, range: string) {
    vi.mocked(useMobileViewport).mockReturnValue(mobile);
    return renderToStaticMarkup(
      <ObservationControls
        range={range}
        options={[
          { value: 'live', label: '实时' },
          { value: '7d', label: '7 天' },
        ]}
        focus="network"
        onRangeChange={() => {}}
        onFocusChange={() => {}}
        onRefresh={() => {}}
        windowText={range === 'live' ? '最近 10 分钟' : '本周采样'}
      />,
    );
  }

  it('preserves the selected period and metric group when the range becomes a select', () => {
    const phone = observation(true, '7d');
    const wide = observation(false, '7d');
    expect(phone.match(/role="combobox"/g)).toHaveLength(1);
    expect(phone).toContain('>观测时间范围</label>');
    expect(phone).toContain('>7 天</span>');
    expect(phone).not.toContain('aria-label="观测时间范围"');
    expect(wide).toContain('aria-label="观测时间范围"');
    expect(wide).not.toContain('role="combobox"');
    for (const html of [phone, wide]) {
      expect(html).toMatch(/<button [^>]*data-value="network"[^>]*aria-pressed="true"/);
      expect(html).toContain('本周采样');
      expect(html).toContain('aria-label="刷新历史"');
    }
  });

  it('keeps the live sampling window without a history refresh action', () => {
    for (const mobile of [false, true]) {
      const html = observation(mobile, 'live');
      expect(html).toContain('最近 10 分钟');
      expect(html).not.toContain('刷新历史');
    }
  });
});

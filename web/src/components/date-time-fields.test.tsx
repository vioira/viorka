import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { TimeField } from './date-time-fields';
import QuotaFields, { quotaDraft } from './member-quota-fields';

describe('Arc date and time fields', () => {
  afterEach(() => vi.unstubAllEnvs());

  function quota(expires: string) {
    return renderToStaticMarkup(
      <QuotaFields label="订阅额度" draft={{ ...quotaDraft(), expires }} onChange={vi.fn()} />,
    );
  }

  it.each(['America/Los_Angeles', 'Asia/Shanghai'])(
    'shows the same inclusive expiry date in %s',
    (timezone) => {
      vi.stubEnv('TZ', timezone);
      const html = quota('2032-02-29');
      expect(html).toContain('到期日（含当天）');
      expect(html).toContain('2032年2月29日');
      expect(html).toContain('aria-haspopup="dialog"');
      expect(html).not.toContain('type="date"');
    },
  );

  it('shows no expiry until a day is selected', () => {
    expect(quota('')).toContain('永不过期');
  });

  it('keeps exact minutes, disabled state and the distinction between empty and midnight', () => {
    const field = (value: string) =>
      renderToStaticMarkup(
        <TimeField label="重置时间" value={value} disabled onChange={vi.fn()} />,
      );
    expect(field('')).toContain('请选择时间');
    expect(field('00:00')).toContain('00:00');
    const late = field('23:57');
    expect(late).toContain('23:57');
    expect(late).toMatch(/<button[^>]*disabled=""/);
    expect(late).not.toContain('type="time"');
  });
});

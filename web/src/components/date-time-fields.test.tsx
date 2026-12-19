import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { TimeField, TimeZoneField } from './date-time-fields';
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

describe('TimeZoneField', () => {
  function field(value: string, disabled = false, description?: string) {
    return renderToStaticMarkup(
      <TimeZoneField
        label="计划时区"
        value={value}
        disabled={disabled}
        description={description}
        onChange={vi.fn()}
      />,
    );
  }

  it.each(['UTC', 'Asia/Shanghai', 'Asia/Hong_Kong', 'Europe/Berlin', 'America/New_York'])(
    'shows %s directly in the dropdown',
    (value) => {
      const html = field(value);
      expect(html).toContain('role="combobox"');
      expect(html).toContain(value);
      expect(html).not.toContain('自定义 IANA 时区');
    },
  );

  it('keeps custom names editable and disables both controls in read-only forms', () => {
    const value = 'America/Argentina/Buenos_Aires';
    const html = field(value, false, '每日扫描与停机补跑均按此时区计算。');
    expect(html).toContain('自定义时区');
    expect(html).toContain('自定义 IANA 时区');
    expect(html).toContain(`value="${value}"`);
    const hintId = html.match(/<button[^>]*aria-describedby="([^"]+)"/)?.[1];
    expect(html).toContain(`<span id="${hintId}"`);
    expect(html.match(/<input[^>]*>/)?.[0]).toContain(`aria-describedby="${hintId}"`);
    const readOnly = field(value, true);
    expect(readOnly).toMatch(/<button[^>]*disabled=""/);
    expect(readOnly).toMatch(/<input[^>]*disabled=""/);
  });

  it('does not present a default or a custom draft before settings load', () => {
    const html = field('', true);
    expect(html).toContain('请选择时区');
    expect(html).not.toContain('UTC');
    expect(html).not.toContain('自定义 IANA 时区');
  });
});

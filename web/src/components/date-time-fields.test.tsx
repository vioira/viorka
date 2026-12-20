import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Calendar } from './arc/calendar/calendar';
import { DateField, TimeField, TimeZoneField } from './date-time-fields';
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

  it.each(['America/Los_Angeles', 'Asia/Shanghai'])(
    'keeps the calendar year and month without adding a day in %s',
    (timezone) => {
      vi.stubEnv('TZ', timezone);
      const month = renderToStaticMarkup(
        <DateField
          label="查询月份"
          precision="month"
          hideLabel
          clearable={false}
          value="2026-01"
          onChange={vi.fn()}
        />,
      );
      expect(month).toContain('查询月份');
      expect(month).toContain('>2026年1月<');
      expect(month).toContain('aria-haspopup="dialog"');
      expect(month).not.toContain('type="month"');
      const year = renderToStaticMarkup(
        <DateField label="年份" precision="year" value="2026" onChange={vi.fn()} />,
      );
      expect(year).toContain('>2026年<');
    },
  );

  it('offers both jumps in a day calendar and keeps the leap day selected', () => {
    const html = renderToStaticMarkup(<Calendar locale="zh-CN" value={new Date(2024, 1, 29)} />);
    expect(html).toContain('aria-label="选择年份，2024年"');
    expect(html).toContain('aria-label="选择月份，2月"');
    expect(html).toMatch(/data-date="2024-02-29"[^>]*aria-selected="true"[^>]*tabindex="0"/);
  });

  it('limits days to the inclusive query window and marks today in the node calendar', () => {
    const html = renderToStaticMarkup(
      <Calendar
        locale="zh-CN"
        minDate={new Date(2025, 11, 29, 12)}
        maxDate={new Date(2026, 0, 4, 12)}
        today={new Date(2026, 0, 4, 12)}
        value={new Date(2026, 0, 2, 12)}
      />,
    );
    const cells = html.match(/<button[^>]*data-date="[^"]+"[^>]*>/g) ?? [];
    const enabled = cells.filter((cell) => !cell.includes('disabled=""'));
    expect(enabled).toHaveLength(7);
    expect(enabled[0]).toContain('data-date="2025-12-29"');
    expect(enabled[4]).toContain('aria-selected="true"');
    expect(enabled[6]).toContain('data-date="2026-01-04"');
    expect(enabled[6]).toContain('aria-current="date"');
  });

  it('allows partially visible months across a year boundary and limits paging', () => {
    const render = (precision: 'month' | 'year', date: Date) =>
      renderToStaticMarkup(
        <Calendar
          locale="zh-CN"
          precision={precision}
          minDate={new Date(2025, 11, 28)}
          maxDate={new Date(2026, 0, 3)}
          value={date}
        />,
      );
    const december = render('month', new Date(2025, 11, 1));
    expect(december.match(/role="gridcell"/g)).toHaveLength(12);
    expect(december.match(/disabled=""/g)).toHaveLength(11);
    expect(december).toMatch(/aria-label="上一年" aria-disabled="true"/);
    expect(december).toMatch(/disabled=""[^>]*>11月</);
    expect(december).toMatch(/aria-selected="true" tabindex="0"[^>]*>12月</);
    const january = render('month', new Date(2026, 0, 1));
    expect(january.match(/disabled=""/g)).toHaveLength(11);
    expect(january).toMatch(/aria-label="下一年" aria-disabled="true"/);
    expect(january).toMatch(/aria-selected="true" tabindex="0"[^>]*>1月</);
    expect(january).toMatch(/disabled=""[^>]*>2月</);
    const years = render('year', new Date(2026, 0, 1));
    expect(years.match(/disabled=""/g)).toHaveLength(10);
    expect(years).toMatch(/disabled=""[^>]*>2024</);
    expect(years).toMatch(/aria-selected="true" tabindex="0"[^>]*>2026</);
    expect(years).toMatch(/disabled=""[^>]*>2027</);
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

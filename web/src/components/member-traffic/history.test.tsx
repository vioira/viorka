import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import type { MemberTraffic, MemberTrafficItem } from '@/api/member-traffic';
import { formatBytes } from '@/utils/byte-units';
import {
  changeTimezone,
  periodLabel,
  shiftDay,
  type TrafficView,
  trafficPlot,
  trafficQuery,
} from './history';
import { PeriodDetails } from './TrafficChart';

const daily: TrafficView = { kind: 'relay', tz: 'UTC', range: 'month', month: '2026-11' };
const zero: MemberTrafficItem = {
  start: '2026-11-30T00:00:00Z',
  end: '2026-12-01T00:00:00Z',
  current: false,
  has_gap: false,
  has_estimate: false,
  observed_hours: 24,
  elapsed_hours: 24,
  total_bytes: '0',
  upload_bytes: '0',
  download_bytes: '0',
  undirected_bytes: '0',
  estimated_bytes: '0',
  delayed_bytes: '0',
};
const missing: MemberTrafficItem = {
  ...zero,
  start: '2026-11-29T00:00:00Z',
  end: zero.start,
  has_gap: true,
  observed_hours: 0,
  total_bytes: null,
  upload_bytes: null,
  download_bytes: null,
  undirected_bytes: null,
  estimated_bytes: null,
  delayed_bytes: null,
};
const large: MemberTrafficItem = {
  ...zero,
  start: '2026-11-28T00:00:00Z',
  end: missing.start,
  total_bytes: '18446744073709551615',
  upload_bytes: '10',
  download_bytes: '9223372036854775807',
  undirected_bytes: '9223372036854775798',
  estimated_bytes: '30',
  delayed_bytes: '40',
  has_gap: true,
  has_estimate: true,
};
const history: MemberTraffic = {
  ...large,
  ...daily,
  granularity: 'day',
  end: zero.end,
  server_time: '2026-12-05T16:01:00Z',
  available_from: '2026-09-30T20:00:00Z',
  available_kinds: ['subscription', 'relay'],
  items: [large, missing, zero],
};

it('进入小时视图只提交自然日，返回时保留原月份', () => {
  const hourly = { ...daily, hourDate: '2026-11-30' };
  expect(trafficQuery(hourly)).toEqual({
    kind: 'relay',
    tz: 'UTC',
    granularity: 'hour',
    date: '2026-11-30',
  });
  expect(trafficQuery({ ...hourly, hourDate: undefined })).toEqual({
    ...daily,
    granularity: 'day',
  });
  expect(shiftDay('2026-11-30', 1)).toBe('2026-12-01');
  expect(shiftDay('2028-03-01', -1)).toBe('2028-02-29');
});

it('切换时区使用服务器的日历边界，保留范围内的日期', () => {
  const view = { ...daily, month: '2026-09', hourDate: '2026-09-30' };
  expect(changeTimezone(view, 'Asia/Shanghai', history)).toMatchObject({
    month: '2026-10',
    hourDate: '2026-10-01',
  });
  expect(
    changeTimezone({ ...view, hourDate: '2026-11-30' }, 'Asia/Shanghai', history).hourDate,
  ).toBe('2026-11-30');
  expect(
    changeTimezone({ ...daily, tz: 'Asia/Shanghai', hourDate: '2026-12-06' }, 'UTC', history)
      .hourDate,
  ).toBe('2026-12-05');
});

it('图表坐标按比例缩放，提示保留大整数，缺报与零值分开', () => {
  const { points, formatTick } = trafficPlot(history);
  expect(points[0].values.total).toBeLessThan(Number.MAX_SAFE_INTEGER);
  expect(points[0].valueLabels?.total).toBe(formatBytes(large.total_bytes));
  expect(formatTick(Number(points[0].values.total))).toBe(formatBytes(large.total_bytes));
  expect(points[1].values.total).toBeNull();
  expect(points[1].valueLabels?.total).toBe('无记录');
  expect(points[2].values.total).toBe(0);
  expect(points[2].valueLabels?.total).toBe('0 B');
  expect(points[0].label).toContain('含补记');
  expect(periodLabel({ ...zero, current: true }, true)).toContain('统计中');
});

it('无读数不展示假零值，只有合计时收起方向拆分', () => {
  const empty = renderToStaticMarkup(<PeriodDetails item={missing} hourly />);
  expect(empty).toContain('无记录');
  expect(empty).not.toContain('0 B');
  const realZero = renderToStaticMarkup(<PeriodDetails item={zero} hourly />);
  expect(realZero).toContain('0 B');
  expect(realZero).not.toContain('已知上传');
  const total = renderToStaticMarkup(
    <PeriodDetails item={{ ...zero, total_bytes: '80', undirected_bytes: '80' }} hourly />,
  );
  expect(total).toContain('80 B');
  expect(total).not.toContain('已知下载');
  expect(total).not.toContain('未区分方向');
});

it('混合方向、部分记录、补记与跨小时舍入为零的估算分别标明', () => {
  const html = renderToStaticMarkup(
    <PeriodDetails item={{ ...large, estimated_bytes: '0' }} hourly={false} />,
  );
  for (const label of [
    '已知上传',
    '已知下载',
    '未区分方向',
    '部分记录',
    '跨小时估算 0 B',
    '含补记 40 B',
    '18446744073709551615 B',
  ]) {
    expect(html).toContain(label);
  }
});

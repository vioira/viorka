import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { DailyTrafficHistory } from '@/api/daily-traffic';
import type { DailyTrafficRecord } from '@/api/telemetry';
import { qualityNotes, shiftMonth, trafficDays, trafficPoints } from './days';
import { TrafficChart } from './TrafficHistory';

const now = Date.parse('2026-03-09T04:02:00Z');
const dst: DailyTrafficRecord = {
  day_start: '2026-03-08T05:00:00Z',
  day_end: '2026-03-09T04:00:00Z',
  sampled_at: '2026-03-09T04:00:00Z',
  rx_bytes: '9007199254740993',
  tx_bytes: '7',
  quality: 0,
};
const today: DailyTrafficRecord = {
  day_start: '2026-03-09T04:00:00Z',
  day_end: '2026-03-10T04:00:00Z',
  sampled_at: '2026-03-09T04:01:00Z',
  rx_bytes: '0',
  tx_bytes: '0',
  quality: 0,
};
const history: DailyTrafficHistory = {
  calendar: {
    earliest: '2026-03-03',
    start: '2026-03-03',
    end: '2026-03-09',
    today: '2026-03-09',
    timezone: 'America/New_York',
    billing_mode: 'outbound',
  },
  items: [dst, today],
};

describe('每日流量账本', () => {
  it('保留真实零和缺报的区别，以整数汇总超过浮点精度的字节', () => {
    const result = trafficDays(history, undefined, now);
    expect(result).toMatchObject({
      known: 2,
      flagged: 0,
      rx: 9007199254740993n,
      tx: 7n,
      total: 9007199254741000n,
    });
    expect(result.days).toHaveLength(7);
    const points = trafficPoints(result.days);
    expect(points[4]).toMatchObject({ key: '2026-03-07', values: { rx: null, tx: null } });
    expect(points[5].key).toBe('2026-03-08');
    expect(points[6]).toMatchObject({ key: '2026-03-09', values: { rx: 0, tx: 0 } });
    const empty = trafficDays({ ...history, items: [] }, null, now);
    expect(empty).toMatchObject({ known: 0, rx: null, tx: null, total: null });
  });
  it('更新当前区间并拒绝旧快照，不重复加总，也不把今天塞进历史月份', () => {
    const live = { ...today, rx_bytes: '20', tx_bytes: '5', sampled_at: '2026-03-09T04:02:00Z' };
    const result = trafficDays(history, live, now);
    expect(result.days[6]).toMatchObject({ rx: 20n, tx: 5n, total: 25n, records: [live] });
    expect(trafficDays({ ...history, items: [live] }, today, now).total).toBe(25n);
    expect(trafficDays({ ...history, items: [] }, live, now).total).toBe(25n);
    expect(
      trafficDays(
        { ...history, calendar: { ...history.calendar, end: '2026-03-08' }, items: [] },
        live,
        now,
      ).total,
    ).toBeNull();
  });
  it('实时数据异常、区间变更或与入库记录重叠时保留原记录', () => {
    const live = { ...today, sampled_at: '2026-03-09T04:02:00Z', rx_bytes: '42' };
    for (const candidate of [
      { ...live, day_start: 'invalid' },
      { ...live, tx_bytes: '-1' },
      { ...live, day_end: '2026-03-09T10:00:00Z' },
      { ...live, day_start: '2026-03-09T04:01:00Z' },
    ]) {
      expect(trafficDays(history, candidate, now).days[6]).toMatchObject({
        records: [today],
        total: 0n,
      });
    }
  });
  it('按当前节点时区内的区间起点完整归日，保留不同统计边界', () => {
    const first = {
      ...dst,
      day_end: '2026-03-08T13:00:00Z',
      sampled_at: '2026-03-08T13:00:00Z',
      rx_bytes: '3',
      quality: 2,
    };
    const second = { ...dst, day_start: first.day_end, rx_bytes: '5', quality: 4 };
    const day = trafficDays({ ...history, items: [first, second] }, null, now).days[5];
    expect(day).toMatchObject({ rx: 8n, tx: 14n, records: [first, second] });
    expect(day.notes).toEqual([...qualityNotes(6), '按起始日期合并 2 段记录']);
    expect(shiftMonth('2026-01', -1)).toBe('2025-12');
    expect(shiftMonth('2024-02', 1)).toBe('2024-03');
  });
  it('合并质量标记，区分未结束采样和当前过期', () => {
    expect(qualityNotes(15)).toEqual([
      '采样不完整',
      '跨日边界按时间估算',
      '统计网卡已变化',
      '历史补报存在缺口',
    ]);
    const records = [{ ...dst, sampled_at: dst.day_start }, today];
    const result = trafficDays({ ...history, items: records }, null, now + 300_000);
    expect(result.days[5].notes).toEqual(['未采样至日末']);
    expect(result.days[6].notes).toEqual(['采样已过期']);
    expect(result.flagged).toBe(2);
  });
  it('明细区分双向合计与当前计费方式试算，使用节点时间', () => {
    const live = { ...today, rx_bytes: '100', tx_bytes: '5', sampled_at: '2026-03-09T04:02:00Z' };
    const html = renderToStaticMarkup(<TrafficChart history={history} live={live} now={now} />);
    expect(html).toContain('当前仅上行计费试算');
    expect(html).toContain('105 B');
    expect(html).toContain('5 B');
    expect(html).toContain('2026-03-09 00:02:00');
    expect(html).toContain('缺报 5 天');
  });

  it('单日明细默认选中查询末日，单日窗口仍可打开日历但不能前后越界', () => {
    const calendar = { ...history.calendar, start: '2026-03-08', end: '2026-03-08' };
    const html = renderToStaticMarkup(<TrafficChart history={{ calendar, items: [] }} now={now} />);
    expect(html).toContain('单日明细日期');
    expect(html).toContain('aria-haspopup="dialog"');
    expect(html).toContain('2026-03-08 缺报，未计入合计。');
    expect(html).not.toContain('今天');
    for (const label of ['前一天', '后一天']) {
      const button = html.match(new RegExp(`<button[^>]*aria-label="${label}"[^>]*>`))?.[0];
      expect(button).toContain('disabled=""');
    }
  });
});

import { describe, expect, it } from 'vitest';
import type { AlertSettings } from '@/api/alerts';
import { channelSummary } from './delivery';

const sample: AlertSettings = {
  config: {
    revision: 1,
    timezone: 'UTC',
    channels: ['a', 'b'].map((id) => ({ id, name: id, kind: 'telegram', target: '123' })),
    rules: [],
    templates: [],
  },
  credentials: { a: true, b: true },
  delivery: {},
  queues: { a: { pending: 0 }, b: { pending: 0 } },
};
const accepted = { state: 'accepted', at: '2026-11-23T01:00:00Z', detail: '' };
describe('通知渠道概览', () => {
  it('仅在全部渠道有接受回执时显示投递正常', () => {
    expect(channelSummary({ ...sample, delivery: { a: accepted } })).toBe('待验证');
    expect(channelSummary({ ...sample, delivery: { a: accepted, b: accepted } })).toBe('投递正常');
  });
  it('单个渠道投递失败时显示异常', () => {
    const result = channelSummary({
      ...sample,
      delivery: { b: { ...accepted, state: 'failed', at: '2026-11-23T00:50:00Z' }, a: accepted },
    });
    expect(result).toBe('投递失败');
  });
  it('队首重试不受后续消息入队或上次已接受影响', () => {
    const data = { ...sample, delivery: { a: accepted, b: accepted } };
    expect(channelSummary({ ...data, queues: { a: { pending: 1 } } })).toBe('等待投递');
    expect(
      channelSummary({
        ...data,
        delivery: { ...data.delivery, a: { ...accepted, state: 'queued' } },
        queues: { a: { pending: 2, next_retry_at: accepted.at } },
      }),
    ).toBe('等待重试');
  });
});

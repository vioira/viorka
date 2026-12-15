import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import type { AlertChannel, AlertDeliveryQueue, AlertSettings } from '@/api/alerts';
import ChannelEditor from './ChannelEditor';
import ChannelList from './ChannelList';

const channel: AlertChannel = {
  id: 'phone',
  name: '值班手机',
  kind: 'bark',
  target: 'https://bark.test',
};

function render(queue: AlertDeliveryQueue) {
  const data: AlertSettings = {
    config: { revision: 1, timezone: 'UTC', channels: [channel], rules: [], templates: [] },
    credentials: { phone: true },
    delivery: {},
    queues: { phone: queue },
  };
  return {
    list: renderToStaticMarkup(
      <ChannelList
        data={data}
        disabled={false}
        onEdit={vi.fn()}
        onDelete={vi.fn()}
        onTest={vi.fn()}
      />,
    ),
    editor: renderToStaticMarkup(
      <ChannelEditor
        initial={channel}
        hasSecret
        queue={queue}
        pending={false}
        save={vi.fn()}
        cancel={vi.fn()}
      />,
    ),
  };
}

describe('渠道队列排障', () => {
  it('空队列不虚构入队和重试时间', () => {
    for (const markup of Object.values(render({ pending: 0 }))) {
      expect(markup).toContain('待发通知</dt><dd>0 条');
      expect(markup).toContain('最早入队</dt><dd>无');
      expect(markup).toContain('下次重试</dt><dd>无');
      expect(markup).toContain('将取消 0 条');
    }
  });

  it('列表和编辑页共用持久队列统计，说明 Bark 相同凭证的保留规则', () => {
    const queue = {
      pending: 3,
      oldest_at: '2026-12-01T02:00:00Z',
      next_retry_at: '2026-12-01T02:05:00Z',
    };
    const { list, editor } = render(queue);
    for (const markup of [list, editor]) {
      expect(markup).toContain('待发通知</dt><dd>3 条');
      expect(markup).toContain(queue.oldest_at);
      expect(markup).toContain(queue.next_retry_at);
      expect(markup).toContain('将取消 3 条');
    }
    expect(editor).toContain('留空或重填原 Key 可保留队列');
  });
});

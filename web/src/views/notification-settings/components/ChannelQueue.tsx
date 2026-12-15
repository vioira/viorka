import type { AlertDeliveryQueue } from '@/api/alerts';

function queueTime(value?: string) {
  return value ? <time dateTime={value}>{new Date(value).toLocaleString()}</time> : '无';
}

export default function ChannelQueue({ queue }: { queue?: AlertDeliveryQueue }) {
  return (
    <>
      <dt>待发通知</dt>
      <dd>{queue ? `${queue.pending} 条` : '未知'}</dd>
      <dt>最早入队</dt>
      <dd>{queue ? queueTime(queue.oldest_at) : '未知'}</dd>
      <dt>下次重试</dt>
      <dd>{queue ? queueTime(queue.next_retry_at) : '未知'}</dd>
      <dt>更换目标</dt>
      <dd>{queue ? `将取消 ${queue.pending} 条` : '待核对'}</dd>
    </>
  );
}

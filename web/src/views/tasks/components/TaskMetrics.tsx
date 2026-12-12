import type { TaskSummary } from '@/api/tasks';
import { MetricCard } from '@/components/arc/metric-card/metric-card';
import InitialSkeleton from '@/components/initial-skeleton';

export default function TaskMetrics({
  summary,
  stale,
}: {
  summary: TaskSummary | null;
  stale: boolean;
}) {
  const metrics = [
    { label: '近 24 小时任务', value: summary?.total, context: '按创建时间统计，重试不重复计数' },
    {
      label: '成功率',
      value: summary?.success_rate,
      suffix: '%',
      context: '近 24 小时成功 /（成功 + 失败）',
    },
    { label: '执行中 / 排队', value: summary?.active, context: '当前全部未结束任务，单节点串行' },
    { label: '近 24 小时失败', value: summary?.failed, context: '查看失败任务了解原因' },
  ];
  return (
    <section aria-label="任务统计" className="grid grid-cols-2 gap-2 sm:gap-4 xl:grid-cols-4">
      {stale && (
        <p role="status" className="col-span-full text-(length:--text-sm) text-text-secondary">
          {summary ? '统计尚未同步，显示上次数据' : '统计尚未读取，请刷新任务'}
        </p>
      )}
      {metrics.map((metric) => (
        <div key={metric.label} className="grid min-h-32 min-w-0 sm:min-h-44">
          {metric.value == null ? (
            <article className="v-card flex h-full flex-col justify-between gap-2 max-sm:p-3! sm:gap-3">
              <p className="text-text-secondary">{metric.label}</p>
              {summary ? (
                <p>暂无已完成样本</p>
              ) : stale ? (
                <p>未知</p>
              ) : (
                <InitialSkeleton lines={1} label="正在读取任务统计" />
              )}
              <p className="text-(length:--text-xs) text-text-secondary sm:text-(length:--text-sm)">
                {metric.context}
              </p>
            </article>
          ) : (
            <MetricCard
              label={metric.label}
              value={metric.value}
              suffix={metric.suffix}
              decimals={metric.suffix ? 1 : 0}
              context={metric.context}
            />
          )}
        </div>
      ))}
    </section>
  );
}

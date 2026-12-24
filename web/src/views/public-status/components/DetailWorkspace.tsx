import { ArrowDown, ArrowUp, CircleAlert, Hash, Repeat } from 'lucide-react';
import { useState } from 'react';
import type { StatusNode, StatusPage } from '@/api/public-status';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { UsageMeter } from '@/components/arc/usage-meter/usage-meter';
import { qualityNotes } from '@/components/daily-traffic/days';
import { byteAmount, formatBytes } from '@/utils/byte-units';
import { rentalAmount, rentalPrice } from '@/utils/node-assets';
import { trafficQualityText } from '@/utils/traffic-quality';
import {
  bytes,
  exactBytes,
  formatCNY,
  periodPriceCNY,
  periodUsage,
  renew,
  rentalPeriodProgress,
  rentalValue,
  stamp,
  statusFullFresh,
  statusRelativeTime,
  statusUptime,
} from '../format';
import {
  assetCard,
  environmentGrid,
  trafficCard,
  trafficLifetime,
  trafficPeriod,
  trafficStats,
  workspaceGrid,
} from './detail-layout';
import PublicDailyTraffic from './PublicDailyTraffic';

const billingLabels: Record<string, string> = {
  both: '双向计费（RX + TX）',
  outbound: '仅上行计费（TX）',
  inbound: '仅下行计费（RX）',
};

export function hasUsageMeter(fast: StatusNode['fast'], now: number) {
  return fast?.quota != null && periodUsage(fast, now) !== null;
}

export default function DetailWorkspace({
  node,
  rates,
  showBilling = true,
  now,
}: {
  node: StatusNode;
  rates: StatusPage['rates'];
  showBilling?: boolean;
  now: number;
}) {
  const [exact, setExact] = useState(false);
  const [currencyMode, setCurrencyMode] = useState<'native' | 'cny'>('native');

  const fast = node.fast;
  const usage = periodUsage(fast, now);
  const freshFull = statusFullFresh(node, now) ? node.full : null;
  const quota = fast?.quota != null ? BigInt(fast.quota) : undefined;
  const meterSegments = [
    ...(fast?.billing_mode !== 'outbound' && fast?.period_rx != null
      ? [{ id: 'rx', label: '下行（RX）', value: Number(fast.period_rx) }]
      : []),
    ...(fast?.billing_mode !== 'inbound' && fast?.period_tx != null
      ? [{ id: 'tx', label: '上行（TX）', value: Number(fast.period_tx) }]
      : []),
  ];

  const qualityText = trafficQualityText(fast?.traffic_quality);
  const incomplete = !!qualityText && usage !== null;
  const daily =
    node.daily && now >= Date.parse(node.daily.day_start) && now < Date.parse(node.daily.day_end)
      ? node.daily
      : null;
  const dailyQualityText = daily ? qualityNotes(daily.quality).join('，') : '';
  const hasCaveats = Boolean(qualityText || dailyQualityText || node.lifetime?.partial);

  const formatVolume = (value: string | number | bigint | null | undefined) =>
    exact ? exactBytes(value) : bytes(value);

  const remainingDays =
    node.expires && now > 0 ? Math.ceil((Date.parse(node.expires) - now) / 86400000) : null;
  const remainingCNY = rentalValue(node, rates, now);
  const periodCNY = periodPriceCNY(node, rates);
  const periodProgress = rentalPeriodProgress(node.expires, node.months, now);
  const canToggleCNY = node.currency !== 'CNY' && periodCNY !== null && periodCNY > 0;
  const showCNY = canToggleCNY && currencyMode === 'cny';
  const fxDate = canToggleCNY
    ? (rates.quotes?.[node.currency]?.date ?? rates.quotes?.CNY?.date ?? rates.day)
    : '';
  const period = showCNY ? { price: periodCNY, currency: 'CNY', months: node.months } : node;

  return (
    <section
      id="status-traffic"
      tabIndex={-1}
      className={workspaceGrid}
      aria-label="流量账期与节点资产"
    >
      <article className={trafficCard}>
        <div className="space-y-4">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="v-card-title">流量与账期</h2>
              <Badge tone="neutral">
                {fast?.billing_mode
                  ? (billingLabels[fast.billing_mode] ?? '计费设置未知')
                  : '计费设置未知'}
              </Badge>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <PublicDailyTraffic node={node} />
              {hasCaveats && (
                <Popover>
                  <PopoverTrigger asChild>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={
                        incomplete ? '本期统计不完整，查看流量统计口径说明' : '查看流量统计口径说明'
                      }
                      className="px-2! text-(--status-warning-text)!"
                    >
                      <CircleAlert size={14} aria-hidden="true" className="max-[380px]:hidden" />
                      <span>{incomplete ? '统计不完整' : '口径说明'}</span>
                    </Button>
                  </PopoverTrigger>
                  <PopoverContent align="end" aria-label="流量统计口径说明">
                    <div className="space-y-2 text-(length:--text-xs) text-text-secondary">
                      {qualityText && (
                        <p>
                          {qualityText}。{incomplete && '本期用量仅包含已记录的流量。'}
                        </p>
                      )}
                      {dailyQualityText && <p>今日流量：{dailyQualityText}</p>}
                      {node.lifetime?.partial && (
                        <p>累计账本：包含重注册、历史缺口或尚未结束的当日采样</p>
                      )}
                    </div>
                  </PopoverContent>
                </Popover>
              )}
              <Button
                variant="ghost"
                size="sm"
                className="px-2!"
                aria-pressed={exact}
                onClick={() => setExact((v) => !v)}
              >
                <Hash size={14} aria-hidden="true" className="max-[380px]:hidden" />
                <span>{exact ? '易读单位' : '完整字节'}</span>
              </Button>
            </div>
          </div>

          {quota !== undefined && usage !== null ? (
            <UsageMeter
              label="本期计费用量"
              segments={meterSegments}
              limit={quota && quota > 0n ? Number(quota) : undefined}
              formatAmount={byteAmount}
              freeLabel="剩余额度"
              overLabel="超出额度"
            />
          ) : (
            <div className="space-y-1.5 tabular-nums">
              <div className="flex flex-wrap items-baseline gap-2">
                <span className="text-(length:--text-sm) text-text-secondary">本期计费用量</span>
                <strong className="text-(length:--text-xl) font-medium wrap-anywhere">
                  {usage !== null ? formatVolume(usage) : '未知'}
                </strong>
                <span className="text-(length:--text-xs) text-text-secondary">
                  {quota === undefined
                    ? '额度未知'
                    : quota === 0n
                      ? '无限额度'
                      : `额度 ${formatBytes(quota.toString())}`}
                </span>
              </div>
              {usage === null && (
                <p className="text-(length:--text-xs) text-text-secondary">
                  {qualityText || '等待有效账期流量数据'}
                </p>
              )}
            </div>
          )}
        </div>

        <div className={trafficStats}>
          <div className="min-w-0 space-y-1.5">
            <span className="block text-text-secondary">今日流量</span>
            {daily ? (
              <div className="space-y-1 font-medium text-foreground">
                <div className="flex items-center gap-1.5 wrap-anywhere">
                  <ArrowDown size={12} className="shrink-0 text-success" aria-hidden="true" />
                  <span>{formatVolume(daily.rx_bytes)}</span>
                </div>
                <div className="flex items-center gap-1.5 wrap-anywhere">
                  <ArrowUp size={12} className="shrink-0 text-(--info)" aria-hidden="true" />
                  <span>{formatVolume(daily.tx_bytes)}</span>
                </div>
              </div>
            ) : (
              <p className="font-medium text-text-secondary">暂无今日采样</p>
            )}
          </div>

          <div className={trafficPeriod}>
            <span className="block text-text-secondary">账期时间窗</span>
            <p className="font-medium text-foreground wrap-anywhere">
              {fast?.period_start && fast?.period_end
                ? `${new Date(fast.period_start).toLocaleDateString('zh-CN')} 至 ${new Date(fast.period_end).toLocaleDateString('zh-CN')}`
                : '未知'}
            </p>
            {fast?.period_end && (
              <span className="block text-text-secondary">重置 {stamp(fast.period_end)}</span>
            )}
          </div>

          <div className={trafficLifetime}>
            <span className="block text-text-secondary">
              账本累计
              {node.lifetime
                ? `（自 ${new Date(node.lifetime.start).toLocaleDateString('zh-CN')}）`
                : ''}
            </span>
            {node.lifetime ? (
              <div className="space-y-1 font-medium text-foreground">
                <div className="flex items-center gap-1.5 wrap-anywhere">
                  <ArrowDown size={12} className="shrink-0 text-success" aria-hidden="true" />
                  <span>
                    {formatVolume(node.lifetime.rx)}
                    {node.lifetime.partial ? ' *' : ''}
                  </span>
                </div>
                <div className="flex items-center gap-1.5 wrap-anywhere">
                  <ArrowUp size={12} className="shrink-0 text-(--info)" aria-hidden="true" />
                  <span>{formatVolume(node.lifetime.tx)}</span>
                </div>
              </div>
            ) : (
              <p className="font-medium text-text-secondary">暂无累计记录</p>
            )}
          </div>
        </div>
      </article>

      <article className={assetCard}>
        {showBilling && (
          <div className="space-y-3.5 tabular-nums">
            <div className="flex flex-wrap items-center justify-between gap-2 border-b-[1px] border-border pb-3">
              <h2 className="v-card-title">租用与费用</h2>
              <div className="flex flex-wrap items-center gap-2">
                {canToggleCNY && (
                  <Button
                    variant="ghost"
                    size="sm"
                    onClick={() => setCurrencyMode((m) => (m === 'native' ? 'cny' : 'native'))}
                    aria-label="切换显示币种"
                  >
                    <Repeat size={14} aria-hidden="true" />
                    <span>{showCNY ? node.currency : '人民币'}</span>
                  </Button>
                )}
                {node.expires && remainingDays !== null ? (
                  <Badge
                    tone={
                      remainingDays <= 0 ? 'danger' : remainingDays <= 7 ? 'warning' : 'neutral'
                    }
                  >
                    {renew(node.expires, now)}
                  </Badge>
                ) : (
                  <Badge tone="neutral">♾️</Badge>
                )}
              </div>
            </div>

            <div className="flex flex-wrap items-baseline justify-between gap-3">
              <div className="min-w-0 space-y-1">
                <span className="text-(length:--text-xs) text-text-secondary">周期资费</span>
                <p className="text-(length:--text-xl) font-medium text-foreground wrap-anywhere">
                  {rentalPrice(period)}
                </p>
              </div>
              {Number(period.price) > 0 && period.months && (
                <div className="min-w-0 text-right wrap-anywhere">
                  <span className="block text-(length:--text-xs) text-text-secondary">
                    折合月付参考
                  </span>
                  <span className="text-(length:--text-sm) font-medium text-foreground">
                    {rentalAmount(Number(period.price) / period.months, period.currency)} / 月
                  </span>
                </div>
              )}
            </div>

            <div className="space-y-1.5">
              <div className="flex items-center justify-between gap-2 text-(length:--text-xs)">
                <span className="text-text-secondary">到期时间</span>
                <span className="font-medium text-foreground">
                  {node.expires ? new Date(node.expires).toLocaleDateString('zh-CN') : '永不过期'}
                </span>
              </div>
              {periodProgress && (
                <div className="space-y-1">
                  <div
                    role="progressbar"
                    aria-label="当前租用周期进度"
                    aria-valuenow={Math.round(periodProgress.percent)}
                    aria-valuemin={0}
                    aria-valuemax={100}
                    className="h-1.5 w-full overflow-hidden rounded-full bg-(--usage-track)"
                  >
                    <div
                      className="h-full rounded-full bg-accent"
                      style={{ width: `${periodProgress.percent}%` }}
                    />
                  </div>
                  <div className="flex justify-between text-(length:--text-xs) text-text-muted">
                    <span>{new Date(periodProgress.start).toLocaleDateString('zh-CN')}</span>
                    <span>已过 {Math.round(periodProgress.percent)}%</span>
                  </div>
                </div>
              )}
            </div>

            <p className="text-(length:--text-xs) text-text-secondary">
              {remainingCNY !== null
                ? `剩余租期估值 ${formatCNY(remainingCNY)}${fxDate ? `（汇率 ${fxDate}）` : ''}`
                : '当前缺少完整估值参数，未折算剩余租期金额。'}
            </p>
          </div>
        )}

        <div
          className={showBilling ? 'space-y-2.5 border-t-[1px] border-border pt-4' : 'space-y-2.5'}
        >
          <h3 className="text-(length:--text-xs) font-medium text-text-secondary">运行环境</h3>
          <dl className={environmentGrid}>
            <div className="min-w-0 space-y-0.5">
              <dt className="text-text-secondary">主机运行时长</dt>
              <dd className="font-medium text-foreground wrap-anywhere">
                {statusUptime(node, now)}
              </dd>
            </div>
            <div className="min-w-0 space-y-0.5">
              <dt className="text-text-secondary">活跃进程数</dt>
              <dd className="font-medium text-foreground wrap-anywhere">
                {freshFull?.processes ?? '未知'}
              </dd>
            </div>
            <div className="min-w-0 space-y-0.5">
              <dt className="text-text-secondary">最后在线时间</dt>
              <dd
                className="font-medium text-foreground wrap-anywhere"
                title={node.last_seen_at ? stamp(node.last_seen_at) : undefined}
              >
                {statusRelativeTime(node.last_seen_at, now)}
              </dd>
            </div>
            <div className="min-w-0 space-y-0.5">
              <dt className="text-text-secondary">地址族观测</dt>
              <dd
                className="font-medium text-foreground wrap-anywhere"
                title={node.ip_at ? stamp(node.ip_at) : undefined}
              >
                {statusRelativeTime(node.ip_at, now)}
              </dd>
            </div>
          </dl>
        </div>
      </article>
    </section>
  );
}

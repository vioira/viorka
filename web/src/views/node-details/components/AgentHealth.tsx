import type { ReactNode } from 'react';
import {
  diagnosticErrors,
  diagnosticModes,
  serviceMeterLabels,
  type TelemetryDiagnostics,
} from '@/api/agent-health';
import {
  type EngineSummary,
  engineRuntimeStatus,
  engineStoppedUnexpectedly,
  hasQuotaPause,
} from '@/api/engines';
import { type NodeRecord, nodeTime } from '@/api/nodes';
import { telemetryReceivedAt, telemetryStale } from '@/api/telemetry';
import { defaultTrafficSettings } from '@/api/traffic';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import InitialSkeleton from '@/components/initial-skeleton';
import { NodeClockSkew } from '@/components/node-clock-skew';
import { RefreshButton } from '@/components/refresh-button';
import { formatBytes } from '@/utils/byte-units';
import { trafficTime } from '@/utils/traffic-settings';
import { useEngineSummaries } from '../use-overview-data';
import MeterHealth from './MeterHealth';

type Status = [string, BadgeTone];
type DetailRow = [label: string, value: ReactNode, hint?: string];
const collectionError: Status = ['采集异常', 'warning'];

function publicIPStatus(node: NodeRecord, now: number): Status | undefined {
  const telemetry = node.monitoring?.telemetry;
  const ip = telemetry?.public_ip;
  const d = node.monitoring?.agent_health?.diagnostics;
  const failure = d?.ip_error ? collectionError : undefined;
  if (!telemetry || !ip || !d?.ip_at) return failure;
  if (telemetryStale(telemetry, 'public_ip', now)) return failure ?? ['采样过期', 'warning'];

  // Older Agents flag either missing family. Only explain that flag with the
  // matching observation, not a previous 10-minute sample still in the cache.
  // Inventory can share a 5-minute observation and the IP worker has 24 seconds.
  const ageAtCompletion = d.ip_at - Math.floor(Date.parse(ip.sampled_at) / 1000);
  if (!Number.isFinite(ageAtCompletion) || ageAtCompletion < 0 || ageAtCompletion > 300 + 24)
    return failure;
  if (!ip.ipv4 && !ip.ipv6) return ['IPv4 和 IPv6 均未采集到', 'warning'];
  if (ip.ipv4 && ip.ipv6) return failure ?? ['IPv4 和 IPv6', 'success'];
  const missing = ip.ipv4 ? 'ipv6_unavailable' : 'ipv4_unavailable';
  if (ip.errors.length !== 1 || ip.errors[0] !== missing) return failure;
  return [ip.ipv4 ? '仅采集到 IPv4' : '仅采集到 IPv6', 'info'];
}

function monitoringStatus(node: NodeRecord, now: number, ipStatus?: Status): Status {
  const snapshot = node.monitoring;
  const d = snapshot?.agent_health?.diagnostics;
  if (snapshot?.telemetry_control?.reporting_paused) return ['暂停上报', 'warning'];
  if (d && (d.mode === 'blocked' || d.mode === 'unsupported'))
    return [diagnosticModes[d.mode], 'danger'];
  if (d?.mode === 'degraded' || d?.send_error) return ['上报异常', 'warning'];
  if (!snapshot?.telemetry?.fast)
    return d?.fast_error ? ['采集异常', 'warning'] : ['尚无采样', 'neutral'];
  if (telemetryStale(snapshot.telemetry, 'fast', now, snapshot.telemetry_control))
    return ['采样过期', 'warning'];
  if (
    d?.fast_error ||
    d?.full_error ||
    ipStatus?.[1] === 'warning' ||
    d?.probe_error ||
    snapshot.telemetry.fast.errors.length
  )
    return ['部分采集异常', 'warning'];
  if (
    snapshot.telemetry.full &&
    telemetryStale(snapshot.telemetry, 'full', now, snapshot.telemetry_control)
  )
    return ['完整采样过期', 'warning'];
  return ['采样有效', 'success'];
}

function serviceStatus(engines: EngineSummary[] | null, forbidden: boolean): Status {
  if (forbidden) return ['无查看权限', 'neutral'];
  if (!engines) return ['未知', 'neutral'];
  const services = engines.filter((e) => e.ownership === 'managed' && e.status !== 'not_installed');
  if (!services.length) return ['无托管引擎', 'neutral'];
  if (
    services.some(
      (e) =>
        e.status === 'degraded' ||
        engineStoppedUnexpectedly(e) ||
        e.reenrollment_check === 'failed' ||
        e.sync_error,
    )
  )
    return ['最近观测异常', 'danger'];
  if (
    services.some(
      (e) =>
        !e.observed_at ||
        e.reenrollment_check ||
        e.last_error === 'engine_external' ||
        e.observed_revision !== e.published_revision ||
        e.status === 'unknown',
    )
  )
    return ['待核对', 'warning'];
  if (services.some((e) => e.quota_admission_state === 'error')) return ['配额保护异常', 'danger'];
  if (services.some((e) => e.quota_admission_state === 'cleanup_pending'))
    return ['存量连接待清理', 'warning'];
  if (services.some((e) => e.quota_sync_pending)) return ['配额保护待同步', 'warning'];
  if (services.some((e) => e.quota_shared_paused)) return ['部分共享授权已暂停', 'warning'];
  if (services.some(hasQuotaPause)) return ['存在配额暂停入口', 'warning'];
  const running = services.filter((e) => e.status === 'running');
  if (!running.length) return ['最近未运行', 'neutral'];
  if (running.length !== services.length) return ['部分引擎运行', 'info'];
  const count = running.reduce((n, e) => n + e.published_enabled_services, 0);
  return count ? [`最近运行 ${count} 项`, 'info'] : ['无启用服务', 'neutral'];
}

function StatusColumn({
  title,
  status,
  children,
}: {
  title: string;
  status: Status;
  children: ReactNode;
}) {
  return (
    <div className="min-w-0 space-y-3 py-4 first:pt-0 last:pb-0 md:px-4 md:py-0 md:first:pl-0 md:last:pr-0">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h3 className="font-medium">{title}</h3>
        <Badge tone={status[1]} dot>
          {status[0]}
        </Badge>
      </div>
      <div className="space-y-1 text-(length:--text-sm) text-text-secondary wrap-anywhere">
        {children}
      </div>
    </div>
  );
}

function Details({ title, rows }: { title: string; rows: DetailRow[] }) {
  return (
    <section className="v-card min-w-0 space-y-3">
      <h2 className="v-card-title">{title}</h2>
      <dl className="divide-y divide-border-subtle text-(length:--text-sm)">
        {rows.map(([label, value, hint]) => (
          <div
            key={label}
            className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-1 py-2 last:pb-0"
          >
            <dt className="text-text-secondary">{label}</dt>
            <dd className="ml-auto min-w-0 text-right wrap-anywhere">{value}</dd>
            {hint && <dd className="basis-full text-text-secondary wrap-anywhere">{hint}</dd>}
          </div>
        ))}
      </dl>
    </section>
  );
}

const time = (at?: number) => (at ? nodeTime(new Date(at * 1000).toISOString()) : '尚无记录');
function collection(at: number | undefined, label?: Status | false) {
  return (
    <span className="inline-flex flex-wrap items-center justify-end gap-2">
      {label && (
        <Badge tone={label[1]} size="sm">
          {label[0]}
        </Badge>
      )}
      {time(at)}
    </span>
  );
}

function Diagnostics({
  d,
  node,
  now,
  ipStatus,
}: {
  d: TelemetryDiagnostics;
  node: NodeRecord;
  now: number;
  ipStatus?: Status;
}) {
  const exceeded = d.estimated_report_bytes > d.report_budget_bytes;
  const telemetry = node.monitoring?.telemetry;
  const traffic = telemetry?.fast?.traffic;
  const zone = telemetry?.settings?.traffic?.timezone ?? defaultTrafficSettings.timezone;
  const stale =
    telemetry && telemetryStale(telemetry, 'fast', now, node.monitoring?.telemetry_control);
  return (
    <>
      <Details
        title="监控采集"
        rows={[
          ['快速采集', collection(d.fast_at, d.fast_error && collectionError)],
          ['完整采集', collection(d.full_at, d.full_error && collectionError)],
          ['公网地址', collection(d.ip_at, ipStatus)],
          ['线路探测', collection(d.probe_at, d.probe_error && collectionError)],
        ]}
      />
      <Details
        title="数据传输"
        rows={[
          ['最近发送', time(d.send_at)],
          ['最近确认', time(d.accepted_at)],
          ['待补传样本', `${d.pending_samples} 条 / ${formatBytes(d.pending_bytes)}`],
          ['最老样本等待', d.pending_samples ? `${d.oldest_pending_seconds} 秒` : '无积压'],
          ['发送中', `${d.inflight_samples} 条`],
          [
            '最近异常',
            d.send_error ? diagnosticErrors[d.send_error] : d.send_at ? '未报告异常' : '尚无记录',
          ],
        ]}
      />
      <Details
        title="数据质量"
        rows={[
          ['已确认样本', d.acknowledged_samples],
          ['重试批次', d.retry_batches],
          ['重新排队样本', d.retry_samples],
          ['容量不足丢弃', d.dropped_limit],
          ['过期丢弃', d.dropped_expired],
          ['超大样本丢弃', d.dropped_oversized],
          ['能力不兼容丢弃', d.dropped_unsupported],
        ]}
      />
      <Details
        title="资源预算"
        rows={[
          ['运行模式', diagnosticModes[d.mode]],
          ['缓冲区占用', `${formatBytes(d.buffer_bytes)} / ${formatBytes(d.buffer_limit_bytes)}`],
          ['样本占用', `${d.buffer_samples} / ${d.buffer_limit_samples}`],
          [
            '常规上报估算 / 容量',
            <span key="budget" className={exceeded ? 'text-(--status-warning-text)' : undefined}>
              {exceeded && '超出容量 '}
              {formatBytes(d.estimated_report_bytes)} / {formatBytes(d.report_budget_bytes)}
            </span>,
          ],
          ['受限轮次', d.limited_rounds],
          ['限流退避级别', d.refusals],
          ['常规上报等待', `${d.base_wait_seconds} 秒`],
        ]}
      />
      <Details
        title="流量账本"
        rows={[
          ['最近成功保存', time(d.traffic_save_at)],
          [
            '保存状态',
            d.traffic_save_error ? (
              <Badge key="save" tone="warning" size="sm">
                保存异常
              </Badge>
            ) : d.traffic_save_at ? (
              '未报告异常'
            ) : (
              '尚无记录'
            ),
          ],
          [
            '最近流量采样',
            traffic && telemetry?.fast ? (
              <span key="sample">
                {stale && '已过期 '}
                {traffic.quality.length > 0 && '统计不完整 '}
                {nodeTime(telemetry.fast.sampled_at)}
              </span>
            ) : (
              '尚无记录'
            ),
          ],
          ['账期开始', traffic ? `${trafficTime(traffic.month_start, zone)}（${zone}）` : '未知'],
          ['累计上传', formatBytes(traffic?.tx_bytes)],
          ['累计下载', formatBytes(traffic?.rx_bytes)],
        ]}
      />
    </>
  );
}

function relayAdmissionRows(node: NodeRecord, live: boolean): DetailRow[] {
  if (!node.engine_capable || (node.engine_profile && node.engine_profile !== 'realm')) return [];
  const label = '中转逐线路准入';
  const health = node.monitoring?.agent_health;
  if (!health?.connected_at) return [[label, '等待连接']];
  if (!health.capabilities?.includes('engine.manage.v9')) return [[label, '未协商 Realm 管理能力']];
  const ready = health.capabilities.includes('engine.relay.admission.v1');
  const current = live && node.state === 'online';
  const badge = (
    <Badge tone={current ? (ready ? 'success' : 'warning') : 'neutral'} size="sm">
      {!current && '上次'}
      {ready ? '已协商' : '未协商'}
    </Badge>
  );
  const hint =
    !ready && current
      ? '请检查入口 Agent 版本、nf_conntrack、nftables 和 CAP_NET_ADMIN 权限，修复后重启 Agent。'
      : undefined;
  return [[label, badge, hint]];
}

function Capabilities({ node, live }: { node: NodeRecord; live: boolean }) {
  const health = node.monitoring?.agent_health;
  const has = (key: string) => health?.capabilities?.includes(key);
  const engines =
    node.engine_capable === true && has('engine.manage.v9')
      ? node.engine_profile
        ? [node.engine_profile]
        : ['sing-box', 'xray', 'realm']
      : [];
  const protocols = [
    ...(engines.some((name) => name !== 'realm') ? ['VLESS'] : []),
    ...(engines.includes('realm') ? ['Realm TCP'] : []),
    ...Object.entries({
      'engine.inbound.shadowsocks.v1': 'Shadowsocks 入站',
      'engine.outbound.shadowsocks.v1': 'Shadowsocks 出站',
      'engine.inbound.socks5.v1': 'SOCKS5',
      'engine.inbound.http.v1': 'HTTP',
      'engine.inbound.hysteria2.v1': 'Hysteria2',
      'engine.inbound.hysteria2.options.v1': 'Hysteria2 网站伪装与流量混淆',
      'engine.inbound.hysteria2.port_hopping.v1': 'Hysteria2 端口跳跃',
      'engine.inbound.tuic.v1': 'TUIC',
      'engine.relay.udp.v1': 'Realm UDP',
    })
      .filter(([key]) => has(key))
      .map(([, name]) => name),
  ];
  const meters = Object.entries({
    'node.traffic.v1': '节点流量',
    'node.traffic.daily.v1': '每日流量',
    'engine.service.meter.v1': '独享服务',
    'engine.user.xray.v1': 'Xray 用户',
    'engine.user.singbox.v1': 'sing-box 用户',
  })
    .filter(([key]) => has(key))
    .map(([, name]) => name);
  const list = (items: string[]) =>
    health?.connected_at ? items.join('、') || '未声明' : '等待连接';
  return (
    <Details
      title="能力信息"
      rows={[
        ['托管引擎', list(engines)],
        ['协议', list(protocols)],
        ...relayAdmissionRows(node, live),
        ['计量', list(meters)],
        [
          '独享服务计量',
          health?.service_meter
            ? serviceMeterLabels[health.service_meter]
            : health?.connected_at
              ? '未协商，请检查 Agent 版本和遥测设置'
              : '等待连接',
        ],
        [
          '自更新',
          list(
            has('agent.update.v1')
              ? ['支持签名升级', ...(has('agent.update.delivery.v1') ? ['支持投递回执'] : [])]
              : [],
          ),
        ],
      ]}
    />
  );
}

export default function AgentHealth({
  node,
  now,
  admin,
  stream,
  refresh,
  loading,
}: {
  node: NodeRecord;
  now: number;
  admin: boolean;
  stream: string;
  refresh: () => Promise<void>;
  loading: boolean;
}) {
  const summary = useEngineSummaries(node.id);
  const health = node.monitoring?.agent_health;
  const d = health?.diagnostics;
  const t = node.monitoring?.telemetry;
  const ipStatus = publicIPStatus(node, now);
  const active = health?.connected_at;
  const management: Status = !health
    ? ['未知', 'neutral']
    : !active
      ? ['未连接', 'neutral']
      : stream === 'live'
        ? ['已连接', 'success']
        : ['上次已连接', 'info'];
  return (
    <div className="space-y-6 tabular-nums">
      <section className="v-card min-w-0 space-y-4">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <h2 className="v-card-title">健康状态</h2>
          <div className="flex items-center gap-3">
            <span className="text-(length:--text-xs) text-text-secondary">
              {stream === 'live'
                ? '实时同步'
                : stream === 'disabled'
                  ? '自动同步已关闭'
                  : stream === 'connecting'
                    ? '正在连接'
                    : '同步中断，保留上次记录'}
            </span>
            <RefreshButton
              label="刷新健康状态"
              size="sm"
              loading={loading || summary.loading}
              onClick={() => {
                summary.refresh();
                void refresh();
              }}
            />
          </div>
        </div>
        <div className="grid min-w-0 divide-y divide-border-subtle md:grid-cols-3 md:divide-x md:divide-y-0">
          <StatusColumn title="管理连接" status={management}>
            <p>
              {active ? `会话建立 ${nodeTime(active)}` : health ? '尚无活动会话' : '会话状态未知'}
            </p>
            <p>最近心跳 {health?.heartbeat_at ? nodeTime(health.heartbeat_at) : '尚无记录'}</p>
            {!active && node.last_seen_at && Number.isFinite(Date.parse(node.last_seen_at)) && (
              <p>最后在线 {nodeTime(node.last_seen_at)}</p>
            )}
            <p>
              {[node.agent_version && `Agent ${node.agent_version}`, node.os, node.arch]
                .filter(Boolean)
                .join(' / ')}
            </p>
          </StatusColumn>
          <StatusColumn title="监控数据" status={monitoringStatus(node, now, ipStatus)}>
            {active && (
              <NodeClockSkew seconds={node.monitoring?.telemetry_control?.clock_skew_seconds} />
            )}
            <p>面板接收快速指标 {nodeTime(telemetryReceivedAt(t, 'fast') ?? '')}</p>
            <p>节点快速采样 {nodeTime(t?.fast?.sampled_at ?? '')}</p>
            <p>面板接收完整指标 {nodeTime(telemetryReceivedAt(t, 'full') ?? '')}</p>
            <p>节点完整采样 {nodeTime(t?.full?.sampled_at ?? '')}</p>
            {d?.send_error && (
              <p className="text-(--status-warning-text)">
                {diagnosticErrors[d.send_error]}，待补传 {d.pending_samples} 条
              </p>
            )}
            {d?.traffic_save_error && (
              <p className="text-(--status-warning-text)">流量账本保存异常</p>
            )}
          </StatusColumn>
          <StatusColumn title="业务服务" status={serviceStatus(summary.engines, summary.forbidden)}>
            {summary.loading && !summary.engines && (
              <InitialSkeleton label="正在读取服务状态" lines={2} />
            )}
            {summary.engines
              ?.filter((e) => e.ownership === 'managed' && e.status !== 'not_installed')
              .map((e) => (
                <p key={e.id}>
                  {e.name} {engineRuntimeStatus(e)}
                  <br />
                  {e.observed_at ? nodeTime(e.observed_at) : '尚未观测'}
                </p>
              ))}
            {!summary.forbidden && <p>仅反映最近的托管引擎观测，外部连通性需另行核对。</p>}
          </StatusColumn>
        </div>
      </section>
      {d && (
        <p className="text-(length:--text-sm) text-text-secondary">
          诊断取自最近心跳，计数自 Agent 本次启动起累计。
        </p>
      )}
      <div className="grid min-w-0 gap-6 md:grid-cols-2">
        {d ? (
          <Diagnostics d={d} node={node} now={now} ipStatus={ipStatus} />
        ) : (
          <section className="v-card space-y-3">
            <h2 className="v-card-title">运行诊断</h2>
            <p className="v-card-description">
              {!health
                ? '尚未读取诊断状态。'
                : !active
                  ? '管理会话未连接，暂无当前诊断。'
                  : health.diagnostics_enabled
                    ? '等待 Agent 在心跳中上报诊断。'
                    : '当前会话未协商运行诊断，请确认 Agent 版本和监控设置。'}
            </p>
          </section>
        )}
        <Capabilities node={node} live={stream === 'live'} />
      </div>
      {admin && (
        <MeterHealth
          nodeID={node.id}
          fullSampledAt={t?.full?.sampled_at}
          serviceMeter={health?.service_meter}
        />
      )}
    </div>
  );
}

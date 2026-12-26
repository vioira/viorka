import { Link } from 'react-router';
import type { EngineRecord, EngineService } from '@/api/engines';
import { proxyServicePath } from '@/components/proxy/relay-meta';

type GrantCounts = NonNullable<EngineRecord['shared_grants']>[string];

const assigned =
  '共享服务仍关联个人订阅。请管理员在「客户授权」中撤销授权，待节点确认并结清尾量后再试。';
const withdrawing = '正在撤销授权或结算剩余流量。请保持节点在线，等待结算完成后再试。';

function assignedCount(counts: GrantCounts) {
  return counts.confirmed + counts.pending + (counts.meter_pending ?? 0);
}

export function serviceGrantsPath(engineId: string, serviceId: string) {
  return `${proxyServicePath(engineId, serviceId)}&tab=grants`;
}

export function ServiceGrantLinks({
  engine,
  services,
  admin,
}: {
  engine: EngineRecord;
  services: EngineService[];
  admin: boolean;
}) {
  return (
    <ul className="space-y-2 text-(length:--text-sm) wrap-anywhere" aria-label="需处理授权的服务">
      {services.map((service) => {
        const counts = engine.shared_grants?.[service.id];
        const users = counts ? assignedCount(counts) : 0;
        return (
          <li key={service.id} className="flex flex-wrap items-baseline justify-between gap-x-2">
            {admin && users > 0 ? (
              <Link
                to={serviceGrantsPath(engine.id, service.id)}
                className="text-(--accent-strong) underline"
              >
                查看「{service.name}」的客户授权
              </Link>
            ) : (
              service.name
            )}
            <span className="tabular-nums text-text-secondary">
              {users > 0 ? `已关联 ${users} 人` : '待撤销或结算'}
            </span>
          </li>
        );
      })}
    </ul>
  );
}

export function serviceRemovalBlock(
  engine: EngineRecord,
  serviceId: string,
  operation: 'service' | 'uninstall' = 'service',
) {
  if (engine.name !== 'sing-box' || !engine.singbox_metering) return '';
  // Uninstall checks the whole engine, including grants awaiting first publication.
  if (operation === 'service') {
    const published = engine.published_draft?.services.find((service) => service.id === serviceId);
    if (!published?.shared_users || !published.enabled) return '';
  }
  const counts = engine.shared_grants?.[serviceId];
  if (!counts) return '';
  if (assignedCount(counts)) return assigned;
  return counts.withdraw_pending ? withdrawing : '';
}

export function engineUninstallBlock(engine: EngineRecord) {
  if (engine.published_revision > engine.observed_revision) {
    return '节点尚未确认已发布的配置。请检查同步状态，待节点确认后再卸载。';
  }
  if (engine.name !== 'sing-box' || !engine.singbox_metering) return '';
  if (!engine.singbox_users_capable) {
    return '节点缺少共享开户与计量能力。请在「更多操作」中打开「共享开户与按用户计量」，重新检测环境。';
  }
  if (engine.singbox_metering_drained === true) return '';
  const grants = Object.values(engine.shared_grants ?? {});
  if (grants.some(assignedCount)) return assigned;
  if (grants.some((counts) => counts.withdraw_pending)) return withdrawing;
  return '尚未确认所有共享授权已撤销、尾量已结清。请保持节点在线，刷新引擎列表后再试。';
}

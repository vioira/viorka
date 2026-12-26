import { KeyRound, Pencil, Trash2, Undo2, Waypoints } from 'lucide-react';
import { useId } from 'react';
import { Link } from 'react-router';
import type { EngineRecord, EngineService } from '@/api/engines';
import { isPlainProxy, isQuicProtocol, protocolLabel } from '@/api/protocol-presets';
import type { RelaySummary } from '@/api/relays';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { DropdownMenu } from '@/components/arc/dropdown-menu/dropdown-menu';
import DataTable, { type DataColumn } from '@/components/data-table';
import { relayRoutePath, summarizeServiceRelays } from '@/components/proxy/relay-meta';

const endpoint = (host: string, port: number) =>
  `${host.includes(':') && !host.startsWith('[') ? `[${host}]` : host}:${port}`;

function sharedGrantStatus(
  grants: NonNullable<EngineRecord['shared_grants']>[string] | undefined,
  metered: boolean,
) {
  if (!grants) return '个人凭据';
  if (!metered) return `个人凭据，已确认 ${grants.confirmed} 人，待核对 ${grants.pending} 人`;
  const labels = ['个人凭据', `已生效 ${grants.confirmed} 人`];
  if (grants.pending) labels.push(`待应用 ${grants.pending} 人`);
  if (grants.meter_pending) labels.push(`待计量 ${grants.meter_pending} 人`);
  if (grants.withdraw_pending) labels.push(`待撤销 ${grants.withdraw_pending} 人`);
  return labels.join('，');
}

export default function EngineServiceTable({
  services,
  grantsPath,
  sharedGrants,
  meteredShared = false,
  managedRelay,
  relayOptions,
  realm,
  disabled,
  canReveal,
  onPatch,
  onEdit,
  onReveal,
  onRotate,
  canRotate,
}: {
  managedRelay: (id: string) => boolean;
  relayOptions: (s: EngineService) => {
    enabled: boolean;
    engineId?: string;
    relays: RelaySummary[];
    loaded: boolean;
    onAdd: (trigger: HTMLElement | null) => void;
    onInspect: (trigger: HTMLElement | null) => void;
  };
  services: EngineService[];
  grantsPath?: (serviceId: string) => string | undefined;
  sharedGrants?: EngineRecord['shared_grants'];
  meteredShared?: boolean;
  realm: boolean;
  disabled: boolean;
  canReveal: boolean;
  onPatch: (service: EngineService, changes: Partial<EngineService>) => void;
  onEdit: (service: EngineService, trigger: HTMLElement | null) => void;
  onReveal: (id: string, trigger: HTMLButtonElement) => void;
  onRotate: (service: EngineService, trigger: HTMLElement | null) => void;
  canRotate: boolean;
}) {
  const actionId = useId();

  const columns: DataColumn<EngineService>[] = [
    {
      key: 'name',
      label: realm ? '规则名称' : '服务名称',
      render: (_, service) => (
        <div className="min-w-0 space-y-1 wrap-anywhere">
          <p className="font-medium text-foreground">{service.name}</p>
          {!realm && (
            <div className="flex flex-wrap items-center gap-1.5 text-(length:--text-xs) text-text-secondary">
              <span>{protocolLabel(service.protocol ?? 'vless')}</span>
              {service.shared_users && (
                <span className="tabular-nums">
                  {sharedGrantStatus(sharedGrants?.[service.id], meteredShared)}
                </span>
              )}
              {service.preset_id && (
                <Badge size="sm" tone="neutral">
                  预设
                </Badge>
              )}
            </div>
          )}
        </div>
      ),
    },
    {
      key: 'public_host',
      label: '公网入口',
      render: (_, service) => (
        <div className="min-w-0 wrap-anywhere">
          {service.public_host && service.public_port ? (
            <span className="font-mono text-(length:--text-xs) tabular-nums">
              {endpoint(service.public_host, service.public_port)}
              {service.hopping_ports && (
                <span className="block text-text-secondary">
                  跳跃 {service.hopping_ports}，每 {service.hop_interval} 秒
                </span>
              )}
            </span>
          ) : (
            <span className="text-(length:--text-xs) text-text-secondary">未登记</span>
          )}
        </div>
      ),
    },
    {
      key: 'listen_port',
      label: realm ? '监听与转发' : '监听与协议参数',
      numeric: false,
      mobileRole: 'wide',
      render: (_, service) => (
        <dl className="grid min-w-0 grid-cols-[auto_minmax(0,1fr)] gap-x-2 gap-y-1 text-(length:--text-xs) wrap-anywhere tabular-nums">
          <dt className="text-text-secondary">监听</dt>
          <dd className="font-mono">{endpoint(service.listen_host, service.listen_port)}</dd>
          <dt className="text-text-secondary">
            {isPlainProxy(service.protocol) || service.protocol === 'shadowsocks'
              ? '加密方式'
              : isQuicProtocol(service.protocol)
                ? '面板证书'
                : '目标'}
          </dt>
          <dd className="font-mono">
            {isPlainProxy(service.protocol)
              ? '明文'
              : service.protocol === 'shadowsocks'
                ? service.method
                : isQuicProtocol(service.protocol)
                  ? service.certificate_id
                  : endpoint(service.target_host, service.target_port)}
          </dd>
          {service.masquerade && (
            <>
              <dt className="text-text-secondary">网站伪装</dt>
              <dd>{service.masquerade === 'static' ? '静态页面' : 'HTTPS 反向代理'}</dd>
            </>
          )}
          {service.obfs && (
            <>
              <dt className="text-text-secondary">流量混淆</dt>
              <dd>Salamander</dd>
            </>
          )}
          {!realm && service.server_name && service.server_name !== service.target_host && (
            <>
              <dt className="text-text-secondary">SNI</dt>
              <dd>{service.server_name}</dd>
            </>
          )}
        </dl>
      ),
    },
    ...(!realm
      ? [
          {
            key: 'server_name',
            label: '关联中转',
            sortable: false,
            render: (_: unknown, service: EngineService) => {
              const info = relayOptions(service);
              if (!info.loaded) {
                return <span className="text-(length:--text-xs) text-text-muted">未读取</span>;
              }
              if (info.relays.length > 0) {
                const summary = summarizeServiceRelays(info.relays, info.engineId, service.id);
                const tone =
                  summary.attention > 0
                    ? 'danger'
                    : summary.pending > 0
                      ? 'warning'
                      : summary.available > 0
                        ? 'success'
                        : 'neutral';
                const label =
                  summary.attention > 0
                    ? `${summary.total} 条，${summary.attention} 需处理`
                    : summary.pending > 0
                      ? `${summary.total} 条，${summary.pending} 待确认`
                      : `${summary.total} 条可用`;
                return (
                  <button
                    type="button"
                    onClick={(e) => info.onInspect(e.currentTarget)}
                    className="inline-flex flex-col items-start gap-1 text-left"
                  >
                    <Badge size="sm" dot tone={tone}>
                      {label}
                    </Badge>
                  </button>
                );
              }
              if (info.enabled && !service.pending_delete) {
                return (
                  <Button size="sm" variant="ghost" onClick={(e) => info.onAdd(e.currentTarget)}>
                    <Waypoints size={14} strokeWidth={1.75} aria-hidden="true" />
                    添加中转
                  </Button>
                );
              }
              return (
                <span className="text-(length:--text-xs) text-text-secondary">
                  {service.public_host && service.public_port ? '发布后可中转' : '需登记公网入口'}
                </span>
              );
            },
          } satisfies DataColumn<EngineService>,
        ]
      : []),
    {
      key: 'enabled',
      label: '状态',
      sortable: false,
      width: 108,
      mobileRole: 'status',
      render: (_, service) =>
        service.pending_delete ? (
          <span className="text-(length:--text-xs) font-medium text-danger">待删除</span>
        ) : (
          <Checkbox
            label={service.enabled ? '启用' : '停用'}
            aria-label={`启用 ${service.name}`}
            checked={service.enabled}
            disabled={disabled || managedRelay(service.id)}
            onCheckedChange={(enabled) => onPatch(service, { enabled: enabled === true })}
          />
        ),
    },
    {
      key: 'actions',
      label: '操作',
      sortable: false,
      width: realm ? 124 : 216,
      mobileRole: 'actions',
      render: (_, service) => {
        if (managedRelay(service.id))
          return (
            <Link
              className="text-(length:--text-xs) font-medium text-accent hover:underline"
              to={relayRoutePath(service.id)}
            >
              管理中转线路
            </Link>
          );
        const group = `${actionId}-${service.id}`;
        const menuTrigger = () =>
          document.getElementById(group)?.querySelector<HTMLElement>('[aria-haspopup="menu"]') ??
          null;
        const info = relayOptions(service);
        const grants = service.shared_users ? grantsPath?.(service.id) : undefined;
        return (
          <div
            id={group}
            className="flex flex-wrap items-center gap-2"
            role="group"
            aria-label={`${service.name} 的操作`}
          >
            {!realm && grants ? (
              <Link
                to={grants}
                aria-label={`查看 ${service.name} 的客户授权`}
                className="inline-flex min-h-(--control-height-sm) items-center text-(length:--text-sm) font-medium text-(--accent-strong) hover:underline"
              >
                客户授权
              </Link>
            ) : (
              !realm && (
                <Button
                  variant="ghost"
                  size="sm"
                  aria-label={`查看 ${service.name} 的连接信息`}
                  disabled={service.shared_users || !canReveal || service.pending_delete}
                  onClick={(event) => onReveal(service.id, event.currentTarget)}
                >
                  连接信息
                </Button>
              )
            )}
            <DropdownMenu
              label="更多"
              items={[
                {
                  label: realm ? '编辑转发规则' : '编辑服务',
                  icon: <Pencil size={16} aria-hidden="true" />,
                  disabled: disabled || service.pending_delete,
                  onSelect: () => onEdit(service, menuTrigger()),
                },
                ...(!realm
                  ? [
                      {
                        label: info.relays.length > 0 ? '管理关联中转' : '添加中转',
                        icon: <Waypoints size={16} aria-hidden="true" />,
                        disabled:
                          (info.relays.length === 0 && !info.enabled) || service.pending_delete,
                        onSelect: () =>
                          info.relays.length > 0
                            ? info.onInspect(menuTrigger())
                            : info.onAdd(menuTrigger()),
                      },
                      {
                        label: '更换凭证',
                        icon: <KeyRound size={16} aria-hidden="true" />,
                        disabled: service.shared_users || !canRotate || service.pending_delete,
                        onSelect: () => onRotate(service, menuTrigger()),
                      },
                    ]
                  : []),
                {
                  label: service.pending_delete ? '撤销删除' : '标记删除',
                  icon: service.pending_delete ? (
                    <Undo2 size={16} aria-hidden="true" />
                  ) : (
                    <Trash2 size={16} aria-hidden="true" />
                  ),
                  disabled,
                  destructive: !service.pending_delete,
                  separatorBefore: true,
                  onSelect: () => onPatch(service, { pending_delete: !service.pending_delete }),
                },
              ]}
            />
          </div>
        );
      },
    },
  ];

  return (
    <DataTable
      rows={services.map((service) => ({ ...service }))}
      rowKey="id"
      caption={realm ? '手动转发规则' : '代理服务'}
      emptyMessage={realm ? '尚无手动转发规则' : '尚无代理服务'}
      emptyState={{ variant: 'unconfigured', headingLevel: 3 }}
      columns={columns}
    />
  );
}

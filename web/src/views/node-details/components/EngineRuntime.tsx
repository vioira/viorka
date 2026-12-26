import { Play, ScanSearch, Square } from 'lucide-react';
import { useRef, useState } from 'react';
import { Link } from 'react-router';
import { serviceMeterLabels } from '@/api/agent-health';
import type { Session } from '@/api/auth';
import {
  canOperateEngine,
  type EngineDraft,
  type EngineRecord,
  engineAction,
  engineRuntimeStatus,
  engineStoppedUnexpectedly,
  engineSyncError,
  hasQuotaPause,
  type NodeEngineCatalog,
  type OutboundIPMode,
} from '@/api/engines';
import { type EngineRecoveryState, nodeTime } from '@/api/nodes';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { DropdownMenu } from '@/components/arc/dropdown-menu/dropdown-menu';
import { RadioGroup } from '@/components/arc/radio-group/radio-group';
import { formatSoftwareVersion } from '@/utils/software-version';
import EngineConfigurationViewer from './EngineConfigurationViewer';
import EngineOperation from './EngineOperation';
import EngineOutboundIPMode from './EngineOutboundIPMode';
import EngineOwnershipHelp from './EngineOwnershipHelp';
import EnginePresence from './EnginePresence';
import EngineRecovery from './EngineRecovery';
import EngineVersionOperation from './EngineVersionOperation';
import { engineUninstallBlock, ServiceGrantLinks, serviceRemovalBlock } from './ServiceRemoval';
import SingboxMeteringControl from './SingboxMeteringControl';
import { singboxMeteringUnavailable } from './SingboxMeteringHelp';

const pauseReasons: Record<string, string> = {
  member_disabled: '账号已禁用，请核对账号状态',
  expired: '额度已到期，请核对有效期',
  exhausted: '流量已用尽，请调整额度或等待下个账期',
  listener_meter_waiting: '等待本次分配的首次有效计量',
  listener_meter_stale: '计量已过期，请检查节点连接和本账期读数',
  permission_denied: serviceMeterLabels.permission_denied,
  unsupported: serviceMeterLabels.unsupported,
  table_error: serviceMeterLabels.table_error,
  resuming: '保护条件已解除，等待节点同步',
};

function runtimeTone(engine: EngineRecord, online: boolean): BadgeTone {
  if (engine.last_error === 'engine_external') return 'warning';
  if (!online) return 'neutral';
  if (
    engine.quota_admission_state === 'error' ||
    engine.status === 'degraded' ||
    engineStoppedUnexpectedly(engine)
  )
    return 'danger';
  if (hasQuotaPause(engine)) return 'warning';
  return engine.status === 'running' ? 'success' : 'neutral';
}

function QuotaPauses({ engine, admin }: { engine: EngineRecord; admin: boolean }) {
  const services = new Map(engine.published_draft?.services.map((s) => [s.id, s.name]));
  const groups = new Map<string, string[]>();
  for (const [id, reason] of Object.entries(engine.quota_pauses ?? {})) {
    const names = groups.get(reason) ?? [];
    names.push(services.get(id) || id);
    groups.set(reason, names);
  }
  return (
    <div className="space-y-1 border-t border-border-subtle pt-2 text-(length:--text-sm) text-text-secondary wrap-anywhere">
      <ul aria-label="配额保护涉及的入口" className="space-y-1">
        {Boolean(engine.quota_shared_paused) && (
          <li>
            已暂停{' '}
            <span className="font-medium text-foreground tabular-nums">
              {engine.quota_shared_paused}
            </span>{' '}
            个共享授权
          </li>
        )}
        {Array.from(groups, ([reason, names]) => (
          <li key={reason}>
            <span className="font-medium text-foreground">{names.join('、')}</span>{' '}
            {pauseReasons[reason] ?? '请检查用户额度和服务计量'}
          </li>
        ))}
      </ul>
      <div className="flex flex-wrap gap-x-3 gap-y-1">
        <span>
          {engine.quota_admission_state === 'error'
            ? engineSyncError(engine.quota_admission_error ?? 'engine_admission_unavailable')
            : engine.quota_admission_state === 'publication_required'
              ? '旧版本已移除入口。请在维护时段重新发布服务，发布可能中断现有连接。'
              : engine.quota_admission_state === 'meter_pending'
                ? '节点未能读取暂停时的流量，请检查计量健康。'
                : engine.quota_admission_state === 'cleanup_pending'
                  ? '节点将重试清理，请检查连接管理权限和计量健康。'
                  : engine.run_intent === 'stopped'
                    ? '保护解除并同步后，仍需手动启动引擎。'
                    : engine.quota_admission_state === 'blocked'
                      ? '额度恢复并经节点确认后，原凭据可继续使用。'
                      : '保护解除后，将按原运行设置恢复入口。'}
        </span>
        {admin && (
          <Link
            className="text-accent-strong underline focus-visible:underline"
            to={`/nodes/${encodeURIComponent(engine.node_id)}?tab=health#meter-health`}
          >
            查看计量健康
          </Link>
        )}
      </div>
    </div>
  );
}

export default function EngineRuntime({
  engine,
  catalog,
  session,
  online,
  readOnly = false,
  restricted = false,
  recoveryState,
  dirty,
  canEdit,
  draft = engine.draft,
  onOutboundIPModeChange,
  active = true,
  refresh,
}: {
  engine: EngineRecord;
  catalog?: NodeEngineCatalog;
  session: Session;
  online: boolean;
  readOnly?: boolean;
  restricted?: boolean;
  recoveryState: EngineRecoveryState;
  dirty: boolean;
  canEdit: boolean;
  draft?: EngineDraft;
  onOutboundIPModeChange?: (mode: OutboundIPMode) => void;
  active?: boolean;
  refresh: () => Promise<void>;
}) {
  const menu = useRef<HTMLDivElement | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const [serviceChoice, setServiceChoice] = useState('keep');
  const disabled = !online || !canEdit || dirty || !canOperateEngine(engine);
  const keepStopped =
    engine.status === 'stopped' && engine.quota_paused && engine.run_intent === 'running';
  const stop = engine.status === 'running' || keepStopped;
  const startBlocked = !stop && engine.quota_paused;
  const upgradeBlock =
    engine.published_revision > engine.observed_revision
      ? '等节点确认发布配置后再升级。'
      : engine.singbox_metering && !engine.singbox_users_capable
        ? singboxMeteringUnavailable
        : '';
  const inspectDisabled =
    restricted ||
    !online ||
    session.user.role === 'viewer' ||
    engine.ownership !== 'managed' ||
    engine.sync_state === 'syncing' ||
    engine.reenrollment_check === 'unsupported';
  const needsInspection =
    engine.last_error === 'engine_external' ||
    (!canOperateEngine(engine) && engine.status !== 'not_installed');
  const hasMeteringSettings =
    !restricted &&
    !readOnly &&
    engine.name === 'sing-box' &&
    engine.ownership === 'managed' &&
    engine.status !== 'not_installed';
  const hasOutboundSettings =
    (engine.name === 'sing-box' || engine.name === 'xray') &&
    engine.ownership === 'managed' &&
    engine.status !== 'not_installed' &&
    engine.last_error !== 'engine_external';
  const hasSettings = hasMeteringSettings || hasOutboundSettings;
  const canViewPresence =
    !readOnly &&
    active &&
    session.user.role === 'admin' &&
    engine.ownership === 'managed' &&
    !engine.reenrollment_check &&
    engine.last_error !== 'engine_external' &&
    (engine.status === 'running' || engine.status === 'degraded') &&
    !!engine.published_draft &&
    engine.published_revision > 0 &&
    engine.published_revision === engine.observed_revision;
  const actions = [
    {
      title: '核对引擎',
      operation: 'engine.inspect',
      description: '核对节点实际运行状态，不会将未知配置标记为应用成功。',
      disabled: inspectDisabled,
    },
    {
      title: '恢复上一配置',
      operation: 'engine.apply',
      description:
        '恢复上一份成功的服务设置并沿用当前有效凭证；协议引用仍继承当前共享参数。可能影响全部服务，已删除服务不能复活。',
      options: { restore_previous: true },
      disabled: disabled || restricted,
    },
    {
      title: '卸载引擎',
      operation: 'engine.uninstall',
      description: `停止并卸载 Viorka 托管的 ${engine.name} 及其系统服务。现有连接将中断，卸载成功后订阅中的对应服务将失效。`,
      disabled: disabled || session.user.role !== 'admin',
    },
  ];
  const action = actions.find((item) => item.title === selected);
  const uninstall = action?.operation === 'engine.uninstall';
  const uninstallBlock = uninstall ? engineUninstallBlock(engine) : '';
  const blockedServices = uninstallBlock
    ? engine.draft.services.filter((service) =>
        serviceRemovalBlock(engine, service.id, 'uninstall'),
      )
    : [];

  function focusMenu() {
    menu.current?.querySelector<HTMLElement>('button')?.focus();
  }

  return (
    <section aria-label={`${engine.name} 运行时`} className="p-3.5 space-y-2 bg-surface">
      <div className="flex flex-wrap items-center justify-between gap-3">
        {/* Left: Identity & Badges */}
        <div className="flex flex-wrap items-center gap-2.5 min-w-0">
          <h2 className="text-(length:--text-base) font-medium tracking-tight">{engine.name}</h2>

          <Badge size="sm" dot tone={runtimeTone(engine, online && !readOnly)} aria-live="polite">
            {readOnly ? '历史记录' : engineRuntimeStatus(engine, online)}
          </Badge>

          <span className="px-1.5 py-0.5 rounded bg-surface-raised font-mono text-(length:--text-xs) text-text-secondary border-[1px] border-border tabular-nums">
            {formatSoftwareVersion(engine.version) || '版本未确认'}
          </span>

          <span className="flex flex-wrap items-center gap-x-3 gap-y-1 text-(length:--text-xs) text-text-secondary">
            <span>
              {engine.ownership !== 'managed'
                ? '第三方实例，只读'
                : engine.last_error === 'engine_external' || !engine.observed_at
                  ? '托管归属待确认'
                  : 'Viorka 托管'}
            </span>
            <span className="tabular-nums text-text-muted">
              上次确认：{nodeTime(engine.observed_at)}
            </span>
          </span>
        </div>

        {engine.reenrollment_check === 'failed' && engine.last_error && (
          <span className="text-(length:--text-xs) text-text-secondary">
            {engineSyncError(engine.last_error)}
          </span>
        )}
        {engine.reenrollment_check === 'mismatch' && session.user.role !== 'viewer' && (
          <Link
            className="text-(length:--text-sm) underline"
            to={`/subscriptions/recovery?engine=${encodeURIComponent(engine.id)}`}
          >
            查看配置差异
          </Link>
        )}

        {/* Right: Actions */}
        <div className="flex flex-wrap items-center gap-2">
          {canViewPresence && <EnginePresence engine={engine} online={online} />}
          {needsInspection ? (
            <EngineOperation
              title="核对引擎"
              icon={ScanSearch}
              description="核对节点上的引擎归属与运行状态。"
              disabled={inspectDisabled}
              run={(key) => engineAction(engine, 'engine.inspect', key, session)}
              onDone={refresh}
            />
          ) : engine.status === 'not_installed' ? (
            <EngineVersionOperation
              name={engine.name}
              nodeId={engine.node_id}
              session={session}
              title="安装引擎"
              catalog={catalog}
              disabled={
                restricted ||
                !online ||
                session.user.role !== 'admin' ||
                engine.ownership !== 'managed' ||
                engine.sync_state === 'syncing' ||
                engine.last_error === 'engine_external'
              }
              capable={engine.singbox_users_capable === true}
              run={(key, version, metering) =>
                engineAction(engine, 'engine.install', key, session, {
                  version,
                  singbox_metering: metering,
                })
              }
              onDone={refresh}
            />
          ) : (
            <EngineOperation
              key={keepStopped ? 'keep-stopped' : stop ? 'stop' : 'start'}
              title={keepStopped ? '保持停止' : stop ? '停止引擎' : '启动引擎'}
              icon={stop ? Square : Play}
              variant={stop ? 'secondary' : 'primary'}
              confirmVariant={stop ? 'danger' : 'primary'}
              description={
                keepStopped
                  ? '确认后，配额保护解除或节点重启时也不会自动恢复任何入口。'
                  : stop
                    ? '停止会中断全部连接。后续应用配置或节点重启时，引擎仍将保持停止。'
                    : '启动引擎并恢复运行设置。受配额保护的入口仍将暂停。'
              }
              disabled={disabled || (restricted && !stop) || !!startBlocked}
              disabledReason={
                startBlocked ? '全部入口受配额保护，请等保护解除并同步后再启动。' : undefined
              }
              run={(key) =>
                engineAction(engine, stop ? 'engine.stop' : 'engine.start', key, session)
              }
              onDone={refresh}
            />
          )}
          {session.user.role === 'admin' &&
            !needsInspection &&
            engine.status !== 'not_installed' && (
              <EngineVersionOperation
                key={engine.version}
                name={engine.name}
                nodeId={engine.node_id}
                session={session}
                catalog={catalog}
                installed={engine.version}
                running={engine.status === 'running'}
                title="升级引擎"
                disabled={disabled || restricted}
                disabledReason={upgradeBlock}
                run={(key, version) =>
                  engineAction(engine, 'engine.upgrade', key, session, { version })
                }
                onDone={refresh}
              />
            )}
          {session.user.role === 'admin' &&
            !readOnly &&
            recoveryState !== 'unsupported' &&
            engine.recovery_slot_available && (
              <EngineRecovery
                node={engine.node_id}
                name={engine.name}
                session={session}
                online={recoveryState === 'ready'}
                disabled={dirty}
                refresh={refresh}
              />
            )}
          {session.user.role === 'admin' && engine.last_error === 'engine_external' && (
            <EngineOwnershipHelp name={engine.name} id={engine.id} />
          )}
          {/* Keep the viewer mounted while inspect changes the engine state. */}
          <div ref={menu}>
            <EngineConfigurationViewer
              engine={engine}
              session={session}
              online={online && !restricted}
              returnFocus={focusMenu}
              renderTrigger={(read, readDisabled) =>
                hasSettings || (!needsInspection && engine.status !== 'not_installed') ? (
                  <DropdownMenu
                    label="更多操作"
                    items={[
                      ...(hasMeteringSettings
                        ? [
                            {
                              label: '共享开户与按用户计量',
                              onSelect: () => setSelected('metering'),
                            },
                          ]
                        : []),
                      ...(hasOutboundSettings
                        ? [{ label: '出站 IP 模式', onSelect: () => setSelected('outbound') }]
                        : []),
                      ...(needsInspection
                        ? []
                        : [
                            {
                              label: '查看运行配置',
                              separatorBefore: hasSettings,
                              disabled: readDisabled,
                              onSelect: read,
                            },
                            ...actions.map((item) => ({
                              label: item.title,
                              disabled: item.disabled,
                              destructive: item.operation === 'engine.uninstall',
                              onSelect: () => {
                                setServiceChoice('keep');
                                setSelected(item.title);
                              },
                            })),
                          ]),
                    ]}
                  />
                ) : null
              }
            />
          </div>
        </div>
      </div>

      {!readOnly && hasQuotaPause(engine) && (
        <QuotaPauses engine={engine} admin={session.user.role === 'admin'} />
      )}

      {hasOutboundSettings && (
        <EngineOutboundIPMode
          engine={engine}
          draft={draft}
          open={active && selected === 'outbound'}
          onClose={() => setSelected(null)}
          onChange={canEdit ? onOutboundIPModeChange : undefined}
          returnFocus={focusMenu}
        />
      )}

      {hasMeteringSettings && (
        <Dialog
          open={selected === 'metering'}
          onOpenChange={(open) => {
            if (!open) setSelected(null);
          }}
        >
          <DialogContent
            title="共享开户与按用户计量"
            aria-describedby={undefined}
            onCloseAutoFocus={(event) => {
              event.preventDefault();
              focusMenu();
            }}
          >
            <SingboxMeteringControl
              engine={engine}
              session={session}
              online={online}
              dirty={dirty}
              refresh={refresh}
            />
          </DialogContent>
        </Dialog>
      )}

      {action && (
        <EngineOperation
          key={action.title}
          title={action.title}
          description={uninstallBlock || action.description}
          confirmVariant={uninstall ? 'danger' : 'primary'}
          confirmDisabled={Boolean(uninstallBlock)}
          disabled={action.disabled}
          returnFocus={focusMenu}
          open
          onOpenChange={(open) => {
            if (!open) setSelected(null);
          }}
          reviewTarget={action.operation === 'engine.apply' ? { engine, restore: true } : undefined}
          run={(key, snapshot) =>
            engineAction(
              engine,
              action.operation,
              key,
              session,
              uninstall
                ? { delete_services: serviceChoice === 'delete' }
                : { ...action.options, impact_snapshot: snapshot },
            )
          }
          onDone={refresh}
        >
          {blockedServices.length > 0
            ? () => (
                <ServiceGrantLinks
                  engine={engine}
                  services={blockedServices}
                  admin={session.user.role === 'admin'}
                />
              )
            : uninstall && !uninstallBlock && engine.draft.services.length > 0
              ? (locked) => (
                  <fieldset disabled={locked} className="min-w-0">
                    <RadioGroup
                      label={`关联服务（${engine.draft.services.length} 项）`}
                      value={serviceChoice}
                      onValueChange={setServiceChoice}
                      options={[
                        {
                          value: 'keep',
                          label: '保留服务',
                          description: '保留服务配置和凭证，重装后需重新发布配置并分配订阅。',
                        },
                        {
                          value: 'delete',
                          label: '删除全部关联服务',
                          description: '卸载成功后删除服务配置和凭证，无法撤销。',
                        },
                      ]}
                    />
                  </fieldset>
                )
              : undefined}
        </EngineOperation>
      )}
    </section>
  );
}

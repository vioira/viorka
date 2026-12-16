import { Play, ScanSearch, Square } from 'lucide-react';
import { useRef, useState } from 'react';
import { Link } from 'react-router';
import type { Session } from '@/api/auth';
import {
  canOperateEngine,
  type EngineDraft,
  type EngineRecord,
  engineAction,
  engineRuntimeStatus,
  engineSyncError,
  type NodeEngineCatalog,
  type OutboundIPMode,
} from '@/api/engines';
import { type EngineRecoveryState, nodeTime } from '@/api/nodes';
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
import SingboxMeteringControl from './SingboxMeteringControl';
import { singboxMeteringUnavailable } from './SingboxMeteringHelp';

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
      description: '停止并移除 Viorka 托管的引擎及系统服务，全部关联服务将中断。',
      disabled: disabled || session.user.role !== 'admin',
    },
  ];
  const action = actions.find((item) => item.title === selected);

  function focusMenu() {
    menu.current?.querySelector<HTMLElement>('button')?.focus();
  }

  return (
    <section aria-label={`${engine.name} 运行时`} className="p-3.5 space-y-2 bg-surface">
      <div className="flex flex-wrap items-center justify-between gap-3">
        {/* Left: Identity & Badges */}
        <div className="flex flex-wrap items-center gap-2.5 min-w-0">
          <h2 className="text-(length:--text-base) font-medium tracking-tight">{engine.name}</h2>

          <span
            className={`inline-flex items-center gap-1.5 px-2 py-0.5 rounded-full text-(length:--text-xs) font-medium border-[1px] ${
              engine.last_error === 'engine_external'
                ? 'bg-surface-raised text-warning border-warning'
                : online && engine.status === 'running'
                  ? 'bg-surface-raised text-success border-success/30'
                  : engine.status === 'degraded'
                    ? 'bg-surface-raised text-danger border-danger/30'
                    : 'bg-surface-raised text-text-muted border-border'
            }`}
          >
            <span
              className={`w-1.5 h-1.5 rounded-full ${
                engine.last_error === 'engine_external'
                  ? 'bg-warning'
                  : online && engine.status === 'running'
                    ? 'bg-success'
                    : engine.status === 'degraded'
                      ? 'bg-danger'
                      : 'bg-text-muted'
              }`}
            />
            <span aria-live="polite">
              {readOnly ? '历史记录' : engineRuntimeStatus(engine, online)}
            </span>
          </span>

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
              title={engine.status === 'running' ? '停止引擎' : '启动引擎'}
              icon={engine.status === 'running' ? Square : Play}
              variant={engine.status === 'running' ? 'secondary' : 'primary'}
              description={`此操作影响 ${engine.draft.services.length} 项服务。停止会中断全部连接，并在后续应用配置及节点重启后保持停止；启动才会恢复运行意愿。`}
              disabled={disabled || (restricted && engine.status !== 'running')}
              run={(key) =>
                engineAction(
                  engine,
                  engine.status === 'running' ? 'engine.stop' : 'engine.start',
                  key,
                  session,
                )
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
          description={action.description}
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
              action.operation === 'engine.uninstall'
                ? { delete_services: serviceChoice === 'delete' }
                : { ...action.options, impact_snapshot: snapshot },
            )
          }
          onDone={refresh}
        >
          {action.operation === 'engine.uninstall' && engine.draft.services.length > 0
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
                        description: '保留配置和凭证，重新安装后应用配置即可恢复。',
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

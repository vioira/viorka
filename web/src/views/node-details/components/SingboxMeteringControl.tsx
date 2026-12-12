import { useId, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { canOperateEngine, type EngineRecord, engineAction, engineSyncError } from '@/api/engines';
import { Switch } from '@/components/arc/switch/switch';
import EngineOperation from './EngineOperation';
import { engineDraftChanges } from './engine-draft-diff';
import SingboxMeteringHelp, {
  singboxMeteringCheck,
  singboxMeteringUnavailable,
  useSingboxMeteringRecheck,
} from './SingboxMeteringHelp';

export function singboxMeteringBlock(engine: EngineRecord, online: boolean, dirty: boolean) {
  if (!online) return '等节点恢复在线后再修改。';
  if (!engine.singbox_users_capable) return singboxMeteringUnavailable;
  if (engine.sync_error === 'engine_meter_counters_remaining') {
    return engineSyncError(engine.sync_error);
  }
  if (
    !canOperateEngine(engine) ||
    engine.active_task_state ||
    engine.sync_state === 'pending' ||
    engine.published_revision > engine.observed_revision
  ) {
    return '等节点确认当前配置和任务后再修改。';
  }
  if (engine.sync_state === 'failed') return '先重试当前配置的同步，等节点确认后再修改。';
  if (dirty || engineDraftChanges(engine.id, engine.draft, engine.published_draft).length > 0) {
    return '先保存并发布草稿，或撤销未发布的更改。';
  }
  if (engine.singbox_metering) {
    if (
      engine.published_draft?.services.some((service) => service.shared_users && service.enabled)
    ) {
      return '先撤销个人授权并等待尾量结算，再停用并发布共享入口。';
    }
    if (engine.singbox_metering_drained !== true) {
      return '关闭前需确认全部授权已撤销，尾量已结算。';
    }
  }
  return '';
}

export default function SingboxMeteringControl({
  engine,
  session,
  online,
  dirty,
  refresh,
}: {
  engine: EngineRecord;
  session: Session;
  online: boolean;
  dirty: boolean;
  refresh: () => Promise<void>;
}) {
  const helpId = useId();
  const scopeId = useId();
  const trigger = useRef<HTMLButtonElement>(null);
  const fallbackFocus = useRef<HTMLDivElement>(null);
  const [next, setNext] = useState<boolean | null>(null);
  const { checking, recheck } = useSingboxMeteringRecheck(engine.node_id, session, refresh);
  const canManage = session.user.role === 'admin';
  const enabled = engine.singbox_metering === true;
  const blocked = singboxMeteringBlock(engine, online, dirty);
  const unconfirmed = !online || engine.reenrollment_check || engine.status === 'unknown';
  const status = unconfirmed ? '状态待确认' : enabled ? '已启用' : '未启用';
  const enabledServices = engine.published_draft?.services.filter((service) => service.enabled);
  const effect =
    !unconfirmed && engine.status === 'running' && enabledServices
      ? `切换将重启此 sing-box 实例，中断全部 ${enabledServices.length} 项已启用服务的现有连接。`
      : '运行中切换将重启此 sing-box 实例并中断全部现有连接；已停止则保持停止。';

  return (
    <div
      ref={fallbackFocus}
      tabIndex={-1}
      className="flex min-w-0 flex-wrap items-start gap-x-4 gap-y-2"
    >
      {canManage ? (
        <Switch
          ref={trigger}
          label="共享开户与按用户计量"
          checked={enabled}
          disabled={checking || Boolean(blocked)}
          aria-describedby={`${helpId} ${scopeId}`}
          onCheckedChange={setNext}
        />
      ) : (
        <span className="text-(length:--text-sm) font-medium">共享开户与按用户计量</span>
      )}
      <div id={helpId} aria-live="polite" className="min-w-0 space-y-1 text-(length:--text-xs)">
        <p className="text-text-secondary">{status}</p>
        {canManage && blocked && <p className="text-text-secondary wrap-anywhere">{blocked}</p>}
      </div>
      <div id={scopeId} className="w-full space-y-1 text-(length:--text-sm) text-text-secondary">
        <p>启用后，新建共享入口可按用户分配独立凭据并分别计量，已有入口不受影响。</p>
        <p>{effect}</p>
      </div>
      {canManage && (blocked === singboxMeteringUnavailable || checking) && (
        <div className="w-full">
          <SingboxMeteringHelp checking={checking} disabled={!online} recheck={recheck} />
        </div>
      )}
      {next !== null && (
        <EngineOperation
          title={next ? '启用共享开户与计量' : '关闭共享开户与计量'}
          description={
            next
              ? `${singboxMeteringCheck}${effect}`
              : `已停用的共享入口将保留端口预留，计量规则会在结算后清理。${effect}`
          }
          disabled={checking || Boolean(blocked) || enabled === next}
          confirmVariant={next ? 'primary' : 'danger'}
          open
          onOpenChange={(open) => {
            if (!open) setNext(null);
          }}
          returnFocus={() => {
            if (trigger.current && !trigger.current.disabled) trigger.current.focus();
            else fallbackFocus.current?.focus();
          }}
          reviewTarget={{ engine }}
          run={(key, snapshot) =>
            engineAction(engine, 'engine.apply', key, session, {
              impact_snapshot: snapshot,
              singbox_metering: next,
            })
          }
          onDone={refresh}
        />
      )}
    </div>
  );
}

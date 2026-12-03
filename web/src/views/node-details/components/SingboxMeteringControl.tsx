import { useId, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { canOperateEngine, type EngineRecord, engineAction } from '@/api/engines';
import { Switch } from '@/components/arc/switch/switch';
import EngineOperation from './EngineOperation';
import { engineDraftChanges } from './engine-draft-diff';

export function singboxMeteringBlock(engine: EngineRecord, online: boolean, dirty: boolean) {
  if (!online) return '等节点恢复在线后再修改。';
  if (!engine.singbox_users_capable) return '此 Agent 未声明 sing-box 共享开户能力。';
  if (
    !canOperateEngine(engine) ||
    engine.active_task_state ||
    engine.sync_state === 'pending' ||
    engine.published_revision > engine.observed_revision
  ) {
    return '等节点确认当前配置和任务后再修改。';
  }
  if (engine.sync_state === 'failed') return '先重试当前配置的同步，等节点确认后再修改。';
  if (dirty || engineDraftChanges(engine.draft, engine.published_draft).length > 0) {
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
  const trigger = useRef<HTMLButtonElement>(null);
  const fallbackFocus = useRef<HTMLDivElement>(null);
  const [next, setNext] = useState<boolean | null>(null);
  const canManage = session.user.role === 'admin';
  const enabled = engine.singbox_metering === true;
  const blocked = singboxMeteringBlock(engine, online, dirty);
  const unconfirmed = !online || engine.reenrollment_check || engine.status === 'unknown';
  const status = unconfirmed ? '状态待确认' : enabled ? '已启用' : '未启用';
  const running = engine.published_draft?.services.filter((service) => service.enabled).length ?? 0;
  const effect =
    engine.status === 'running'
      ? `当前 sing-box 实例将重启，影响 ${running} 项已启用服务，现有连接会中断。`
      : '将应用当前引擎配置，已停止的引擎保持停止。';

  return (
    <div
      ref={fallbackFocus}
      tabIndex={-1}
      className="flex min-w-0 flex-wrap items-start gap-x-4 gap-y-2 border-t border-border pt-3"
    >
      {canManage ? (
        <Switch
          ref={trigger}
          label="共享开户与按用户计量"
          checked={enabled}
          disabled={Boolean(blocked)}
          aria-describedby={helpId}
          onCheckedChange={setNext}
        />
      ) : (
        <span className="text-(length:--text-sm) font-medium">共享开户与按用户计量</span>
      )}
      <div id={helpId} aria-live="polite" className="min-w-0 space-y-1 text-(length:--text-xs)">
        <span className="text-text-secondary">{status}</span>
        {canManage && blocked && <p className="text-text-secondary wrap-anywhere">{blocked}</p>}
      </div>
      {next !== null && (
        <EngineOperation
          title={next ? '启用共享开户与计量' : '关闭共享开户与计量'}
          description={
            next
              ? `节点将检查 nftables、连接跟踪和打标权限。${effect}`
              : `已停用的共享入口将保留端口预留，计量规则会在结算后清理。${effect}`
          }
          disabled={Boolean(blocked) || enabled === next}
          confirmVariant={next ? 'primary' : 'danger'}
          open
          onOpenChange={(open) => {
            if (!open) setNext(null);
          }}
          returnFocus={() => {
            if (trigger.current && !trigger.current.disabled) trigger.current.focus();
            else fallbackFocus.current?.focus();
          }}
          run={(key) =>
            engineAction(engine, 'engine.apply', key, session, { singbox_metering: next })
          }
          onDone={refresh}
        />
      )}
    </div>
  );
}

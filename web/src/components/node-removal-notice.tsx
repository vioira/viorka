import { useId } from 'react';
import { Checkbox } from '@/components/arc/checkbox/checkbox';

export function NodeRemovalNotice({
  allowOffline,
  stale,
  checked,
  disabled,
  onChange,
}: {
  allowOffline: boolean;
  stale: boolean;
  checked: boolean;
  disabled: boolean;
  onChange: (checked: boolean) => void;
}) {
  const risk = useId();
  return (
    <div className="space-y-2 text-(length:--text-xs) text-text-secondary">
      <p>
        面板将移除节点和托管服务，删除注册令牌、Agent
        凭据、端口映射、任务及监控历史。相关服务和中转入口也将从订阅中移除。审计记录保留，远端服务不会停止。
      </p>
      {stale ? (
        <p>节点状态已变化，请关闭弹窗并核对连接状态。</p>
      ) : allowOffline ? (
        <>
          <Checkbox
            label="一并清理服务依赖和未完成任务"
            className="data-[state=unchecked]:[&>span]:border-text-muted!"
            aria-describedby={risk}
            checked={checked}
            disabled={disabled}
            onCheckedChange={(value) => onChange(value === true)}
          />
          <p id={risk}>
            仅在节点不再使用时勾选。面板还会移除第三方引擎记录、共享服务授权和以该节点为入口的中转线路，无需等待
            Agent 确认。
          </p>
        </>
      ) : (
        <p>存在未完成任务或配置依赖的节点将被跳过。</p>
      )}
    </div>
  );
}

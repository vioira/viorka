import { ChevronDown, ChevronUp } from 'lucide-react';
import { useId, useState } from 'react';
import type { AgentHeaderPolicy } from '@/api/agent-user-agent';
import { Button } from '@/components/arc/button/button';

const deliveries = {
  '': '尚未连接',
  pending: '等待确认',
  applied: '已保存配置',
  failed: '保存失败',
  stale: '版本冲突',
  unsupported: '需升级 Agent',
};

export default function AgentHeaderStatus({ policy }: { policy: AgentHeaderPolicy }) {
  const [expanded, setExpanded] = useState(false);
  const listId = useId();
  const { stats, phase, requests } = policy;
  const counts =
    phase === 'stable'
      ? (['total', 'current', 'mismatch', 'unseen'] as const)
      : (['current', 'secondary', 'mismatch', 'unseen'] as const);
  const matches = {
    total: '已注册',
    current: '当前 UA',
    secondary: phase === 'prepared' ? '待切换 UA' : '旧 UA',
    mismatch: '不匹配',
    unseen: '未验证',
  };
  const Toggle = expanded ? ChevronUp : ChevronDown;
  return (
    <div className="min-w-0 space-y-3">
      <dl className="grid grid-cols-2 gap-4 sm:grid-cols-4">
        {counts.map((key) => (
          <div key={key}>
            <dt className="text-(length:--text-sm) text-text-secondary">{matches[key]}</dt>
            <dd className="mt-1 text-(length:--text-lg) font-medium tabular-nums">{stats[key]}</dd>
          </div>
        ))}
      </dl>
      <p className="text-(length:--text-sm) text-text-secondary tabular-nums">
        共 {stats.total} 个已注册节点，按最近一次通过认证的 WSS 握手统计。{stats.unsupported}{' '}
        个不支持自动下发，{stats.failed} 个未能应用配置。切换前请刷新核对。
      </p>
      {requests.http + requests.wss > 0 && (
        <p className="text-(length:--text-sm) text-text-secondary tabular-nums">
          当前策略下，{requests.http} 次 HTTP 请求中有 {requests.http_mismatch} 次 UA 不匹配，
          {requests.wss} 次 WSS 握手中有 {requests.wss_mismatch}{' '}
          次不匹配。含未认证请求，面板重启后清零。
        </p>
      )}
      {stats.attention.length > 0 && (
        <>
          <Button
            size="sm"
            variant="secondary"
            aria-controls={listId}
            aria-expanded={expanded}
            onClick={() => setExpanded((open) => !open)}
          >
            <Toggle size={16} aria-hidden="true" />
            {expanded ? '收起节点' : '查看待确认节点'}
          </Button>
          <div id={listId} hidden={!expanded}>
            <ul className="max-h-64 divide-y-[1px] divide-border overflow-y-auto text-(length:--text-sm)">
              {stats.attention.map((node) => (
                <li
                  key={node.id}
                  className="flex flex-wrap items-center justify-between gap-x-4 gap-y-1 py-2"
                >
                  <span className="min-w-0 wrap-anywhere">{node.name}</span>
                  <span className="text-text-secondary">
                    {matches[node.match]}，{deliveries[node.delivery]}
                    {node.checked_at && (
                      <time className="ml-2 tabular-nums" dateTime={node.checked_at}>
                        {new Date(node.checked_at).toLocaleString()}
                      </time>
                    )}
                  </span>
                </li>
              ))}
            </ul>
            {stats.attention.length === 50 && (
              <p className="text-text-secondary">最多显示 50 个待确认节点。</p>
            )}
          </div>
        </>
      )}
    </div>
  );
}

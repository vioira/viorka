import { Check, Copy, Eye, EyeOff, RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  type AgentHeaderEdit,
  type AgentHeaderPolicy,
  type AgentHeaderSecret,
  getAgentHeaderPolicy,
  getAgentHeaderSecret,
  saveAgentHeaderPolicy,
} from '@/api/agent-user-agent';
import type { Session } from '@/api/auth';
import { ApiError } from '@/api/client';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { PasswordField } from '@/components/arc/password-field/password-field';
import InitialSkeleton from '@/components/initial-skeleton';
import { RefreshButton } from '@/components/refresh-button';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { encodeAgentHeader, generateAgentHeader } from '@/utils/agent-user-agent';
import AgentHeaderStatus from './AgentHeaderStatus';
import SettingsSection from './SettingsSection';

const modes = { off: '已关闭', observe: '观察模式', enforce: '强制模式' };

const matchLabels = {
  current: '当前 UA',
  secondary: '待切换 UA',
  mismatch: '不匹配',
  unseen: '未验证',
} as const;

const deliveryLabels = {
  '': '尚未连接',
  pending: '等待确认',
  applied: '已保存配置',
  failed: '保存失败',
  stale: '版本冲突',
  unsupported: '需升级 Agent',
} as const;

function RotationSteps({ policy }: { policy: AgentHeaderPolicy }) {
  const current = !policy.configured
    ? 0
    : policy.mode === 'off'
      ? 0
      : policy.phase === 'prepared'
        ? 1
        : policy.phase === 'rotating'
          ? 2
          : 3;
  const steps = ['配置 UA', '更新规则', '下发节点', '验证收敛'];
  return (
    <ol className="grid gap-3 sm:grid-cols-4" aria-label="User-Agent 轮换步骤">
      {steps.map((label, index) => {
        const done = index < current;
        const active = index === current;
        return (
          <li key={label} className="flex min-w-0 items-start gap-3 sm:block">
            <div className="flex items-center gap-2">
              <span
                className={`grid size-8 shrink-0 place-items-center rounded-full border ${
                  done
                    ? 'border-accent bg-accent text-accent-foreground'
                    : active
                      ? 'border-accent text-(--accent-strong)'
                      : 'border-border text-text-secondary'
                }`}
              >
                {done ? <Check size={16} aria-hidden="true" /> : index + 1}
              </span>
              {index < steps.length - 1 && (
                <span className="hidden h-px flex-1 bg-border sm:block" />
              )}
            </div>
            <div className="pt-1 sm:pt-3">
              <p className="font-medium">{label}</p>
              <p className="mt-1 text-(length:--text-xs) text-text-secondary">
                {done ? '已完成' : active ? '当前步骤' : '等待确认'}
              </p>
            </div>
          </li>
        );
      })}
    </ol>
  );
}

function NodeMatchesDialog({
  policy,
  open,
  onOpenChange,
}: {
  policy: AgentHeaderPolicy;
  open: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const [query, setQuery] = useState('');
  const filtered = useMemo(() => {
    const needle = query.trim().toLocaleLowerCase();
    return policy.stats.attention.filter((node) =>
      `${node.name} ${matchLabels[node.match]} ${deliveryLabels[node.delivery]}`
        .toLocaleLowerCase()
        .includes(needle),
    );
  }, [policy.stats.attention, query]);
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent
        title="节点匹配"
        description="按最近一次通过认证的 WSS 握手统计。未验证节点不会被补成已连接。"
        footer={
          <DialogClose asChild>
            <Button variant="secondary">完成</Button>
          </DialogClose>
        }
      >
        <div className="space-y-4">
          <Input
            label="搜索节点"
            hideLabel
            placeholder="搜索节点名称或匹配状态"
            value={query}
            onChange={(event) => setQuery(event.target.value)}
          />
          <div className="flex flex-wrap items-center gap-2 text-(length:--text-sm) text-text-secondary">
            <Badge tone="success" dot>
              当前 UA {policy.stats.current}
            </Badge>
            <Badge tone="danger" dot>
              不匹配 {policy.stats.mismatch}
            </Badge>
            <Badge tone="neutral" dot>
              未验证 {policy.stats.unseen}
            </Badge>
          </div>
          <ul className="divide-y divide-border border-y border-border" aria-label="节点匹配列表">
            {filtered.map((node) => (
              <li key={node.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
                <div className="min-w-0">
                  <p className="wrap-anywhere font-medium">{node.name}</p>
                  <p className="mt-1 text-(length:--text-xs) text-text-secondary">
                    {deliveryLabels[node.delivery]}
                    {node.checked_at && (
                      <time className="ml-2 tabular-nums" dateTime={node.checked_at}>
                        {new Date(node.checked_at).toLocaleString()}
                      </time>
                    )}
                  </p>
                </div>
                <Badge
                  tone={
                    node.match === 'current'
                      ? 'success'
                      : node.match === 'mismatch'
                        ? 'danger'
                        : 'neutral'
                  }
                >
                  {matchLabels[node.match]}
                </Badge>
              </li>
            ))}
          </ul>
          {filtered.length === 0 && (
            <p className="py-4 text-center text-(length:--text-sm) text-text-secondary">
              没有匹配的节点
            </p>
          )}
          {policy.stats.attention.length === 50 && (
            <p className="text-(length:--text-xs) text-text-secondary">
              最多显示 50 个待确认节点。
            </p>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

function ConfirmHeaderChange({
  label,
  description,
  disabled,
  onConfirm,
}: {
  label: string;
  description: string;
  disabled: boolean;
  onConfirm: () => Promise<boolean>;
}) {
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);
  return (
    <Dialog open={open} onOpenChange={(next) => !saving && setOpen(next)}>
      <DialogTrigger asChild>
        <Button variant="secondary" disabled={disabled}>
          {label}
        </Button>
      </DialogTrigger>
      <DialogContent
        title={label}
        description={description}
        footer={
          <>
            <DialogClose asChild>
              <Button variant="secondary" disabled={saving}>
                取消
              </Button>
            </DialogClose>
            <Button
              variant="danger"
              loading={saving}
              disabled={disabled}
              onClick={async () => {
                setSaving(true);
                const saved = await onConfirm();
                setSaving(false);
                if (saved) setOpen(false);
              }}
            >
              {label}
            </Button>
          </>
        }
      />
    </Dialog>
  );
}

export default function AgentHeaderSettings({ session }: { session: Session }) {
  const [policy, setPolicy] = useState<AgentHeaderPolicy | null>(null);
  const [secret, setSecret] = useState<AgentHeaderSecret | null>(null);
  const [value, setValue] = useState('');
  const [preparing, setPreparing] = useState(false);
  const [pending, setPending] = useState<'load' | 'save' | 'reveal' | 'copy' | null>('load');
  const [conflict, setConflict] = useState(false);
  const [matchesOpen, setMatchesOpen] = useState(false);
  const request = useRef<AbortController | null>(null);
  const [, reportError] = useToastFeedback('error');
  const [, reportSuccess] = useToastFeedback('success');
  const { copy, state, reset } = useCopyFeedback();

  const load = useCallback(async () => {
    const controller = new AbortController();
    request.current?.abort();
    request.current = controller;
    setPending('load');
    setSecret(null);
    setMatchesOpen(false);
    reset();
    try {
      const next = await getAgentHeaderPolicy(controller.signal);
      if (controller.signal.aborted) return;
      setPolicy(next);
      setConflict(false);
      reportError('');
    } catch {
      if (!controller.signal.aborted) reportError('无法读取节点 User-Agent 设置，请重试。');
    } finally {
      if (!controller.signal.aborted) setPending(null);
    }
  }, [reportError, reset]);

  useEffect(() => {
    void load();
    return () => request.current?.abort();
  }, [load]);

  function stale() {
    setSecret(null);
    setMatchesOpen(false);
    setConflict(true);
    reportError('节点 User-Agent 设置已变化，请刷新后核对。');
  }

  async function save(edit: AgentHeaderEdit) {
    if (!policy || pending || conflict) return false;
    if ('value' in edit) {
      try {
        encodeAgentHeader(edit.value);
      } catch (error) {
        reportError(error instanceof Error ? error.message : '请检查 User-Agent 格式。');
        return false;
      }
    }
    setPending('save');
    try {
      const next = await saveAgentHeaderPolicy(session, policy.revision, edit);
      setPolicy(next);
      setValue('');
      setSecret(null);
      setPreparing(false);
      reset();
      reportError('');
      reportSuccess('节点 User-Agent 设置已保存。');
      return true;
    } catch (error) {
      if (error instanceof ApiError && error.status === 409) stale();
      else reportError('未能保存设置，请检查新旧 UA 是否不同并重试。');
      return false;
    } finally {
      setPending(null);
    }
  }

  async function readSecret(action: 'reveal' | 'copy') {
    if (!policy || pending || conflict) return;
    const controller = new AbortController();
    request.current = controller;
    setPending(action);
    try {
      const result = await getAgentHeaderSecret(controller.signal);
      if (controller.signal.aborted) return;
      if (result.revision !== policy.revision) return stale();
      reportError('');
      if (action === 'reveal') setSecret(result);
      else if (!result.cloudflare_rule) reportError('请检查面板公开地址后再复制规则。');
      else if (await copy(result.cloudflare_rule, 'cloudflare', controller.signal))
        reportSuccess('已复制 Cloudflare 规则。');
      else if (!controller.signal.aborted) reportError('复制失败，请允许访问剪贴板后重试。');
    } catch {
      if (!controller.signal.aborted) reportError('读取节点 User-Agent 失败，请重试。');
    } finally {
      if (!controller.signal.aborted) setPending(null);
    }
  }

  const disabled = !!pending || conflict;
  const active = policy && policy.mode !== 'off';
  const Show = secret ? EyeOff : Eye;
  const CopyIcon = state === 'copied' ? Check : Copy;
  const unverified = policy ? policy.stats.total - policy.stats.current : 0;
  const description =
    '全局统一用于节点注册、认证和 WSS 握手。支持此功能的 Agent 会自动保存并重连，旧版需先升级。';
  return (
    <SettingsSection title="节点 User-Agent" description={description}>
      {!policy ? (
        pending ? (
          <InitialSkeleton label="正在读取节点 User-Agent" />
        ) : (
          <Button variant="secondary" onClick={load}>
            重新读取节点设置
          </Button>
        )
      ) : (
        <>
          <RotationSteps policy={policy} />
          <div className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(300px,.82fr)]">
            <div className="min-w-0 space-y-5">
              <div className="flex flex-wrap items-center justify-between gap-3">
                <div>
                  <p className="font-medium">当前策略</p>
                  <p className="mt-1 text-(length:--text-sm) text-text-secondary">
                    {policy.mode === 'observe'
                      ? '记录匹配情况，允许原有连接。'
                      : active
                        ? '仅接受允许的 UA，仍须验证节点身份。'
                        : '不限制节点的 UA。'}
                  </p>
                </div>
                <div className="flex items-center gap-3">
                  <Badge tone={policy.mode === 'enforce' ? 'success' : active ? 'info' : 'neutral'}>
                    {modes[policy.mode]}
                  </Badge>
                  <RefreshButton
                    label="刷新节点 UA 状态"
                    loading={pending === 'load'}
                    disabled={!!pending}
                    onClick={load}
                  />
                </div>
              </div>
              {policy.configured && (
                <div className="flex flex-wrap gap-2">
                  {policy.mode === 'observe' ? (
                    <ConfirmHeaderChange
                      label="启用强制模式"
                      disabled={disabled}
                      description={`有 ${unverified} 个节点尚未用当前 UA 回连。不匹配的连接将断开，旧版 Agent 可能离线。请先核对节点和安装器版本。`}
                      onConfirm={() => save({ action: 'mode', mode: 'enforce' })}
                    />
                  ) : (
                    <Button
                      variant="secondary"
                      disabled={disabled}
                      onClick={() => save({ action: 'mode', mode: 'observe' })}
                    >
                      切换到观察模式
                    </Button>
                  )}
                  {active && (
                    <ConfirmHeaderChange
                      label="关闭 UA 校验"
                      disabled={disabled}
                      description="请先移除 Cloudflare 拦截规则。面板会保留配置，并通知节点恢复默认 UA。"
                      onConfirm={() => save({ action: 'mode', mode: 'off' })}
                    />
                  )}
                  <Button
                    variant="ghost"
                    disabled={disabled}
                    loading={pending === 'reveal'}
                    onClick={() => (secret ? setSecret(null) : readSecret('reveal'))}
                  >
                    <Show size={16} aria-hidden="true" />
                    {secret ? '隐藏 UA' : '显示 UA'}
                  </Button>
                </div>
              )}
              {secret && (
                <dl className="space-y-3 border-t border-border pt-4">
                  {[
                    ['当前 UA', secret.current],
                    [policy.phase === 'prepared' ? '待切换 UA' : '旧 UA', secret.secondary],
                  ].map(
                    ([label, header]) =>
                      header && (
                        <div key={label} className="space-y-1">
                          <dt className="text-(length:--text-sm) text-text-secondary">{label}</dt>
                          <dd className="flex items-center gap-2">
                            <code className="min-w-0 wrap-anywhere whitespace-pre-wrap">
                              {header}
                            </code>
                            <CopyButton iconOnly label={`复制${label}`} value={header} />
                          </dd>
                        </div>
                      ),
                  )}
                </dl>
              )}
              {(!policy.configured || (active && preparing && policy.phase === 'stable')) && (
                <form
                  className="space-y-4 border-t border-border pt-5"
                  onSubmit={(event) => {
                    event.preventDefault();
                    void save({ action: policy.configured ? 'prepare' : 'configure', value });
                  }}
                >
                  <div>
                    <p className="font-medium">
                      {policy.configured ? '准备新的身份标识' : '配置新的身份标识'}
                    </p>
                    <p className="mt-1 text-(length:--text-sm) text-text-secondary">
                      先保存草稿，确认规则后再下发节点。
                    </p>
                  </div>
                  <PasswordField
                    label={policy.configured ? '新 User-Agent' : '自定义 User-Agent'}
                    messages={{ showPassword: '显示输入的 UA', hidePassword: '隐藏输入的 UA' }}
                    description="最多 192 个可打印 ASCII 字符，不能包含双引号、反斜杠或首尾空格。"
                    autoComplete="new-password"
                    spellCheck={false}
                    value={value}
                    maxLength={192}
                    required
                    disabled={disabled}
                    onChange={(event) => setValue(event.target.value)}
                  />
                  <div className="flex flex-wrap gap-2">
                    <Button
                      type="submit"
                      loading={pending === 'save'}
                      disabled={!value || disabled}
                    >
                      {policy.configured ? '保存轮换草稿' : '保存并进入观察模式'}
                    </Button>
                    <Button
                      type="button"
                      variant="secondary"
                      disabled={disabled}
                      onClick={() => setValue(generateAgentHeader())}
                    >
                      <RefreshCw size={16} aria-hidden="true" />
                      随机生成
                    </Button>
                    {policy.configured && (
                      <Button
                        type="button"
                        variant="ghost"
                        disabled={!!pending}
                        onClick={() => {
                          setValue('');
                          setPreparing(false);
                        }}
                      >
                        取消
                      </Button>
                    )}
                  </div>
                </form>
              )}
            </div>
            <div className="min-w-0 space-y-5 border-t border-border pt-5 lg:border-l lg:border-t-0 lg:pl-6 lg:pt-0">
              {active ? (
                <>
                  <div className="space-y-3">
                    <div>
                      <h3 className="font-medium">Cloudflare 规则</h3>
                      <p className="mt-1 text-(length:--text-sm) text-text-secondary">
                        {policy.phase === 'prepared'
                          ? '面板已接受两个 UA。请先更新规则，再切换下发。'
                          : policy.phase === 'rotating'
                            ? '新旧 UA 均可连接。确认节点回连后再停用旧值。'
                            : '将规则粘贴到 WAF 自定义规则，操作选“阻止”。观察期间请勿提前拦截。'}
                      </p>
                    </div>
                    <div className="flex flex-wrap gap-2">
                      <Button
                        variant="secondary"
                        disabled={disabled}
                        loading={pending === 'copy'}
                        onClick={() => readSecret('copy')}
                      >
                        <CopyIcon size={16} aria-hidden="true" />
                        {state === 'copied' ? '已复制规则' : '复制 Cloudflare 规则'}
                      </Button>
                      {policy.phase === 'stable' && !preparing && (
                        <Button
                          variant="secondary"
                          disabled={disabled}
                          onClick={() => setPreparing(true)}
                        >
                          准备轮换
                        </Button>
                      )}
                      {policy.phase === 'prepared' && (
                        <>
                          <ConfirmHeaderChange
                            label="切换并下发新 UA"
                            disabled={disabled}
                            description="请确认 Cloudflare 已允许新旧两个 UA。支持自动下发的在线节点将保存新值并重新连接。"
                            onConfirm={() => save({ action: 'activate' })}
                          />
                          <Button
                            variant="ghost"
                            disabled={disabled}
                            onClick={() => save({ action: 'cancel' })}
                          >
                            取消轮换
                          </Button>
                        </>
                      )}
                      {policy.phase === 'rotating' && (
                        <>
                          <ConfirmHeaderChange
                            label="停用旧 UA"
                            disabled={disabled}
                            description={`有 ${unverified} 个节点尚未用当前 UA 回连。停用后，仍使用旧值的节点在强制模式下将无法连接。请随后更新 Cloudflare 规则。`}
                            onConfirm={() => save({ action: 'retire' })}
                          />
                          <ConfirmHeaderChange
                            label="回滚下发"
                            disabled={disabled}
                            description="重新下发旧 UA，面板继续接受两个值。请保留 Cloudflare 双 UA 规则。"
                            onConfirm={() => save({ action: 'rollback' })}
                          />
                        </>
                      )}
                    </div>
                  </div>
                  <div className="border-t border-border pt-5">
                    <AgentHeaderStatus policy={policy} onOpenMatches={() => setMatchesOpen(true)} />
                  </div>
                </>
              ) : (
                <div className="space-y-2">
                  <p className="font-medium">尚未启用 UA 校验</p>
                  <p className="text-(length:--text-sm) text-text-secondary">
                    保存 User-Agent 后会进入观察模式，先收集节点匹配情况。
                  </p>
                </div>
              )}
            </div>
          </div>
          {policy && (
            <NodeMatchesDialog policy={policy} open={matchesOpen} onOpenChange={setMatchesOpen} />
          )}
        </>
      )}
    </SettingsSection>
  );
}

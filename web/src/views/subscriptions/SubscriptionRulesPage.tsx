import {
  ArrowDown,
  ArrowUp,
  ExternalLink,
  FlaskConical,
  Pencil,
  Plus,
  RefreshCw,
  Trash2,
  X,
} from 'lucide-react';
import { useMemo, useState } from 'react';
import { useNavigate } from 'react-router';
import {
  deleteSubscriptionRule,
  type SubscriptionRule,
  saveSubscriptionRule,
  swapSubscriptionRules,
  testSubscriptionRules,
} from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { SearchField } from '@/components/arc/search-field/search-field';
import { Switch } from '@/components/arc/switch/switch';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { useDebouncedSearchParam } from '@/hooks/use-query-choice';
import RuleEditorDrawer from './components/RuleEditorDrawer';
import { useDialogFocus } from './components/useDialogFocus';
import { useSubscriptionsContext } from './context';

const sampleUserAgents = [
  { label: 'Clash Verge', value: 'clash-verge/v2.2.3' },
  { label: 'sing-box', value: 'SFA/1.14.2 (sing-box)' },
  { label: 'Loon', value: 'Loon/3.3.1 (iOS)' },
  { label: 'Shadowrocket', value: 'Shadowrocket' },
  { label: 'Quantumult X', value: 'Quantumult%20X' },
  { label: 'Surge', value: 'Surge' },
  { label: 'Stash', value: 'Stash' },
];

export default function SubscriptionRulesPage() {
  const { session, isAdmin, rules, rulesLoading, templates, reloadRules, reloadTemplates } =
    useSubscriptionsContext();
  const navigate = useNavigate();
  const { toast } = useToastStack();
  const confirmationFocus = useDialogFocus();

  const [query, setQuery] = useDebouncedSearchParam('q', 200);
  const [userAgent, setUserAgent] = useState('');
  const [testing, setTesting] = useState(false);
  const [matchedRuleId, setMatchedRuleId] = useState<string | null>(null);
  const [hasTested, setHasTested] = useState(false);

  const [drawerOpen, setDrawerOpen] = useState(false);
  const [editingRule, setEditingRule] = useState<SubscriptionRule | null>(null);
  const [deleting, setDeleting] = useState<SubscriptionRule | null>(null);
  const [busyDelete, setBusyDelete] = useState(false);
  const [busyRuleAction, setBusyRuleAction] = useState(false);
  const [pendingConfirm, setPendingConfirm] = useState<
    | { kind: 'toggle'; rule: SubscriptionRule; nextEnabled: boolean }
    | { kind: 'swap'; first: SubscriptionRule; second: SubscriptionRule }
    | null
  >(null);

  const sortedRules = useMemo(
    () => [...(rules ?? [])].sort((a, b) => a.position - b.position),
    [rules],
  );
  const visible = useMemo(
    () =>
      sortedRules.filter((rule) =>
        `${rule.name} ${rule.conditions.map((condition) => condition.pattern).join(' ')}`
          .toLowerCase()
          .includes(query.trim().toLowerCase()),
      ),
    [sortedRules, query],
  );

  async function runTest(overrideUA?: string) {
    const target = (overrideUA ?? userAgent).trim();
    if (!target || testing) return;
    if (overrideUA !== undefined) setUserAgent(overrideUA);
    setTesting(true);
    try {
      const result = await testSubscriptionRules(target, session);
      const matched = (rules ?? []).find((rule) => rule.id === result.rule_id);
      setHasTested(true);
      setMatchedRuleId(result.matched ? result.rule_id : null);
      toast({
        id: 'subscription-rule-test',
        type: result.matched ? 'info' : 'warning',
        title: result.matched
          ? `命中 #${matched?.position ?? ''} ${matched?.name ?? result.rule_id}`
          : '没有匹配的已启用规则',
        description: result.matched
          ? `输出模板：${templates?.find((template) => template.id === matched?.template_id)?.name ?? result.format}`
          : '检查 User-Agent 和已启用规则的条件。',
      });
      if (result.matched && result.rule_id && typeof window !== 'undefined') {
        const reduced = window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
        window.requestAnimationFrame(() => {
          document
            .getElementById(`rule-row-${result.rule_id}`)
            ?.scrollIntoView({ behavior: reduced ? 'auto' : 'smooth', block: 'nearest' });
        });
      }
    } catch (error) {
      toast({
        id: 'subscription-rule-test',
        type: 'error',
        title: '未能测试应用规则',
        description: error instanceof Error ? error.message : '请稍后重试。',
      });
    } finally {
      setTesting(false);
    }
  }

  async function removeRule() {
    if (!deleting || busyDelete) return;
    setBusyDelete(true);
    try {
      await deleteSubscriptionRule(deleting, session);
      setDeleting(null);
      toast({ type: 'success', title: '应用规则已删除' });
      void reloadRules();
      void reloadTemplates();
    } catch (error) {
      toast({
        id: 'subscription-rule-delete',
        type: 'error',
        title: '未能删除应用规则',
        description: error instanceof Error ? error.message : '请先移除订阅引用。',
      });
    } finally {
      setBusyDelete(false);
    }
  }

  async function applyRuleMutation(
    op:
      | { kind: 'toggle'; rule: SubscriptionRule; nextEnabled: boolean }
      | { kind: 'swap'; first: SubscriptionRule; second: SubscriptionRule },
    confirm: boolean,
  ) {
    if (busyRuleAction) return;
    setBusyRuleAction(true);
    try {
      if (op.kind === 'toggle') {
        await saveSubscriptionRule(
          op.rule,
          {
            name: op.rule.name,
            template_id: op.rule.template_id,
            position: op.rule.position,
            enabled: op.nextEnabled,
            conditions: op.rule.conditions,
            version: op.rule.version,
            expected_references: op.rule.references,
            confirm,
          },
          session,
        );
        toast({
          type: 'success',
          title: op.nextEnabled ? `已启用规则「${op.rule.name}」` : `已停用规则「${op.rule.name}」`,
        });
      } else {
        const { first, second } = op;
        await swapSubscriptionRules(first, second, confirm, session);
        toast({
          type: 'success',
          title: '已调整规则顺序',
        });
      }
      setPendingConfirm(null);
      await reloadRules();
    } catch (error) {
      toast({
        id: 'subscription-rule-inline-mutate',
        type: 'error',
        title: op.kind === 'toggle' ? '未能切换规则状态' : '未能调整规则顺序',
        description: error instanceof Error ? error.message : '请刷新规则列表后重试。',
      });
    } finally {
      setBusyRuleAction(false);
    }
  }

  function triggerToggle(rule: SubscriptionRule, nextEnabled: boolean) {
    const op = { kind: 'toggle' as const, rule, nextEnabled };
    if (rule.references > 1) {
      setPendingConfirm(op);
      return;
    }
    void applyRuleMutation(op, false);
  }

  function triggerMove(index: number, direction: -1 | 1) {
    if (query.trim()) return;
    const targetIndex = index + direction;
    if (targetIndex < 0 || targetIndex >= sortedRules.length) return;
    const op = {
      kind: 'swap' as const,
      first: sortedRules[Math.min(index, targetIndex)],
      second: sortedRules[Math.max(index, targetIndex)],
    };
    if (op.first.references > 1 || op.second.references > 1) {
      setPendingConfirm(op);
      return;
    }
    void applyRuleMutation(op, false);
  }

  return (
    <div className="min-w-0 space-y-5">
      {/* Compact Interactive User-Agent Simulator */}
      <form
        className="space-y-3 rounded-(--radius-panel) border-[1px] border-border bg-surface p-4"
        onSubmit={(event) => {
          event.preventDefault();
          void runTest();
        }}
      >
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2 text-(length:--text-sm) font-medium">
            <FlaskConical
              size={16}
              strokeWidth={1.75}
              className="text-(--accent)"
              aria-hidden="true"
            />
            <span>客户端匹配模拟（自上而下首条命中）</span>
          </div>
          <div className="flex flex-wrap items-center gap-1.5">
            <span className="text-(length:--text-xs) text-text-secondary">一键测试：</span>
            {sampleUserAgents.map((sample) => (
              <Button
                key={sample.label}
                type="button"
                size="sm"
                variant="secondary"
                disabled={rules === null || testing}
                onClick={() => void runTest(sample.value)}
              >
                {sample.label}
              </Button>
            ))}
          </div>
        </div>
        <div className="flex flex-wrap items-end gap-2.5">
          <div className="min-w-0 flex-1 basis-56">
            <Input
              label="客户端 User-Agent"
              placeholder="输入或粘贴客户端 User-Agent，例如 Loon/3.3.1 (iOS)"
              value={userAgent}
              maxLength={1024}
              onChange={(event) => setUserAgent(event.target.value)}
            />
          </div>
          <Button
            type="submit"
            variant="secondary"
            disabled={rules === null || !userAgent.trim()}
            loading={testing}
          >
            <FlaskConical size={15} strokeWidth={1.75} aria-hidden="true" />
            测试匹配
          </Button>
          {hasTested && (
            <Button
              type="button"
              variant="ghost"
              onClick={() => {
                setHasTested(false);
                setMatchedRuleId(null);
              }}
            >
              <X size={15} strokeWidth={1.75} aria-hidden="true" />
              清除高亮
            </Button>
          )}
        </div>
      </form>

      {/* Toolbar */}
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="min-w-44 max-w-xs flex-1 basis-56">
          <SearchField
            label="搜索分发规则"
            hideLabel
            placeholder="搜索规则名称或客户端关键词"
            value={query}
            onValueChange={setQuery}
          />
        </div>
        <div className="flex flex-wrap items-center gap-2.5">
          <Button
            loading={rulesLoading}
            variant="secondary"
            disabled={rulesLoading}
            onClick={() => {
              void reloadRules();
              void reloadTemplates();
            }}
          >
            <RefreshCw size={16} strokeWidth={1.75} aria-hidden="true" />
            刷新
          </Button>
          {isAdmin && (
            <Button
              disabled={rules === null || !templates?.length}
              onClick={() => {
                setEditingRule(null);
                setDrawerOpen(true);
              }}
            >
              <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
              添加规则
            </Button>
          )}
        </div>
      </div>

      {/* Single-Column Ordered Rule Chain */}
      {rules === null && rulesLoading ? (
        <div className="v-card">
          <InitialSkeleton lines={5} label="正在读取分发规则" />
        </div>
      ) : rules === null ? (
        <div className="v-card">
          <EmptyStates headingLevel={3} compact variant="unknown" title="分发规则尚未读取" />
        </div>
      ) : visible.length === 0 ? (
        <div className="v-card">
          <EmptyStates
            headingLevel={3}
            compact
            variant={query ? 'no-results' : 'empty'}
            title={query ? '没有匹配的规则' : '暂无分发规则'}
          />
        </div>
      ) : (
        <section
          aria-label="有序分发规则链"
          className="divide-y-[1px] divide-border-subtle overflow-hidden rounded-(--radius-surface) border-[1px] border-border bg-surface"
        >
          {visible.map((rule, index) => {
            const matched = hasTested && matchedRuleId === rule.id;
            const template = templates?.find((item) => item.id === rule.template_id);
            const reorderDisabled = Boolean(query.trim()) || busyRuleAction || rulesLoading;
            return (
              <div
                key={rule.id}
                id={`rule-row-${rule.id}`}
                className={`flex flex-col gap-3 p-4 transition-colors sm:flex-row sm:items-center ${
                  matched ? 'bg-(--accent-subtle)' : ''
                } ${!rule.enabled ? 'opacity-70' : ''}`}
              >
                <div className="flex min-w-0 flex-1 items-start gap-3">
                  <span className="inline-flex shrink-0 items-center justify-center rounded-(--radius-control) border-[1px] border-border bg-background px-2 py-1 font-mono text-(length:--text-xs) font-medium text-foreground tabular-nums">
                    #{rule.position}
                  </span>
                  <div className="min-w-0 flex-1 space-y-2">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="break-all text-(length:--text-sm) font-medium text-foreground">
                        {rule.name}
                      </span>
                      <Badge tone={rule.enabled ? 'success' : 'neutral'} size="sm">
                        {rule.enabled ? '已启用' : '已停用（跳过）'}
                      </Badge>
                      {matched && (
                        <Badge tone="info" size="sm" dot>
                          模拟命中
                        </Badge>
                      )}
                    </div>

                    <div className="flex flex-wrap items-center gap-1.5 text-(length:--text-xs)">
                      <span className="text-text-secondary">条件</span>
                      {rule.conditions.length > 0 ? (
                        rule.conditions.map((condition) => (
                          <span
                            key={`${condition.kind}:${condition.pattern}`}
                            className="inline-flex max-w-full items-center gap-1.5 rounded-(--radius-control) border-[1px] border-border-subtle bg-background px-2 py-0.5"
                          >
                            <span className="shrink-0 text-text-secondary">
                              {condition.kind === 'regex' ? '正则' : '包含'}
                            </span>
                            <span className="break-all font-mono text-foreground">
                              {condition.pattern}
                            </span>
                          </span>
                        ))
                      ) : (
                        <span className="text-text-secondary">未设置条件</span>
                      )}
                    </div>

                    <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-(length:--text-xs) text-text-secondary">
                      <span>输出</span>
                      {template && isAdmin ? (
                        <button
                          type="button"
                          className="inline-flex cursor-pointer items-center gap-1 border-0 bg-transparent p-0 text-left font-medium text-(--accent) hover:underline"
                          onClick={() =>
                            void navigate(`/subscriptions/templates/${template.id}/edit`)
                          }
                        >
                          <span>{template.name}</span>
                          <ExternalLink size={12} strokeWidth={1.75} aria-hidden="true" />
                        </button>
                      ) : (
                        <span className="font-medium text-foreground">
                          {template?.name ?? '模板尚未读取'}
                        </span>
                      )}
                      <span className="font-mono">({template?.format ?? rule.format})</span>
                      <span className="tabular-nums">{rule.references} 个订阅引用</span>
                    </div>
                  </div>
                </div>

                <div className="flex shrink-0 flex-wrap items-center gap-2 sm:ml-auto">
                  {isAdmin ? (
                    <>
                      <Switch
                        aria-label={`启用或停用规则 ${rule.name}`}
                        checked={rule.enabled}
                        disabled={busyRuleAction || rulesLoading}
                        onCheckedChange={(next) => triggerToggle(rule, next)}
                      />
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={reorderDisabled || index === 0}
                        aria-label={`上移规则 ${rule.name}`}
                        title={
                          query.trim()
                            ? '清空搜索词后可调整优先级顺序'
                            : index === 0
                              ? '已在首位'
                              : '上移优先级'
                        }
                        onClick={() => triggerMove(index, -1)}
                      >
                        <ArrowUp size={14} strokeWidth={1.75} aria-hidden="true" />
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={reorderDisabled || index === visible.length - 1}
                        aria-label={`下移规则 ${rule.name}`}
                        title={
                          query.trim()
                            ? '清空搜索词后可调整优先级顺序'
                            : index === visible.length - 1
                              ? '已在末位'
                              : '下移优先级'
                        }
                        onClick={() => triggerMove(index, 1)}
                      >
                        <ArrowDown size={14} strokeWidth={1.75} aria-hidden="true" />
                      </Button>
                      <Button
                        size="sm"
                        variant="secondary"
                        disabled={!templates || busyRuleAction}
                        onClick={() => {
                          setEditingRule(rule);
                          setDrawerOpen(true);
                        }}
                      >
                        <Pencil size={14} strokeWidth={1.75} aria-hidden="true" />
                        编辑
                      </Button>
                      <Button
                        size="sm"
                        variant="ghost"
                        disabled={rule.references > 0}
                        aria-label={
                          rule.references > 0
                            ? `${rule.name} 已被订阅引用，移除引用后可删除`
                            : `删除规则 ${rule.name}`
                        }
                        title={rule.references > 0 ? '移除订阅引用后可删除' : '删除规则'}
                        onClick={() => setDeleting(rule)}
                      >
                        <Trash2 size={14} strokeWidth={1.75} aria-hidden="true" />
                      </Button>
                    </>
                  ) : (
                    <span className="text-(length:--text-xs) text-text-secondary">只读</span>
                  )}
                </div>
              </div>
            );
          })}
        </section>
      )}

      {templates && (
        <RuleEditorDrawer
          open={drawerOpen}
          rule={editingRule}
          templates={templates}
          session={session}
          onClose={() => setDrawerOpen(false)}
          onSaved={() => {
            setDrawerOpen(false);
            void reloadRules();
            void reloadTemplates();
          }}
        />
      )}

      <Dialog
        open={deleting !== null}
        onOpenChange={(open) => {
          if (!open && !busyDelete) setDeleting(null);
        }}
      >
        <DialogContent
          {...confirmationFocus}
          data-subscription-management
          title="删除应用规则？"
          description={`将删除未被订阅引用的规则“${deleting?.name ?? ''}”。`}
          footer={
            <>
              <Button variant="secondary" disabled={busyDelete} onClick={() => setDeleting(null)}>
                取消
              </Button>
              <Button variant="danger" loading={busyDelete} onClick={() => void removeRule()}>
                <Trash2 size={16} strokeWidth={1.75} aria-hidden="true" />
                删除规则
              </Button>
            </>
          }
        />
      </Dialog>

      <Dialog
        open={pendingConfirm !== null}
        onOpenChange={(open) => {
          if (!open && !busyRuleAction) setPendingConfirm(null);
        }}
      >
        <DialogContent
          data-subscription-management
          title={
            pendingConfirm?.kind === 'toggle'
              ? '确认更改引用中的规则状态？'
              : '确认调整规则优先级？'
          }
          description={
            pendingConfirm?.kind === 'toggle'
              ? `规则“${pendingConfirm.rule.name}”当前被 ${pendingConfirm.rule.references} 个订阅引用，${pendingConfirm.nextEnabled ? '启用' : '停用'}将影响后续拉取。`
              : pendingConfirm?.kind === 'swap'
                ? `将在排序链中交换“${pendingConfirm.first.name}”与“${pendingConfirm.second.name}”的优先级（影响多订阅匹配顺序）。`
                : undefined
          }
          footer={
            <>
              <Button
                variant="secondary"
                disabled={busyRuleAction}
                onClick={() => setPendingConfirm(null)}
              >
                取消
              </Button>
              <Button
                variant="primary"
                loading={busyRuleAction}
                onClick={() => {
                  if (pendingConfirm) void applyRuleMutation(pendingConfirm, true);
                }}
              >
                确认变更
              </Button>
            </>
          }
        />
      </Dialog>
    </div>
  );
}

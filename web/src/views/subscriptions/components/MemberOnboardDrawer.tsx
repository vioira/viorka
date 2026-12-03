import { Plus } from 'lucide-react';
import { useCallback, useId, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  listMemberServiceCandidates,
  type MemberOnboardResponse,
  onboardMember,
} from '@/api/members';
import type { SubscriptionRule, SubscriptionService } from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { PasswordField } from '@/components/arc/password-field/password-field';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import QuotaFields, { quotaDraft, quotaPolicy } from '@/components/member-quota-fields';
import { serviceRefKey, unavailableReasonLabel } from './service-meta';
import { useSubscriptionPages } from './useSubscriptionPages';

interface Props {
  session: Session;
  rules: SubscriptionRule[] | null;
  onCreated: (response: MemberOnboardResponse) => void;
}

export default function MemberOnboardDrawer({ session, rules, onCreated }: Props) {
  const [open, setOpen] = useState(false);
  const [saving, setSaving] = useState(false);

  return (
    <Drawer
      open={open}
      onOpenChange={(next) => {
        if (!saving) setOpen(next);
      }}
    >
      <DrawerTrigger asChild>
        <Button>
          <Plus size={16} strokeWidth={1.75} aria-hidden="true" />
          新建用户并开通
        </Button>
      </DrawerTrigger>
      {open && (
        <OnboardContent
          session={session}
          rules={rules}
          saving={saving}
          setSaving={setSaving}
          onClose={() => setOpen(false)}
          onCreated={(res) => {
            setOpen(false);
            onCreated(res);
          }}
        />
      )}
    </Drawer>
  );
}

function OnboardContent({
  session,
  rules,
  saving,
  setSaving,
  onClose,
  onCreated,
}: Props & { saving: boolean; setSaving: (v: boolean) => void; onClose: () => void }) {
  const formId = useId();
  const { toast } = useToastStack();

  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [password, setPassword] = useState('');
  const [subQuota, setSubQuota] = useState(() => quotaDraft());
  const [showRelayQuota, setShowRelayQuota] = useState(false);
  const [relayQuota, setRelayQuota] = useState(() => quotaDraft());
  const [activateNow, setActivateNow] = useState(true);
  const [selected, setSelected] = useState<SubscriptionService[]>([]);
  const [query, setQuery] = useState('');

  const search = query.trim();
  const request = useCallback(
    (after: string, signal: AbortSignal) => listMemberServiceCandidates(after, search, signal),
    [search],
  );
  const page = useSubscriptionPages(
    search,
    request,
    'onboard-service-candidates',
    '未能读取可选服务',
  );
  const candidates = page.items ?? [];

  function toggleService(svc: SubscriptionService, checked: boolean) {
    const key = serviceRefKey(svc);
    setSelected((prev) =>
      checked
        ? prev.some((item) => serviceRefKey(item) === key)
          ? prev
          : [...prev, svc]
        : prev.filter((item) => serviceRefKey(item) !== key),
    );
  }

  async function submit() {
    if (saving) return;
    const trimmedName = username.trim();
    const pwdBytes = new TextEncoder().encode(password).length;
    if (!trimmedName) {
      toast({ id: 'onboard-validate', type: 'error', title: '请填写用户名' });
      return;
    }
    if (pwdBytes < 12 || pwdBytes > 72) {
      toast({
        id: 'onboard-validate',
        type: 'error',
        title: '初始密码长度无效',
        description: '密码需为 12 到 72 字节。',
      });
      return;
    }
    setSaving(true);
    try {
      const enabledRuleIds = (rules ?? []).filter((r) => r.enabled).map((r) => r.id);
      const response = await onboardMember(session, {
        username: trimmedName,
        email: email.trim(),
        password,
        subscription_quota: quotaPolicy(subQuota),
        relay_quota: quotaPolicy(relayQuota),
        subscription: activateNow
          ? {
              activate: true,
              mihomo_port: 7890,
              rule_ids: enabledRuleIds.length ? enabledRuleIds : undefined,
              services: selected.map(({ node_id, engine_id, service_id }) => ({
                node_id,
                engine_id,
                service_id,
              })),
            }
          : { activate: false },
      });
      setPassword('');
      onCreated(response);
    } catch (error) {
      toast({
        id: 'onboard-submit',
        type: 'error',
        title: '未能创建订阅用户',
        description: error instanceof Error ? error.message : '请核对输入后重试。',
      });
    } finally {
      setSaving(false);
    }
  }

  return (
    <DrawerContent
      side="right"
      className="w-[min(560px,100vw)]!"
      title="新建普通用户并开通订阅"
      description="一步完成账号、额度与共享服务在线开户，无需预先创建游离订阅。"
      footer={
        <div className="flex w-full items-center justify-end gap-2">
          <Button type="button" variant="secondary" disabled={saving} onClick={onClose}>
            取消
          </Button>
          <Button type="submit" form={formId} loading={saving}>
            {activateNow ? '创建并开通订阅' : '仅创建账号'}
          </Button>
        </div>
      }
    >
      <form
        id={formId}
        onSubmit={(event) => {
          event.preventDefault();
          void submit();
        }}
      >
        <fieldset disabled={saving} className="min-w-0 space-y-6">
          <section className="space-y-3.5" aria-label="账号信息">
            <h3 className="text-(length:--text-xs) font-medium text-text-secondary">账号信息</h3>
            <div className="grid gap-3.5 sm:grid-cols-2">
              <Input
                label="用户名"
                required
                autoComplete="off"
                maxLength={64}
                placeholder="例如 alice"
                value={username}
                onChange={(e) => setUsername(e.target.value)}
              />
              <Input
                label="邮箱（可选）"
                type="email"
                autoComplete="off"
                maxLength={254}
                placeholder="alice@example.com"
                value={email}
                onChange={(e) => setEmail(e.target.value)}
              />
            </div>
            <PasswordField
              label="初始密码"
              required
              autoComplete="new-password"
              description="12 到 72 字节，用于普通用户登录自助门户。"
              messages={{ showPassword: '显示密码', hidePassword: '隐藏密码' }}
              value={password}
              onChange={(e) => setPassword(e.target.value)}
            />
          </section>

          <section
            className="space-y-4 border-t-[1px] border-border-subtle pt-5"
            aria-label="额度策略"
          >
            <QuotaFields label="订阅额度（共享落地）" draft={subQuota} onChange={setSubQuota} />
            <div className="pt-1">
              <Checkbox
                label="同时配置独享中转额度"
                description="如暂不分配独享中转线路，可保持默认不限量，后续随时调整。"
                checked={showRelayQuota}
                onCheckedChange={(v) => setShowRelayQuota(v === true)}
              />
            </div>
            {showRelayQuota && (
              <div className="rounded-(--radius-control) border-[1px] border-border bg-surface-muted/40 p-4">
                <QuotaFields
                  label="中转额度（独享入口）"
                  draft={relayQuota}
                  onChange={setRelayQuota}
                />
              </div>
            )}
          </section>

          <section
            className="space-y-3.5 border-t-[1px] border-border-subtle pt-5"
            aria-label="个人订阅与服务"
          >
            <Checkbox
              label="立即开通个人订阅并关联服务"
              description="取消勾选则仅创建账号，稍后可在工作台一键开通。"
              checked={activateNow}
              onCheckedChange={(v) => setActivateNow(v === true)}
            />

            {activateNow && (
              <div className="space-y-3 rounded-(--radius-control) border-[1px] border-border bg-background p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-(length:--text-xs) font-medium text-foreground">
                    选择初始服务（已选 {selected.length}）
                  </span>
                  <span className="text-(length:--text-xs) text-text-secondary">
                    应用 sing-box 共享授权会断开同实例的现有连接
                  </span>
                </div>

                <SearchField
                  label="搜索可选服务"
                  hideLabel
                  placeholder="搜索服务名或节点"
                  value={query}
                  onValueChange={setQuery}
                />

                {page.items === null && page.loading ? (
                  <InitialSkeleton label="正在读取可选服务" lines={3} />
                ) : candidates.length === 0 ? (
                  <p className="py-4 text-center text-(length:--text-xs) text-text-secondary">
                    暂无可选的已发布服务，可先开通空订阅稍后添加。
                  </p>
                ) : (
                  <div className="max-h-60 divide-y divide-border-subtle overflow-y-auto rounded-(--radius-control) border-[1px] border-border bg-surface">
                    {candidates.map((svc) => {
                      const key = serviceRefKey(svc);
                      const checked = selected.some((item) => serviceRefKey(item) === key);
                      return (
                        <div
                          key={key}
                          className="flex items-start justify-between gap-3 px-3 py-2.5"
                        >
                          <div className="min-w-0 flex-1">
                            <Checkbox
                              label={svc.service_name || svc.service_id}
                              description={`${svc.node_name || svc.node_id} / ${svc.engine}${
                                svc.public_host ? ` / ${svc.public_host}:${svc.public_port}` : ''
                              }`}
                              checked={checked}
                              onCheckedChange={(v) => toggleService(svc, v === true)}
                            />
                            {svc.status !== 'available' && svc.reason && (
                              <p className="mt-1 pl-6 text-(length:--text-xs) text-(--warning)">
                                {unavailableReasonLabel(svc.reason)}
                              </p>
                            )}
                          </div>
                          <Badge
                            size="sm"
                            tone={svc.shared_users ? 'success' : 'neutral'}
                            className="shrink-0"
                          >
                            {svc.shared_users ? '共享开户' : '服务级凭据'}
                          </Badge>
                        </div>
                      );
                    })}
                  </div>
                )}

                {page.cursor && (
                  <Button
                    type="button"
                    size="sm"
                    variant="secondary"
                    disabled={page.loading}
                    onClick={() => void page.load(page.cursor)}
                  >
                    加载更多服务
                  </Button>
                )}
              </div>
            )}
          </section>
        </fieldset>
      </form>
    </DrawerContent>
  );
}

import { Plus } from 'lucide-react';
import { useId, useState } from 'react';
import type { Session } from '@/api/auth';
import { type MemberOnboardResponse, type MemberTag, onboardMember } from '@/api/members';
import type { SubscriptionRule, SubscriptionService } from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Drawer, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import QuotaFields, { quotaDraft, quotaPolicy } from '@/components/member-quota-fields';
import ScrollListEnd from '@/components/scroll-list-end';
import { PickerSearch } from '@/components/scroll-picker';
import { memberTagPillClass } from './member-tag-meta';
import {
  candidateEndpoint,
  candidateType,
  connectivityLabel,
  serviceRefKey,
  subscriptionServiceTitle,
  unavailableReasonLabel,
} from './service-meta';
import { useServiceCandidates } from './useServiceCandidates';

interface Props {
  session: Session;
  rules: SubscriptionRule[] | null;
  tags: MemberTag[];
  onCreated: (response: MemberOnboardResponse) => void;
}

export default function MemberOnboardDrawer({ session, rules, tags, onCreated }: Props) {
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
          新建订阅用户
        </Button>
      </DrawerTrigger>
      {open && (
        <OnboardContent
          session={session}
          rules={rules}
          tags={tags}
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
  tags,
  saving,
  setSaving,
  onClose,
  onCreated,
}: Props & { saving: boolean; setSaving: (v: boolean) => void; onClose: () => void }) {
  const formId = useId();
  const { toast } = useToastStack();

  const [username, setUsername] = useState('');
  const [email, setEmail] = useState('');
  const [selectedTagIds, setSelectedTagIds] = useState<string[]>([]);
  const [subQuota, setSubQuota] = useState(() => quotaDraft());
  const [showRelayQuota, setShowRelayQuota] = useState(false);
  const [relayQuota, setRelayQuota] = useState(() => quotaDraft());
  const [activateNow, setActivateNow] = useState(true);
  const [selected, setSelected] = useState<SubscriptionService[]>([]);
  const [query, setQuery] = useState('');

  const list = useServiceCandidates(activateNow, query);
  const selectedKeys = new Set(selected.map(serviceRefKey));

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
    if (!trimmedName) {
      toast({ id: 'onboard-validate', type: 'error', title: '请填写用户名' });
      return;
    }
    setSaving(true);
    try {
      const enabledRuleIds = (rules ?? []).filter((r) => r.enabled).map((r) => r.id);
      const response = await onboardMember(session, {
        username: trimmedName,
        email: email.trim(),
        subscription_quota: quotaPolicy(subQuota),
        relay_quota: quotaPolicy(relayQuota),
        tag_ids: selectedTagIds.length ? selectedTagIds : undefined,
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
      title="新建订阅用户"
      description="用户可凭个人订阅链接查看订阅与额度。"
      footer={
        <div className="flex w-full items-center justify-end gap-2">
          <Button type="button" variant="secondary" disabled={saving} onClick={onClose}>
            取消
          </Button>
          <Button type="submit" form={formId} loading={saving}>
            {activateNow ? '创建用户并开通订阅' : '创建用户'}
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
        <fieldset
          disabled={saving}
          className="min-w-0 space-y-6 [&_span[id$='-description']]:text-text-secondary!"
        >
          <section className="grid gap-3 sm:grid-cols-2" aria-label="用户信息">
            <Input
              label="用户名"
              required
              autoComplete="off"
              maxLength={64}
              value={username}
              onChange={(e) => setUsername(e.target.value)}
            />
            <Input
              label="邮箱（可选）"
              type="email"
              autoComplete="off"
              maxLength={254}
              value={email}
              onChange={(e) => setEmail(e.target.value)}
            />
          </section>

          {tags.length > 0 && (
            <section
              className="space-y-2.5 border-t-[1px] border-border-subtle pt-5"
              aria-label="用户标签"
            >
              <span className="block text-(length:--text-xs) font-medium text-foreground">
                用户标签（可选）
              </span>
              <div className="flex flex-wrap gap-1.5">
                {tags.map((tag) => {
                  const selected = selectedTagIds.includes(tag.id);
                  return (
                    <button
                      key={tag.id}
                      type="button"
                      aria-pressed={selected}
                      onClick={() =>
                        setSelectedTagIds((prev) =>
                          prev.includes(tag.id)
                            ? prev.filter((id) => id !== tag.id)
                            : [...prev, tag.id],
                        )
                      }
                      className={`inline-flex items-center rounded-full border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors ${memberTagPillClass(tag.tone, selected)} ${selected ? '' : 'opacity-70 hover:opacity-100'}`}
                    >
                      {tag.name}
                    </button>
                  );
                })}
              </div>
            </section>
          )}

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
              description="也可稍后在工作台开通。"
              checked={activateNow}
              onCheckedChange={(v) => setActivateNow(v === true)}
            />

            {activateNow && (
              <div className="space-y-3 rounded-(--radius-control) border-[1px] border-border bg-background p-3.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-(length:--text-xs) font-medium text-foreground tabular-nums">
                    选择初始服务（已选 {selected.length}）
                  </span>
                  <span className="text-(length:--text-xs) text-text-secondary">
                    应用 sing-box 共享授权会断开同实例的现有连接
                  </span>
                </div>

                <PickerSearch
                  label="搜索可选服务"
                  placeholder="搜索服务名或节点"
                  value={query}
                  onValueChange={setQuery}
                />

                {list.items === null && list.loading ? (
                  <InitialSkeleton label="正在读取可选服务" lines={3} />
                ) : !list.items ? (
                  <ScrollListEnd list={list} />
                ) : list.items.length === 0 ? (
                  <p className="py-4 text-center text-(length:--text-xs) text-text-secondary">
                    {query.trim()
                      ? '没有匹配的服务'
                      : '暂无可选的已发布服务，可先开通空订阅稍后添加。'}
                  </p>
                ) : (
                  <div
                    role="region"
                    aria-label="可选服务"
                    aria-busy={list.loading}
                    tabIndex={list.hasMore ? 0 : undefined}
                    className="overscroll-contain max-h-60 divide-y divide-border-subtle overflow-y-auto rounded-(--radius-control) border-[1px] border-border bg-surface"
                  >
                    {list.items.map((svc, index) => {
                      const key = serviceRefKey(svc);
                      const checked = selectedKeys.has(key);
                      const descriptionId = `${formId}-candidate-${index}`;
                      return (
                        <div key={key} className="min-w-0 wrap-anywhere px-2 pb-3 pt-1">
                          <Checkbox
                            label={subscriptionServiceTitle(svc)}
                            aria-describedby={descriptionId}
                            checked={checked}
                            disabled={!checked && svc.selectable === false}
                            onCheckedChange={(v) => toggleService(svc, v === true)}
                          />
                          <div
                            id={descriptionId}
                            className="space-y-1 pl-(--control-height-md) text-(length:--text-xs) tabular-nums text-text-secondary"
                          >
                            <p>{candidateEndpoint(svc)}</p>
                            <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                              <Badge size="sm" tone="neutral">
                                {candidateType(svc)}
                              </Badge>
                              <span>{connectivityLabel(svc)}</span>
                            </div>
                            {svc.status !== 'available' && svc.reason && (
                              <p className="text-(--status-warning-text)">
                                {unavailableReasonLabel(svc.reason, svc.probe_detail)}
                              </p>
                            )}
                          </div>
                        </div>
                      );
                    })}
                    <ScrollListEnd list={list} />
                  </div>
                )}
              </div>
            )}
          </section>
        </fieldset>
      </form>
    </DrawerContent>
  );
}

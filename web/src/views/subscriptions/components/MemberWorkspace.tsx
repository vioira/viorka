import {
  ArrowDown,
  ArrowUp,
  Ban,
  Copy,
  KeyRound,
  Plus,
  QrCode,
  RefreshCw,
  ShieldAlert,
  Tag,
  Trash2,
  X,
} from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import QRCode from 'react-qr-code';
import type { Session } from '@/api/auth';
import {
  activateMemberSubscription,
  changeMemberSubscriptionLink,
  clearMemberSubscriptionAccess,
  getMemberSubscriptionLink,
  listMemberSubscriptionAccess,
  lockdownMemberSubscription,
  type MemberAccessLog,
  type MemberDetail,
  type MemberGrantView,
  type MemberOnboardResponse,
  type MemberTag,
  removeMemberGrant,
  rotateMemberGrant,
  saveMemberAllocation,
  setMemberStatus,
  setMemberTags,
  type UserQuota,
  updateMemberSubscription,
} from '@/api/members';
import { bytes } from '@/api/monitoring';
import { listRelays, type RelayRoute } from '@/api/relays';
import {
  type SubscriptionFormat,
  type SubscriptionRule,
  subscriptionFormats,
} from '@/api/subscriptions';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import QuotaFields, {
  quotaDraft,
  quotaPolicy,
  quotaStatus,
} from '@/components/member-quota-fields';
import { endpointText } from '@/components/proxy/relay-meta';
import { resultLabel } from './access-result';
import MemberServicePickerDialog from './MemberServicePickerDialog';
import MemberTagPopover from './MemberTagPopover';
import { memberTagPillClass } from './member-tag-meta';
import {
  accessResultTone,
  grantStatusBadge,
  serviceRefKey,
  unavailableReasonLabel,
} from './service-meta';

export type MemberWorkspaceTab = 'grants' | 'quota' | 'security' | 'access';

type ConfirmState =
  | { kind: 'disable' }
  | { kind: 'rotate-grant'; grant: MemberGrantView }
  | { kind: 'unlink-grant'; grant: MemberGrantView }
  | { kind: 'rotate-link' }
  | { kind: 'revoke-link' }
  | { kind: 'lockdown' }
  | { kind: 'unassign-relay'; relayId: string; relayName: string }
  | { kind: 'clear-access' };

interface Props {
  member: MemberDetail;
  tab: MemberWorkspaceTab;
  rules: SubscriptionRule[] | null;
  session: Session;
  allTags: MemberTag[];
  onUpdated: (next: MemberDetail) => void;
  onReloadList: () => void;
}

function quotaTone(status: UserQuota['status']): BadgeTone {
  return status === 'active' ? 'success' : 'danger';
}

function QuotaProgress({ quota }: { quota: UserQuota }) {
  const pct = quota.limit_bytes
    ? Math.min(100, Math.round((quota.used_bytes / quota.limit_bytes) * 100))
    : 0;
  const color =
    quota.status !== 'active' ? 'var(--danger)' : pct >= 85 ? 'var(--warning)' : 'var(--accent)';
  return (
    <div className="h-1.5 w-full overflow-hidden rounded-full bg-(--usage-track)">
      <div
        className="h-full rounded-full motion-safe:transition-[width] motion-safe:duration-(--duration-standard)"
        style={{ width: `${pct}%`, backgroundColor: color }}
      />
    </div>
  );
}

export default function MemberWorkspace({
  member,
  tab,
  rules,
  session,
  allTags,
  onUpdated,
  onReloadList,
}: Props) {
  const { toast } = useToastStack();
  const { copy } = useCopyFeedback();
  const [busy, setBusy] = useState(false);
  const [confirm, setConfirm] = useState<ConfirmState | null>(null);
  const [pickerOpen, setPickerOpen] = useState(false);

  // Quota editing state
  const [editingQuota, setEditingQuota] = useState(false);
  const [subQuotaDraft, setSubQuotaDraft] = useState(() => quotaDraft(member.subscription_quota));
  const [relayQuotaDraft, setRelayQuotaDraft] = useState(() => quotaDraft(member.relay_quota));

  // Relay assignment modal
  const [relayDialogOpen, setRelayDialogOpen] = useState(false);
  const [availableRelays, setAvailableRelays] = useState<RelayRoute[] | null>(null);
  const [loadingRelays, setLoadingRelays] = useState(false);

  // Subscription link & security state
  const [issuedLink, setIssuedLink] = useState<{
    subId: string;
    url: string;
    formatUrls: Partial<Record<SubscriptionFormat, string>>;
  } | null>(null);
  const [loadingLink, setLoadingLink] = useState(false);
  const [selectedFormat, setSelectedFormat] = useState<'auto' | SubscriptionFormat>('auto');
  const [showQr, setShowQr] = useState(false);

  // Rules & port editing
  const [ruleIds, setRuleIds] = useState<string[]>(member.subscription?.rule_ids ?? []);
  const [mihomoPort, setMihomoPort] = useState(String(member.subscription?.mihomo_port ?? 7890));

  // Access logs
  const [accessLogs, setAccessLogs] = useState<MemberAccessLog[] | null>(null);
  const [loadingAccess, setLoadingAccess] = useState(false);
  const accessAbortRef = useRef<AbortController | null>(null);
  const linkAbortRef = useRef<AbortController | null>(null);

  const sub = member.subscription;
  const hasBatchedGrants = sub?.services.some(
    (service) => service.shared_users && service.engine === 'sing-box',
  );
  const restartImpact = '应用 sing-box 共享授权时，同实例的现有连接会断开。';

  // Reset local form states when switching members or loading a newer server version
  useEffect(() => {
    setEditingQuota(false);
    setSubQuotaDraft(quotaDraft(member.subscription_quota));
    setRelayQuotaDraft(quotaDraft(member.relay_quota));
    setRuleIds(member.subscription?.rule_ids ?? []);
    setMihomoPort(String(member.subscription?.mihomo_port ?? 7890));
    setShowQr(false);
    setSelectedFormat('auto');
    setIssuedLink((prev) => (prev?.subId === member.subscription?.id ? prev : null));
    setAccessLogs(null);
  }, [member]);

  useEffect(
    () => () => {
      accessAbortRef.current?.abort();
      linkAbortRef.current?.abort();
    },
    [],
  );

  const loadLink = useCallback(
    async (subId: string) => {
      linkAbortRef.current?.abort();
      const controller = new AbortController();
      linkAbortRef.current = controller;
      setLoadingLink(true);
      try {
        const res = await getMemberSubscriptionLink(member.id, controller.signal);
        if (controller.signal.aborted) return;
        if (!res.url) throw new Error('订阅链接响应缺少链接。');
        setIssuedLink({ subId, url: res.url, formatUrls: res.format_urls ?? {} });
        return res.url;
      } catch (error) {
        if (!controller.signal.aborted) {
          toast({
            id: `member-link-${subId}`,
            type: 'error',
            title: '未能读取订阅链接',
            description: error instanceof Error ? error.message : '请刷新或轮换链接后重试。',
          });
        }
      } finally {
        if (!controller.signal.aborted) setLoadingLink(false);
      }
    },
    [member.id, toast],
  );

  const loadAccess = useCallback(async () => {
    accessAbortRef.current?.abort();
    const controller = new AbortController();
    accessAbortRef.current = controller;
    setLoadingAccess(true);
    try {
      const res = await listMemberSubscriptionAccess(member.id, controller.signal);
      if (!controller.signal.aborted) setAccessLogs(res.items);
    } catch (error) {
      if (!controller.signal.aborted) {
        toast({
          id: `member-access-${member.id}`,
          type: 'error',
          title: '未能读取拉取记录',
          description: error instanceof Error ? error.message : '请刷新重试。',
        });
      }
    } finally {
      if (!controller.signal.aborted) setLoadingAccess(false);
    }
  }, [member.id, toast]);

  useEffect(() => {
    if (tab === 'security' && sub && !sub.revoked && issuedLink?.subId !== sub.id) {
      void loadLink(sub.id);
    }
  }, [tab, sub, issuedLink?.subId, loadLink]);

  useEffect(() => {
    if (tab === 'access' && sub && accessLogs === null) {
      void loadAccess();
    }
  }, [tab, sub, accessLogs, loadAccess]);

  async function quickCopyLink() {
    if (!sub || sub.revoked || busy) return;
    setBusy(true);
    try {
      const url = issuedLink?.subId === sub.id ? issuedLink.url : await loadLink(sub.id);
      if (!url) return;
      if (await copy(url)) {
        toast({ id: 'copy-sub-link', type: 'success', title: '已复制个人订阅链接' });
      } else {
        toast({
          id: 'copy-sub-link',
          type: 'error',
          title: '未能复制订阅链接',
          description: '请在链接与安全中手动复制。',
        });
      }
    } finally {
      setBusy(false);
    }
  }

  async function handleActivateSub() {
    if (busy) return;
    setBusy(true);
    try {
      const enabledRuleIds = (rules ?? []).filter((r) => r.enabled).map((r) => r.id);
      const res: MemberOnboardResponse = await activateMemberSubscription(session, member.id, {
        mihomo_port: 7890,
        rule_ids: enabledRuleIds.length ? enabledRuleIds : undefined,
      });
      if (res.member.subscription && res.url) {
        setIssuedLink({
          subId: res.member.subscription.id,
          url: res.url,
          formatUrls: res.format_urls ?? {},
        });
      }
      onUpdated(res.member);
      onReloadList();
      toast({
        id: `activate-sub-${member.id}`,
        type: 'success',
        title: `已为 ${member.username} 开通个人订阅`,
        description: '现在可以直接添加共享代理服务并分发订阅链接。',
      });
    } catch (error) {
      toast({
        id: `activate-sub-${member.id}`,
        type: 'error',
        title: '未能开通个人订阅',
        description: error instanceof Error ? error.message : '请先确认已有启用的分发规则。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function handleToggleEnabled() {
    if (busy) return;
    setBusy(true);
    try {
      const nextDisabled = !member.disabled;
      const updated = await setMemberStatus(session, member.id, member.version, nextDisabled);
      onUpdated(updated);
      onReloadList();
      setConfirm(null);
      toast({
        id: `member-status-${member.id}`,
        type: nextDisabled ? 'info' : 'success',
        title: nextDisabled ? `已禁用 ${member.username}` : `已重新启用 ${member.username}`,
        description: nextDisabled
          ? '订阅拉取已立即阻断，已提交节点凭据撤销。'
          : '有效额度与已发布服务的个人凭据将自动恢复。',
      });
    } catch (error) {
      toast({
        id: `member-status-${member.id}`,
        type: 'error',
        title: '未能更新账号状态',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function handleSaveQuota(event: React.FormEvent) {
    event.preventDefault();
    if (busy) return;
    setBusy(true);
    try {
      const nextSubQuota = quotaPolicy(subQuotaDraft);
      const nextRelayQuota = quotaPolicy(relayQuotaDraft);
      await saveMemberAllocation(session, member.id, {
        version: member.version,
        subscription_quota: nextSubQuota,
        relay_quota: nextRelayQuota,
        relay_route_ids: member.relay_route_ids,
      });
      setEditingQuota(false);
      onReloadList();
      toast({
        id: `member-quota-${member.id}`,
        type: 'success',
        title: '额度与有效期已更新',
        description: '当期已用量保持连续，恢复可用后将自动与节点重新核对。',
      });
    } catch (error) {
      toast({
        id: `member-quota-${member.id}`,
        type: 'error',
        title: '未能保存额度设置',
        description: error instanceof Error ? error.message : '请检查输入后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function openRelayAssignDialog() {
    setRelayDialogOpen(true);
    setLoadingRelays(true);
    const controller = new AbortController();
    try {
      const page = await listRelays(undefined, undefined, '', controller.signal);
      setAvailableRelays(page.items);
    } catch (error) {
      toast({
        id: 'member-relays-load',
        type: 'error',
        title: '未能读取中转线路',
        description: error instanceof Error ? error.message : '请稍后重试。',
      });
    } finally {
      setLoadingRelays(false);
    }
  }

  async function assignRelay(relayId: string) {
    if (busy) return;
    setBusy(true);
    try {
      await saveMemberAllocation(session, member.id, {
        version: member.version,
        subscription_quota: {
          limit_bytes: member.subscription_quota.limit_bytes,
          reset_day: member.subscription_quota.reset_day,
          expires_at: member.subscription_quota.expires_at,
        },
        relay_quota: {
          limit_bytes: member.relay_quota.limit_bytes,
          reset_day: member.relay_quota.reset_day,
          expires_at: member.relay_quota.expires_at,
        },
        relay_route_ids: [...member.relay_route_ids, relayId],
      });
      setRelayDialogOpen(false);
      onReloadList();
      toast({
        id: `relay-assign-${relayId}`,
        type: 'success',
        title: '已分配独享中转线路',
        description: '入口流量计入中转额度，落地流量计入订阅额度。',
      });
    } catch (error) {
      toast({
        id: `relay-assign-${relayId}`,
        type: 'error',
        title: '未能分配中转线路',
        description: error instanceof Error ? error.message : '线路可能已归属其他用户或尚未就绪。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function moveGrant(index: number, delta: number) {
    if (!sub || busy) return;
    const target = index + delta;
    if (target < 0 || target >= sub.services.length) return;
    const reordered = [...sub.services];
    [reordered[index], reordered[target]] = [reordered[target], reordered[index]];
    setBusy(true);
    try {
      const updated = await updateMemberSubscription(session, member.id, {
        name: sub.name,
        mihomo_port: sub.mihomo_port,
        rule_ids: sub.rule_ids,
        services: reordered.map(({ node_id, engine_id, service_id }) => ({
          node_id,
          engine_id,
          service_id,
        })),
        version: sub.version,
      });
      onUpdated(updated);
      onReloadList();
      toast({ id: 'grant-reorder', type: 'success', title: '导出顺序已更新' });
    } catch (error) {
      toast({
        id: 'grant-reorder',
        type: 'error',
        title: '未能调整导出顺序',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function saveRulesAndPort(event: React.FormEvent) {
    event.preventDefault();
    if (!sub || busy) return;
    const port = Number(mihomoPort);
    if (!Number.isInteger(port) || port < 1 || port > 65535 || ruleIds.length === 0) {
      toast({
        id: 'member-rules-save',
        type: 'error',
        title: '请检查分发规则与端口',
        description: '至少保留一条启用规则，端口需为 1 到 65535。',
      });
      return;
    }
    setBusy(true);
    try {
      const updated = await updateMemberSubscription(session, member.id, {
        name: sub.name,
        mihomo_port: port,
        rule_ids: ruleIds,
        services: sub.services.map(({ node_id, engine_id, service_id }) => ({
          node_id,
          engine_id,
          service_id,
        })),
        version: sub.version,
      });
      onUpdated(updated);
      onReloadList();
      if (!sub.revoked) void loadLink(sub.id);
      toast({ id: 'member-rules-save', type: 'success', title: '分发规则与端口已保存' });
    } catch (error) {
      toast({
        id: 'member-rules-save',
        type: 'error',
        title: '未能保存规则配置',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function executeConfirm() {
    if (!confirm || busy) return;
    if (confirm.kind === 'disable') {
      await handleToggleEnabled();
      return;
    }
    setBusy(true);
    try {
      if (confirm.kind === 'rotate-grant' && confirm.grant.grant_version) {
        await rotateMemberGrant(
          session,
          member.id,
          confirm.grant.engine_id,
          confirm.grant.service_id,
          confirm.grant.grant_version,
        );
        onReloadList();
        toast({
          id: 'member-grant-rotate',
          type: 'success',
          title: '已提交个人凭据轮换',
          description: '仅更新该用户在此服务的 UUID，不影响其他服务及其他客户。',
        });
      } else if (confirm.kind === 'unlink-grant') {
        const updated = await removeMemberGrant(
          session,
          member.id,
          confirm.grant.engine_id,
          confirm.grant.service_id,
        );
        onUpdated(updated);
        onReloadList();
        toast({
          id: 'member-grant-unlink',
          type: 'success',
          title: '已取消服务关联',
          description: '分发资格已关闭，已提交节点撤销。',
        });
      } else if ((confirm.kind === 'rotate-link' || confirm.kind === 'revoke-link') && sub) {
        const result = await changeMemberSubscriptionLink(
          session,
          member.id,
          sub.version,
          confirm.kind === 'rotate-link' ? 'rotate' : 'revoke',
        );
        onUpdated(result.member);
        if (confirm.kind === 'rotate-link' && result.url) {
          setIssuedLink({ subId: sub.id, url: result.url, formatUrls: result.format_urls ?? {} });
          toast({
            id: 'member-link-rotate',
            type: 'success',
            title: '已签发新订阅链接',
            description: '旧链接已立即失效，已下载客户端的节点凭据未改动。',
          });
        } else if (confirm.kind === 'revoke-link') {
          setIssuedLink(null);
          toast({ id: 'member-link-revoke', type: 'success', title: '订阅链接已吊销' });
        }
        onReloadList();
      } else if (confirm.kind === 'lockdown' && sub) {
        const result = await lockdownMemberSubscription(session, member.id, sub.version);
        onUpdated(result.member);
        if (result.member.subscription) {
          setIssuedLink({
            subId: result.member.subscription.id,
            url: result.url,
            formatUrls: result.format_urls,
          });
        }
        onReloadList();
        toast({
          id: 'member-lockdown',
          type: 'success',
          title: '已执行泄露一键止损',
          description: `新订阅链接已签发，并同步提交 ${result.rotated_count} 份共享入站凭据轮换。`,
        });
      } else if (confirm.kind === 'unassign-relay') {
        await saveMemberAllocation(session, member.id, {
          version: member.version,
          subscription_quota: {
            limit_bytes: member.subscription_quota.limit_bytes,
            reset_day: member.subscription_quota.reset_day,
            expires_at: member.subscription_quota.expires_at,
          },
          relay_quota: {
            limit_bytes: member.relay_quota.limit_bytes,
            reset_day: member.relay_quota.reset_day,
            expires_at: member.relay_quota.expires_at,
          },
          relay_route_ids: member.relay_route_ids.filter((id) => id !== confirm.relayId),
        });
        onReloadList();
        toast({ id: 'relay-unassign', type: 'success', title: '已解除独享中转归属' });
      } else if (confirm.kind === 'clear-access' && sub) {
        await clearMemberSubscriptionAccess(session, member.id);
        setAccessLogs([]);
        onReloadList();
        toast({ id: 'member-access-clear', type: 'success', title: '已清除拉取记录' });
      }
      setConfirm(null);
    } catch (error) {
      toast({
        id: 'member-confirm-error',
        type: 'error',
        title: '操作未完成',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  const firstAvailable = sub?.services.find((s) => s.status === 'available');
  const firstAvailableKey = firstAvailable ? serviceRefKey(firstAvailable) : null;

  const currentUrl =
    issuedLink && sub && issuedLink.subId === sub.id
      ? selectedFormat === 'auto'
        ? issuedLink.url
        : (issuedLink.formatUrls[selectedFormat] ?? `${issuedLink.url}?format=${selectedFormat}`)
      : '';

  const rulesDirty =
    Boolean(sub) &&
    (mihomoPort !== String(sub?.mihomo_port ?? 7890) ||
      JSON.stringify([...ruleIds].sort()) !== JSON.stringify([...(sub?.rule_ids ?? [])].sort()));

  const confirmDialogMeta = (() => {
    if (!confirm) return null;
    switch (confirm.kind) {
      case 'disable':
        return {
          title: `禁用用户 ${member.username}？`,
          description: `立即停止该用户的订阅访问，并提交个人凭据撤销。${hasBatchedGrants ? restartImpact : ''}`,
          label: '确认禁用用户',
          danger: true,
        };
      case 'rotate-grant':
        return {
          title: `轮换 ${member.username} 在 ${confirm.grant.service_name || confirm.grant.service_id} 的个人凭据？`,
          description:
            confirm.grant.engine === 'sing-box'
              ? `当前凭据将停止分发，节点确认后订阅才会提供新凭据。${restartImpact}`
              : '节点确认后，旧凭据的新连接会被拒绝。已建立会话可自然结束，当期用量保持连续。',
          label: '确认轮换凭据',
          danger: true,
        };
      case 'unlink-grant':
        return {
          title: `取消关联 ${confirm.grant.service_name || confirm.grant.service_id}？`,
          description: `立即停止分发此服务并提交个人凭据撤销。历史用量保留在当期额度中。${confirm.grant.engine === 'sing-box' ? restartImpact : ''}`,
          label: '确认取消关联',
          danger: true,
        };
      case 'rotate-link':
        return {
          title: sub?.revoked ? '签发新订阅链接？' : '仅轮换订阅链接？',
          description: sub?.revoked
            ? `将为 ${member.username} 签发新链接，恢复门户访问与配置拉取。`
            : '旧链接立即失效。客户端已保存的入站凭据仍可连接，如需一并轮换请使用“泄露一键止损”。',
          label: sub?.revoked ? '签发新链接' : '确认仅轮换链接',
          danger: false,
        };
      case 'revoke-link':
        return {
          title: '吊销订阅链接？',
          description:
            '立即停止门户访问与配置拉取，保留用户已关联的服务。客户端已保存的节点凭据仍可能连接。',
          label: '确认吊销链接',
          danger: true,
        };
      case 'lockdown':
        return {
          title: `对 ${member.username} 执行泄露一键止损？`,
          description: `作废旧链接并签发新链接，同时提交全部 ${sub?.services.filter((s) => s.shared_users).length ?? 0} 份共享凭据轮换。当期用量保持连续。${hasBatchedGrants ? restartImpact : ''}`,
          label: '确认一键止损',
          danger: true,
        };
      case 'unassign-relay':
        return {
          title: `解除独享中转 ${confirm.relayName} 的归属？`,
          description: '解除后立即停止向该用户导出此入口，并通知入口节点限制新连接。',
          label: '确认解除分配',
          danger: true,
        };
      case 'clear-access':
        return {
          title: '清除拉取记录？',
          description: `将清除 ${member.username} 的全部最近拉取记录与摘要。`,
          label: '确认清除记录',
          danger: true,
        };
    }
  })();

  async function removeMemberTag(tagId: string, tagName: string) {
    if (busy) return;
    setBusy(true);
    try {
      const nextIds = (member.tags ?? []).filter((t) => t.id !== tagId).map((t) => t.id);
      const updated = await setMemberTags(session, member.id, nextIds);
      onUpdated(updated);
      onReloadList();
      toast({
        id: `member-tag-remove-${tagId}`,
        type: 'info',
        title: `已移除标签「${tagName}」`,
      });
    } catch (error) {
      toast({
        id: `member-tag-remove-err-${tagId}`,
        type: 'error',
        title: '未能移除标签',
        description: error instanceof Error ? error.message : '请稍后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  return (
    <div className="flex min-w-0 flex-col space-y-5">
      {/* Identity & Tags Header Card */}
      <section aria-label="用户信息与标签" className="v-card space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h2 className="break-all text-(length:--text-lg) font-medium text-foreground">
                {member.username}
              </h2>
              {member.disabled ? (
                <Badge size="sm" pill tone="danger">
                  账号已禁用
                </Badge>
              ) : sub ? (
                sub.revoked ? (
                  <Badge size="sm" pill tone="warning">
                    链接已吊销
                  </Badge>
                ) : (
                  <Badge size="sm" pill tone="success">
                    个人订阅已开通
                  </Badge>
                )
              ) : (
                <Badge size="sm" pill tone="neutral">
                  未开通个人订阅
                </Badge>
              )}
            </div>
            <p className="break-all text-(length:--text-xs) tabular-nums text-text-secondary">
              {member.email || '未设置邮箱'}，创建于{' '}
              {new Date(member.created_at).toLocaleDateString()}
            </p>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {sub && !sub.revoked && !member.disabled && (
              <Button
                type="button"
                size="sm"
                variant="secondary"
                disabled={busy}
                onClick={() => void quickCopyLink()}
              >
                <Copy size={14} strokeWidth={1.75} aria-hidden="true" />
                复制订阅链接
              </Button>
            )}
            {!sub && !member.disabled && (
              <Button
                type="button"
                size="sm"
                loading={busy}
                onClick={() => void handleActivateSub()}
              >
                <Plus size={14} strokeWidth={1.75} aria-hidden="true" />
                立即开通个人订阅
              </Button>
            )}
            <Button
              type="button"
              size="sm"
              variant={member.disabled ? 'secondary' : 'ghost'}
              disabled={busy}
              onClick={() =>
                member.disabled ? void handleToggleEnabled() : setConfirm({ kind: 'disable' })
              }
            >
              {member.disabled ? '重新启用账号' : '禁用账号'}
            </Button>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-1.5 border-t-[1px] border-border-subtle pt-3">
          <span className="mr-1 inline-flex items-center gap-1 text-(length:--text-xs) text-text-secondary">
            <Tag size={13} strokeWidth={1.75} aria-hidden="true" />
            标签
          </span>
          {(member.tags ?? []).length === 0 && (
            <span className="text-(length:--text-xs) text-text-secondary">未设置</span>
          )}
          {(member.tags ?? []).map((tag) => (
            <span
              key={tag.id}
              className={`inline-flex items-center gap-1 rounded-full border-[1px] py-0.5 pr-1.5 pl-2.5 text-(length:--text-xs) ${memberTagPillClass(tag.tone)}`}
            >
              <span>{tag.name}</span>
              <button
                type="button"
                disabled={busy}
                aria-label={`移除标签 ${tag.name}`}
                onClick={() => void removeMemberTag(tag.id, tag.name)}
                className="rounded-full p-0.5 transition-colors hover:bg-surface/70 disabled:opacity-50"
              >
                <X size={11} strokeWidth={2} aria-hidden="true" />
              </button>
            </span>
          ))}
          <MemberTagPopover
            session={session}
            memberId={member.id}
            memberName={member.username}
            memberTags={member.tags ?? []}
            allTags={allTags}
            onUpdated={onUpdated}
            onCatalogChanged={onReloadList}
          />
        </div>
      </section>

      {/* Tab Body */}
      <div className="min-w-0">
        {tab === 'grants' && (
          <div className="grid grid-cols-1 items-start gap-5 xl:grid-cols-12">
            <div className="min-w-0 xl:col-span-7">
              {!sub ? (
                <div className="v-card space-y-3 py-8 text-center">
                  <p className="text-(length:--text-sm) font-medium text-foreground">
                    尚未开通个人订阅
                  </p>
                  <p className="mx-auto max-w-md text-(length:--text-xs) text-text-secondary">
                    开通后系统将为 {member.username} 建立专属下载入口，并可直接关联共享代理服务。
                  </p>
                  {!member.disabled && (
                    <Button loading={busy} onClick={() => void handleActivateSub()}>
                      立即开通个人订阅
                    </Button>
                  )}
                </div>
              ) : (
                <section aria-label="已关联代理服务" className="v-card space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <div>
                      <h3 className="text-(length:--text-sm) font-medium text-foreground">
                        已关联代理服务
                      </h3>
                      <p className="text-(length:--text-xs) text-text-secondary">
                        按当前顺序导出，首位可用服务作为默认节点。
                      </p>
                    </div>
                    <Button
                      type="button"
                      size="sm"
                      disabled={busy || member.disabled}
                      onClick={() => setPickerOpen(true)}
                    >
                      <Plus size={14} strokeWidth={1.75} aria-hidden="true" />
                      添加服务
                    </Button>
                  </div>

                  {sub.services.length === 0 ? (
                    <div className="rounded-(--radius-control) border-[1px] border-dashed border-border p-6 text-center text-(length:--text-xs) text-text-secondary">
                      尚未关联服务，点击右上角“添加服务”开通授权。
                    </div>
                  ) : (
                    <ol className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border">
                      {sub.services.map((svc, idx) => {
                        const key = serviceRefKey(svc);
                        const isDefault = key === firstAvailableKey;
                        const { label, tone } = grantStatusBadge(svc.status, svc.reason, '可导出');
                        return (
                          <li key={key} className="space-y-2.5 p-3.5">
                            <div className="flex flex-wrap items-start justify-between gap-2">
                              <div className="min-w-0 flex-1 space-y-1">
                                <div className="flex flex-wrap items-center gap-2">
                                  <span className="w-4 text-(length:--text-xs) tabular-nums text-text-secondary">
                                    {idx + 1}
                                  </span>
                                  <span className="break-all text-(length:--text-sm) font-medium text-foreground">
                                    {svc.service_name || svc.service_id}
                                  </span>
                                  {isDefault && (
                                    <Badge size="sm" tone="info">
                                      默认节点
                                    </Badge>
                                  )}
                                  {svc.shared_users ? (
                                    <Badge size="sm" tone="neutral" className="tabular-nums">
                                      {svc.grant_version
                                        ? `共享凭据 v${svc.grant_version}`
                                        : '共享凭据'}
                                    </Badge>
                                  ) : (
                                    <Badge size="sm" tone="neutral">
                                      服务级凭据
                                    </Badge>
                                  )}
                                </div>
                                <p className="break-all pl-6 font-mono text-(length:--text-xs) text-text-secondary tabular-nums">
                                  {svc.node_name || svc.node_id} / {svc.engine}
                                  {svc.public_host
                                    ? ` / ${svc.public_host}:${svc.public_port}`
                                    : ''}
                                </p>
                              </div>
                              <Badge role="status" tone={tone} className="shrink-0">
                                {label}
                              </Badge>
                            </div>

                            <div className="flex flex-wrap items-center justify-between gap-2 pl-6">
                              <div className="min-w-0 space-y-0.5 text-(length:--text-xs)">
                                {svc.status !== 'available' && svc.reason !== 'grant_suspended' && (
                                  <p className="text-text-secondary">
                                    {unavailableReasonLabel(svc.reason)}
                                  </p>
                                )}
                                {svc.shared_users &&
                                  (svc.meter_sampled_at || svc.used_bytes > 0) && (
                                    <p className="tabular-nums text-text-secondary">
                                      已观测 {bytes(svc.used_bytes)}
                                      {svc.meter_sampled_at &&
                                        `，最近计量 ${new Date(svc.meter_sampled_at).toLocaleString()}`}
                                    </p>
                                  )}
                                {Boolean(svc.observed_version) &&
                                  svc.observed_version !== svc.grant_version && (
                                    <p className="tabular-nums text-text-secondary">
                                      节点已确认 v{svc.observed_version}
                                    </p>
                                  )}
                                {svc.sing_box_min_version && (
                                  <p className="text-text-secondary">
                                    sing-box 最低版本 {svc.sing_box_min_version}
                                  </p>
                                )}
                                {svc.incompatible_formats.length > 0 && (
                                  <p className="text-(--status-warning-text)">
                                    不兼容格式：{svc.incompatible_formats.join('、')}
                                  </p>
                                )}
                              </div>

                              <div className="flex flex-wrap items-center gap-1.5">
                                {svc.shared_users && Boolean(svc.grant_version) && (
                                  <Button
                                    type="button"
                                    size="sm"
                                    variant="secondary"
                                    disabled={busy}
                                    onClick={() => setConfirm({ kind: 'rotate-grant', grant: svc })}
                                  >
                                    <KeyRound size={13} strokeWidth={1.75} aria-hidden="true" />
                                    轮换凭据
                                  </Button>
                                )}
                                {sub.services.length > 1 && (
                                  <>
                                    <Button
                                      type="button"
                                      size="sm"
                                      variant="ghost"
                                      disabled={busy || idx === 0}
                                      aria-label={`上移 ${svc.service_name || svc.service_id}`}
                                      onClick={() => void moveGrant(idx, -1)}
                                    >
                                      <ArrowUp size={14} strokeWidth={1.75} aria-hidden="true" />
                                    </Button>
                                    <Button
                                      type="button"
                                      size="sm"
                                      variant="ghost"
                                      disabled={busy || idx === sub.services.length - 1}
                                      aria-label={`下移 ${svc.service_name || svc.service_id}`}
                                      onClick={() => void moveGrant(idx, 1)}
                                    >
                                      <ArrowDown size={14} strokeWidth={1.75} aria-hidden="true" />
                                    </Button>
                                  </>
                                )}
                                <Button
                                  type="button"
                                  size="sm"
                                  variant="ghost"
                                  disabled={busy}
                                  aria-label={`取消关联 ${svc.service_name || svc.service_id}`}
                                  onClick={() => setConfirm({ kind: 'unlink-grant', grant: svc })}
                                >
                                  <X size={14} strokeWidth={1.75} aria-hidden="true" />
                                  取消关联
                                </Button>
                              </div>
                            </div>
                          </li>
                        );
                      })}
                    </ol>
                  )}
                </section>
              )}
            </div>

            {/* Exclusive Relays */}
            <section aria-label="独享中转线路" className="v-card min-w-0 space-y-4 xl:col-span-5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div>
                  <h3 className="text-(length:--text-sm) font-medium text-foreground">
                    独享中转线路（Realm）
                  </h3>
                  <p className="text-(length:--text-xs) text-text-secondary">
                    中转入口显式归属一位用户，入口字节计入中转额度，落地字节计入订阅额度。
                  </p>
                </div>
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  disabled={busy || member.disabled}
                  onClick={() => void openRelayAssignDialog()}
                >
                  <Plus size={14} strokeWidth={1.75} aria-hidden="true" />
                  分配中转
                </Button>
              </div>

              {member.relay_routes.length === 0 ? (
                <p className="rounded-(--radius-control) border-[1px] border-border bg-background px-4 py-3 text-(length:--text-xs) text-text-secondary">
                  尚未分配独享中转线路。用户可通过直连使用已关联落地服务。
                </p>
              ) : (
                <ul className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border">
                  {member.relay_routes.map((relay) => {
                    const explicit = member.relay_route_ids.includes(relay.id);
                    const tone: BadgeTone =
                      relay.status === 'available'
                        ? 'success'
                        : relay.status === 'pending'
                          ? 'warning'
                          : 'danger';
                    return (
                      <li
                        key={relay.id}
                        className="flex flex-wrap items-center justify-between gap-3 px-3.5 py-3"
                      >
                        <div className="min-w-0 space-y-1">
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="break-all text-(length:--text-sm) font-medium">
                              {relay.name || relay.id}
                            </span>
                            {relay.status && (
                              <Badge size="sm" tone={tone}>
                                {relay.status === 'available'
                                  ? '可用'
                                  : relay.status === 'pending'
                                    ? '待生效'
                                    : '已暂停'}
                              </Badge>
                            )}
                          </div>
                          <p className="font-mono text-(length:--text-xs) text-text-secondary tabular-nums">
                            {relay.public_host && relay.public_port
                              ? endpointText({ host: relay.public_host, port: relay.public_port })
                              : '尚无已确认公网入口'}
                          </p>
                          {relay.reason && (
                            <p className="text-(length:--text-xs) text-(--danger)">
                              {unavailableReasonLabel(relay.reason)}
                            </p>
                          )}
                        </div>
                        {explicit && (
                          <Button
                            type="button"
                            size="sm"
                            variant="ghost"
                            disabled={busy}
                            onClick={() =>
                              setConfirm({
                                kind: 'unassign-relay',
                                relayId: relay.id,
                                relayName: relay.name || relay.id,
                              })
                            }
                          >
                            解除分配
                          </Button>
                        )}
                      </li>
                    );
                  })}
                </ul>
              )}
            </section>
          </div>
        )}

        {tab === 'quota' && (
          <div className="v-card space-y-5">
            <div className="flex flex-wrap items-center justify-between gap-2">
              <div>
                <h3 className="text-(length:--text-sm) font-medium text-foreground">
                  双额度策略与当期用量
                </h3>
                <p className="text-(length:--text-xs) text-text-secondary">
                  十进制 GB 输入（1 GB = 1,000,000,000 字节），每月 UTC 00:00（北京时间
                  08:00）切账，短月取月末。
                </p>
              </div>
              {!editingQuota && (
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => {
                    setSubQuotaDraft(quotaDraft(member.subscription_quota));
                    setRelayQuotaDraft(quotaDraft(member.relay_quota));
                    setEditingQuota(true);
                  }}
                >
                  调整额度与有效期
                </Button>
              )}
            </div>

            {editingQuota ? (
              <form
                onSubmit={(e) => void handleSaveQuota(e)}
                className="space-y-5 rounded-(--radius-control) border-[1px] border-border bg-background p-4"
              >
                <div className="grid gap-6 sm:grid-cols-2">
                  <QuotaFields
                    label="订阅额度（共享落地）"
                    draft={subQuotaDraft}
                    initial={member.subscription_quota}
                    onChange={setSubQuotaDraft}
                  />
                  <QuotaFields
                    label="中转额度（独享入口）"
                    draft={relayQuotaDraft}
                    initial={member.relay_quota}
                    onChange={setRelayQuotaDraft}
                  />
                </div>
                <div className="flex flex-wrap items-center justify-between gap-3 border-t-[1px] border-border-subtle pt-3">
                  <span className="text-(length:--text-xs) text-text-secondary">
                    修改重置日或上限均保留当期已用量。
                  </span>
                  <div className="flex items-center gap-2">
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      disabled={busy}
                      onClick={() => setEditingQuota(false)}
                    >
                      取消
                    </Button>
                    <Button type="submit" size="sm" loading={busy}>
                      保存额度设置
                    </Button>
                  </div>
                </div>
              </form>
            ) : (
              <div className="grid gap-4 sm:grid-cols-2">
                <section className="space-y-3 rounded-(--radius-control) border-[1px] border-border bg-background p-4">
                  <div className="flex items-center justify-between gap-2">
                    <h4 className="text-(length:--text-xs) font-medium text-foreground">
                      订阅额度（共享落地）
                    </h4>
                    <Badge size="sm" tone={quotaTone(member.subscription_quota.status)}>
                      {quotaStatus[member.subscription_quota.status]}
                    </Badge>
                  </div>
                  <p className="text-(length:--text-lg) font-medium tabular-nums text-foreground">
                    {bytes(member.subscription_quota.used_bytes)}
                    <span className="ml-1.5 text-(length:--text-xs) font-normal text-text-secondary">
                      /{' '}
                      {member.subscription_quota.limit_bytes
                        ? bytes(member.subscription_quota.limit_bytes)
                        : '不限量'}
                    </span>
                  </p>
                  <QuotaProgress quota={member.subscription_quota} />
                  <dl className="space-y-1 pt-1 text-(length:--text-xs) text-text-secondary">
                    <div className="flex justify-between gap-2">
                      <dt>月重置日</dt>
                      <dd className="tabular-nums text-foreground">
                        每月 {member.subscription_quota.reset_day} 日 UTC
                      </dd>
                    </div>
                    <div className="flex justify-between gap-2">
                      <dt>有效期</dt>
                      <dd className="tabular-nums text-foreground">
                        {member.subscription_quota.expires_at
                          ? `至 ${member.subscription_quota.expires_at}（含当天）`
                          : '长期有效'}
                      </dd>
                    </div>
                    <div className="flex justify-between gap-2">
                      <dt>耗尽影响</dt>
                      <dd className="text-foreground">暂停落地授权与依赖中转</dd>
                    </div>
                  </dl>
                </section>

                <section className="space-y-3 rounded-(--radius-control) border-[1px] border-border bg-background p-4">
                  <div className="flex items-center justify-between gap-2">
                    <h4 className="text-(length:--text-xs) font-medium text-foreground">
                      中转额度（独享入口）
                    </h4>
                    <Badge
                      size="sm"
                      tone={
                        member.relay_routes.length === 0
                          ? 'neutral'
                          : quotaTone(member.relay_quota.status)
                      }
                    >
                      {member.relay_routes.length === 0
                        ? '未分配中转'
                        : quotaStatus[member.relay_quota.status]}
                    </Badge>
                  </div>
                  <p className="text-(length:--text-lg) font-medium tabular-nums text-foreground">
                    {bytes(member.relay_quota.used_bytes)}
                    <span className="ml-1.5 text-(length:--text-xs) font-normal text-text-secondary">
                      /{' '}
                      {member.relay_quota.limit_bytes
                        ? bytes(member.relay_quota.limit_bytes)
                        : '不限量'}
                    </span>
                  </p>
                  <QuotaProgress quota={member.relay_quota} />
                  <dl className="space-y-1 pt-1 text-(length:--text-xs) text-text-secondary">
                    <div className="flex justify-between gap-2">
                      <dt>月重置日</dt>
                      <dd className="tabular-nums text-foreground">
                        每月 {member.relay_quota.reset_day} 日 UTC
                      </dd>
                    </div>
                    <div className="flex justify-between gap-2">
                      <dt>有效期</dt>
                      <dd className="tabular-nums text-foreground">
                        {member.relay_quota.expires_at
                          ? `至 ${member.relay_quota.expires_at}（含当天）`
                          : '长期有效'}
                      </dd>
                    </div>
                    <div className="flex justify-between gap-2">
                      <dt>耗尽影响</dt>
                      <dd className="text-foreground">仅暂停中转入口，保留直连</dd>
                    </div>
                  </dl>
                </section>
              </div>
            )}

            <div className="space-y-1 rounded-(--radius-control) border-[1px] border-border bg-surface-muted/40 p-3.5 text-(length:--text-xs) text-text-secondary">
              <p className="font-medium text-foreground">计量边界说明</p>
              <p>
                同一业务流经独享 Realm
                入口访问共享落地时，入口实测字节记入中转额度，落地凭据字节记入订阅额度，两类额度不可相加。有限额度超过
                10 分钟未取得有效读数将触发保护性暂停。
              </p>
            </div>
          </div>
        )}

        {tab === 'security' && (
          <div className="space-y-5">
            {!sub ? (
              <div className="v-card py-8 text-center text-(length:--text-sm) text-text-secondary">
                尚未开通个人订阅，开通后可查看链接并管理安全轮换。
              </div>
            ) : (
              <>
                <section aria-label="个人订阅链接" className="v-card space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="text-(length:--text-sm) font-medium text-foreground">
                      个人订阅链接
                    </h3>
                    <Badge size="sm" tone={sub.revoked ? 'warning' : 'success'}>
                      {sub.revoked ? '已吊销' : '有效令牌'}
                    </Badge>
                  </div>

                  {sub.revoked ? (
                    <p className="text-(length:--text-xs) text-text-secondary">
                      签发新链接以恢复门户访问与配置拉取。
                    </p>
                  ) : loadingLink && !currentUrl ? (
                    <InitialSkeleton label="正在读取个人订阅链接" lines={2} />
                  ) : currentUrl ? (
                    <div className="space-y-3">
                      <div className="flex flex-wrap gap-1.5">
                        <button
                          type="button"
                          onClick={() => setSelectedFormat('auto')}
                          className={`rounded-(--radius-control) border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors ${
                            selectedFormat === 'auto'
                              ? 'border-(--table-row-selected-border) bg-(--accent-subtle) font-medium text-foreground'
                              : 'border-border bg-surface text-text-secondary hover:text-foreground'
                          }`}
                        >
                          自动识别
                        </button>
                        {subscriptionFormats.map((fmt) => {
                          const enabled = Boolean(issuedLink?.formatUrls[fmt.value]);
                          if (!enabled) return null;
                          const active = selectedFormat === fmt.value;
                          return (
                            <button
                              key={fmt.value}
                              type="button"
                              onClick={() => setSelectedFormat(fmt.value)}
                              className={`rounded-(--radius-control) border-[1px] px-2.5 py-1 text-(length:--text-xs) transition-colors ${
                                active
                                  ? 'border-(--table-row-selected-border) bg-(--accent-subtle) font-medium text-foreground'
                                  : 'border-border bg-surface text-text-secondary hover:text-foreground'
                              }`}
                            >
                              {fmt.label}
                            </button>
                          );
                        })}
                      </div>

                      <div className="flex flex-wrap items-center gap-2">
                        <div className="min-w-0 flex-1">
                          <Input
                            label="个人订阅链接"
                            hideLabel
                            readOnly
                            value={currentUrl}
                            onFocus={(e) => e.currentTarget.select()}
                          />
                        </div>
                        <CopyButton value={currentUrl} label="复制链接" />
                        <Button
                          type="button"
                          size="sm"
                          variant="secondary"
                          onClick={() => setShowQr((v) => !v)}
                        >
                          <QrCode size={14} strokeWidth={1.75} aria-hidden="true" />
                          {showQr ? '隐藏二维码' : '二维码'}
                        </Button>
                      </div>

                      {selectedFormat === 'auto' && (
                        <p className="text-(length:--text-xs) text-text-secondary">
                          在浏览器打开链接可查看订阅与额度。
                        </p>
                      )}

                      {showQr && (
                        <div className="flex flex-wrap items-center gap-4 rounded-(--radius-control) border-[1px] border-border bg-background p-4">
                          <div className="rounded-(--radius-control) border-[1px] border-border bg-white p-2.5">
                            <QRCode value={currentUrl} size={112} />
                          </div>
                          <div className="min-w-0 flex-1 space-y-1 text-(length:--text-xs) text-text-secondary">
                            <p className="font-medium text-foreground">客户端扫码导入</p>
                            <p>
                              同一账号在多设备导入均沿用同一份个人授权与流量计量，切勿分享给他人。
                            </p>
                          </div>
                        </div>
                      )}
                    </div>
                  ) : (
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      onClick={() => void loadLink(sub.id)}
                    >
                      读取订阅链接
                    </Button>
                  )}
                </section>

                {/* Security Response Matrix */}
                <section aria-label="安全响应与凭据轮换" className="v-card space-y-4">
                  <div>
                    <h3 className="text-(length:--text-sm) font-medium text-foreground">
                      安全响应与凭据轮换
                    </h3>
                    <p className="text-(length:--text-xs) text-text-secondary">
                      订阅链接与代理入站凭据可分别轮换。
                    </p>
                  </div>

                  <div className="grid gap-3 sm:grid-cols-3">
                    <div className="flex flex-col justify-between gap-3 rounded-(--radius-control) border-[1px] border-border bg-background p-3.5">
                      <div className="space-y-1">
                        <p className="text-(length:--text-xs) font-medium text-foreground">
                          {sub.revoked ? '签发新链接' : '仅轮换订阅链接'}
                        </p>
                        <p className="text-(length:--text-xs) text-text-secondary">
                          立即作废旧链接，客户端已保存的节点凭据仍可能连接。
                        </p>
                      </div>
                      <Button
                        type="button"
                        size="sm"
                        variant="secondary"
                        disabled={busy}
                        onClick={() => setConfirm({ kind: 'rotate-link' })}
                      >
                        <KeyRound size={14} strokeWidth={1.75} aria-hidden="true" />
                        {sub.revoked ? '签发新链接' : '轮换链接'}
                      </Button>
                    </div>

                    <div className="flex flex-col justify-between gap-3 rounded-(--radius-control) border-[1px] border-border bg-background p-3.5">
                      <div className="space-y-1">
                        <p className="text-(length:--text-xs) font-medium text-foreground">
                          吊销订阅链接
                        </p>
                        <p className="text-(length:--text-xs) text-text-secondary">
                          停止门户访问与配置拉取，保留用户已关联的服务。
                        </p>
                      </div>
                      <Button
                        type="button"
                        size="sm"
                        variant="secondary"
                        disabled={busy || sub.revoked}
                        onClick={() => setConfirm({ kind: 'revoke-link' })}
                      >
                        <Ban size={14} strokeWidth={1.75} aria-hidden="true" />
                        吊销链接
                      </Button>
                    </div>

                    <div className="flex flex-col justify-between gap-3 rounded-(--radius-control) border-[1px] border-(--danger) bg-background p-3.5">
                      <div className="space-y-1">
                        <p className="text-(length:--text-xs) font-medium text-(--danger)">
                          泄露一键止损
                        </p>
                        <p className="text-(length:--text-xs) text-text-secondary">
                          原子重签下载链接并轮换全部{' '}
                          {sub.services.filter((s) => s.shared_users).length} 份共享入站凭据。
                        </p>
                      </div>
                      <Button
                        type="button"
                        size="sm"
                        variant="danger"
                        disabled={busy}
                        onClick={() => setConfirm({ kind: 'lockdown' })}
                      >
                        <ShieldAlert size={14} strokeWidth={1.75} aria-hidden="true" />
                        执行一键止损
                      </Button>
                    </div>
                  </div>
                </section>

                {/* Client Rules & Mihomo Port */}
                <form onSubmit={(e) => void saveRulesAndPort(e)} className="v-card space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h3 className="text-(length:--text-sm) font-medium text-foreground">
                      客户端分发规则与端口
                    </h3>
                    {rulesDirty && (
                      <Button type="submit" size="sm" loading={busy}>
                        保存规则与端口
                      </Button>
                    )}
                  </div>
                  <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-4">
                    {(rules ?? []).map((rule) => {
                      const checked = ruleIds.includes(rule.id);
                      return (
                        <div
                          key={rule.id}
                          className={`rounded-(--radius-control) border-[1px] px-3 py-2 ${
                            checked
                              ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
                              : 'border-border-subtle bg-background'
                          }`}
                        >
                          <Checkbox
                            label={`${rule.name}${!rule.enabled ? '（已停用）' : ''}`}
                            description={rule.format}
                            checked={checked}
                            disabled={!rule.enabled && !checked}
                            onCheckedChange={(next) =>
                              setRuleIds((prev) =>
                                next === true
                                  ? [...prev, rule.id]
                                  : prev.filter((id) => id !== rule.id),
                              )
                            }
                          />
                        </div>
                      );
                    })}
                  </div>
                  <div className="max-w-52">
                    <Input
                      label="Mihomo 本机端口"
                      type="number"
                      min={1}
                      max={65535}
                      value={mihomoPort}
                      onChange={(e) => setMihomoPort(e.target.value)}
                    />
                  </div>
                </form>
              </>
            )}
          </div>
        )}

        {tab === 'access' && (
          <div className="v-card space-y-4">
            {!sub ? (
              <p className="py-8 text-center text-(length:--text-sm) text-text-secondary">
                尚未开通个人订阅。
              </p>
            ) : (
              <>
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <p className="text-(length:--text-xs) text-text-secondary">
                    仅保留最近 20 条有效链接拉取记录，不记录客户端 IP。拉取配置不消耗流量额度。
                  </p>
                  <div className="flex items-center gap-2">
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      loading={loadingAccess}
                      disabled={loadingAccess}
                      onClick={() => void loadAccess()}
                    >
                      <RefreshCw size={14} strokeWidth={1.75} aria-hidden="true" />
                      刷新
                    </Button>
                    <Button
                      type="button"
                      size="sm"
                      variant="ghost"
                      disabled={loadingAccess || !accessLogs?.length}
                      onClick={() => setConfirm({ kind: 'clear-access' })}
                    >
                      <Trash2 size={14} strokeWidth={1.75} aria-hidden="true" />
                      清除
                    </Button>
                  </div>
                </div>

                {accessLogs === null && loadingAccess ? (
                  <InitialSkeleton label="正在读取拉取记录" lines={4} />
                ) : !accessLogs?.length ? (
                  <p className="rounded-(--radius-control) border-[1px] border-border py-10 text-center text-(length:--text-sm) text-text-secondary">
                    暂无拉取记录
                  </p>
                ) : (
                  <ul className="divide-y divide-border-subtle rounded-(--radius-control) border-[1px] border-border">
                    {accessLogs.map((entry) => (
                      <li key={entry.id} className="space-y-1.5 px-3.5 py-3">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex flex-wrap items-center gap-2">
                            <Badge size="sm" tone={accessResultTone(entry.result)}>
                              {resultLabel(entry.result)}
                            </Badge>
                            <span className="text-(length:--text-xs) text-text-secondary">
                              {entry.rule_id
                                ? (rules?.find((r) => r.id === entry.rule_id)?.name ?? '已删除规则')
                                : entry.format
                                  ? '显式指定格式'
                                  : '未匹配规则'}
                              {entry.format ? ` / ${entry.format}` : ''}
                            </span>
                          </div>
                          <span className="text-(length:--text-xs) tabular-nums text-text-secondary">
                            {new Date(entry.at).toLocaleString()}
                          </span>
                        </div>
                        <p className="break-all font-mono text-(length:--text-xs) text-text-secondary">
                          {entry.user_agent || '未提供 User-Agent'}
                        </p>
                      </li>
                    ))}
                  </ul>
                )}
              </>
            )}
          </div>
        )}
      </div>

      {/* Add Service Dialog */}
      <MemberServicePickerDialog
        open={pickerOpen}
        member={member}
        session={session}
        onClose={() => setPickerOpen(false)}
        onAdded={(updated) => {
          onUpdated(updated);
          onReloadList();
        }}
      />

      {/* Assign Exclusive Relay Dialog */}
      <Dialog
        open={relayDialogOpen}
        onOpenChange={(open) => {
          if (!busy) setRelayDialogOpen(open);
        }}
      >
        <DialogContent
          title={`为 ${member.username} 分配独享中转`}
          description="每条中转线路仅可归属一位普通用户，分配后立即仅向该用户导出。"
          footer={
            <Button
              type="button"
              variant="secondary"
              disabled={busy}
              onClick={() => setRelayDialogOpen(false)}
            >
              关闭
            </Button>
          }
        >
          {loadingRelays ? (
            <InitialSkeleton label="正在读取中转线路" lines={3} />
          ) : !availableRelays?.length ? (
            <p className="py-6 text-center text-(length:--text-sm) text-text-secondary">
              暂无可分配的中转线路。
            </p>
          ) : (
            <ul className="max-h-72 divide-y divide-border-subtle overflow-y-auto rounded-(--radius-control) border-[1px] border-border">
              {availableRelays.map((route) => {
                const already = member.relay_route_ids.includes(route.id);
                return (
                  <li
                    key={route.id}
                    className="flex items-center justify-between gap-3 px-3.5 py-2.5"
                  >
                    <div className="min-w-0">
                      <p className="truncate text-(length:--text-sm) font-medium">
                        {route.draft.name || route.id}
                      </p>
                      <p className="font-mono text-(length:--text-xs) text-text-secondary tabular-nums">
                        {route.draft.public.host
                          ? `${route.draft.public.host}:${route.draft.public.port}`
                          : '未配置公网端点'}
                      </p>
                    </div>
                    <Button
                      type="button"
                      size="sm"
                      variant={already ? 'secondary' : 'primary'}
                      disabled={already || busy}
                      onClick={() => void assignRelay(route.id)}
                    >
                      {already ? '已归属' : '分配'}
                    </Button>
                  </li>
                );
              })}
            </ul>
          )}
        </DialogContent>
      </Dialog>

      {/* Confirmation Dialog */}
      <Dialog
        open={confirm !== null}
        onOpenChange={(open) => {
          if (!open && !busy) setConfirm(null);
        }}
      >
        {confirmDialogMeta && (
          <DialogContent
            title={confirmDialogMeta.title}
            description={confirmDialogMeta.description}
            footer={
              <>
                <Button
                  type="button"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => setConfirm(null)}
                >
                  取消
                </Button>
                <Button
                  type="button"
                  variant={confirmDialogMeta.danger ? 'danger' : 'primary'}
                  loading={busy}
                  onClick={() => void executeConfirm()}
                >
                  {confirmDialogMeta.label}
                </Button>
              </>
            }
          />
        )}
      </Dialog>
    </div>
  );
}

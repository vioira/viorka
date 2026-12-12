import { Check, Copy, Eye, EyeOff, Link2, QrCode } from 'lucide-react';
import { useEffect, useState } from 'react';
import type { MemberPortal } from '@/api/members';
import { type SubscriptionFormat, subscriptionFormats } from '@/api/subscriptions';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useCopyFeedback } from '@/components/arc/lib/use-copy-feedback';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import QRCode from '@/components/lazy-qr-code';
import SubscriptionImportButton from '@/components/subscription-import-button';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';
import { clientFormatMeta, type PortalFormatKey } from '@/utils/subscription-import';
import { maskSubscriptionUrl, type subscriptionAvailability } from '../portal-utils';

export interface SubscriptionImportCardProps {
  data: MemberPortal;
  availability: ReturnType<typeof subscriptionAvailability>;
  recommendedFormat?: SubscriptionFormat | null;
  onSelectFormat: (format: PortalFormatKey) => void;
}

export default function SubscriptionImportCard({
  data,
  availability,
  recommendedFormat,
  onSelectFormat,
}: SubscriptionImportCardProps) {
  const mobile = useMobileViewport();
  const [revealUrl, setRevealUrl] = useState(false);
  const [qrOpen, setQrOpen] = useState(false);
  const [guideOpen, setGuideOpen] = useState(false);
  const { state: copyState, copy } = useCopyFeedback();
  const { toast } = useToastStack();

  const sub = data.subscription;
  const enabledFormats = subscriptionFormats.filter((fmt) =>
    Boolean(sub?.format_urls?.[fmt.value]),
  );
  const recommendedItem = recommendedFormat
    ? enabledFormats.find((fmt) => fmt.value === recommendedFormat)
    : undefined;
  const orderedFormats = recommendedItem
    ? [recommendedItem, ...enabledFormats.filter((fmt) => fmt.value !== recommendedItem.value)]
    : enabledFormats;

  const {
    format: effectiveFormat,
    activeUrl,
    blocked,
    availableCount,
    skipped: incompatibleCount,
    singBoxMinVersion,
  } = availability;
  const disabled = Boolean(blocked);
  useEffect(() => {
    if (disabled) {
      setQrOpen(false);
      setRevealUrl(false);
    }
  }, [disabled]);

  const formatLabel =
    effectiveFormat === 'auto'
      ? '自动识别'
      : (subscriptionFormats.find((f) => f.value === effectiveFormat)?.label ?? effectiveFormat);

  const formatMeta = clientFormatMeta[effectiveFormat];
  const statusBadge: { label: string; tone: BadgeTone } =
    blocked ??
    (effectiveFormat === 'auto'
      ? { label: '按实际客户端识别', tone: 'info' }
      : incompatibleCount > 0
        ? {
            label: `${availableCount - incompatibleCount}/${availableCount} 节点兼容`,
            tone: 'warning',
          }
        : singBoxMinVersion
          ? { label: '按内核版本导出', tone: 'info' }
          : { label: `全部 ${availableCount} 个可用节点兼容`, tone: 'success' });

  async function handleCopyPrimary() {
    if (!activeUrl) return;
    const copied = await copy(activeUrl);
    toast({
      id: 'member-sub-copy',
      type: copied ? 'success' : 'error',
      title: copied ? `已复制 ${formatLabel} 订阅链接` : '复制失败，请手动复制订阅链接',
    });
    if (!copied) setRevealUrl(true);
  }

  return (
    <section
      className="v-card flex flex-col justify-between gap-3 sm:gap-5 lg:col-span-7"
      aria-labelledby="member-import-title"
    >
      <div className="space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="min-w-0 space-y-0.5">
            <h2 id="member-import-title" className="v-card-title">
              订阅导入
            </h2>
            <p className="text-(length:--text-xs) text-text-secondary">
              {!sub
                ? '管理员尚未为您开通个人订阅'
                : !activeUrl
                  ? '订阅链接当前不可用或已吊销'
                  : blocked
                    ? '暂时无法导入。可切换格式或刷新状态后重试。'
                    : formatMeta.hint}
            </p>
          </div>
          <Badge dot tone={statusBadge.tone} className="shrink-0 tabular-nums">
            <span className="text-foreground">{statusBadge.label}</span>
          </Badge>
        </div>

        {!sub ? (
          <p className="rounded-(--radius-control) border-[1px] border-border-subtle bg-background p-4 text-(length:--text-sm) text-text-secondary">
            开通后可在此处选择客户端格式，一键导入或扫码配置。
          </p>
        ) : !activeUrl ? (
          <p className="rounded-(--radius-control) border-[1px] border-border-subtle bg-background p-4 text-(length:--text-sm) text-text-secondary">
            当前订阅链接不可用或已吊销，请联系管理员重新签发。
          </p>
        ) : (
          <div className="space-y-3.5">
            {orderedFormats.length > 0 &&
              (mobile ? (
                <Select
                  label="客户端格式"
                  value={effectiveFormat}
                  onValueChange={(value) => onSelectFormat(value as PortalFormatKey)}
                  options={[
                    { value: 'auto', label: recommendedItem ? '自动识别' : '自动识别（推荐）' },
                    ...orderedFormats.map((fmt) => ({
                      value: fmt.value,
                      label:
                        recommendedItem?.value === fmt.value ? `${fmt.label}（推荐）` : fmt.label,
                    })),
                  ]}
                />
              ) : (
                <div className="flex flex-wrap gap-1.5" role="group" aria-label="选择客户端格式">
                  <button
                    type="button"
                    aria-pressed={effectiveFormat === 'auto'}
                    onClick={() => onSelectFormat('auto')}
                    className={`inline-flex items-center gap-1.5 rounded-(--radius-control) border-[1px] px-3 py-1.5 text-(length:--text-xs) transition-colors ${
                      effectiveFormat === 'auto'
                        ? 'border-(--table-row-selected-border) bg-(--table-row-selected) font-medium text-foreground'
                        : 'border-border bg-surface text-text-secondary hover:bg-(--table-row-hover) hover:text-foreground'
                    }`}
                  >
                    <span>自动识别</span>
                    {!recommendedItem && (
                      <span className="rounded-full bg-(--accent-subtle) px-1.5 text-(length:--text-xs) font-medium text-(--accent-strong)">
                        推荐
                      </span>
                    )}
                  </button>
                  {orderedFormats.map((fmt) => {
                    const active = effectiveFormat === fmt.value;
                    const isRecommended = recommendedItem?.value === fmt.value;
                    return (
                      <button
                        key={fmt.value}
                        type="button"
                        aria-pressed={active}
                        onClick={() => onSelectFormat(fmt.value as SubscriptionFormat)}
                        className={`inline-flex items-center gap-1.5 rounded-(--radius-control) border-[1px] px-3 py-1.5 text-(length:--text-xs) transition-colors ${
                          active
                            ? 'border-(--table-row-selected-border) bg-(--table-row-selected) font-medium text-foreground'
                            : 'border-border bg-surface text-text-secondary hover:bg-(--table-row-hover) hover:text-foreground'
                        }`}
                      >
                        <span>{fmt.label}</span>
                        {isRecommended && (
                          <span className="rounded-full bg-(--accent-subtle) px-1.5 text-(length:--text-xs) font-medium text-(--accent-strong)">
                            推荐
                          </span>
                        )}
                      </button>
                    );
                  })}
                </div>
              ))}

            {!disabled && singBoxMinVersion && (
              <p className="rounded-(--radius-control) bg-(--info-muted) px-3 py-2 text-(length:--text-xs) text-(--status-information-text)">
                部分节点需要 sing-box 内核 {singBoxMinVersion} 或更高版本。订阅优先读取 User-Agent
                中的内核版本。客户端未上报时，请在此链接末尾追加{' '}
                <code>&amp;client_version=实际内核版本</code>。版本过低或未知时会跳过这些节点。
              </p>
            )}

            {!disabled && incompatibleCount > 0 && (
              <p className="rounded-(--radius-control) bg-(--warning-muted) px-3 py-2 text-(length:--text-xs) text-(--status-warning-text)">
                导出时将跳过 {incompatibleCount} 个不支持 {formatLabel} 的可用节点。
              </p>
            )}

            <div className="flex items-center gap-1.5 rounded-(--radius-control) border border-border bg-background px-3 py-1 max-lg:border-(--input-border) has-[:focus-visible]:border-accent has-[:focus-visible]:ring-2 has-[:focus-visible]:ring-(--focus-ring)">
              <Link2
                size={14}
                strokeWidth={1.75}
                className="shrink-0 text-text-muted"
                aria-hidden="true"
              />
              <input
                type="text"
                readOnly
                value={revealUrl ? activeUrl : maskSubscriptionUrl(activeUrl)}
                aria-label={`${sub.name} 的订阅链接`}
                spellCheck={false}
                onFocus={(e) => {
                  if (revealUrl) e.currentTarget.select();
                }}
                className="h-10 min-w-0 flex-1 truncate bg-transparent font-mono text-(length:--text-xs) text-foreground focus:outline-none"
              />
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => setRevealUrl((prev) => !prev)}
                aria-label={revealUrl ? '隐藏完整订阅链接' : '显示完整订阅链接'}
              >
                {revealUrl ? (
                  <EyeOff size={14} strokeWidth={1.75} aria-hidden="true" />
                ) : (
                  <Eye size={14} strokeWidth={1.75} aria-hidden="true" />
                )}
                {revealUrl ? '隐藏' : '显示'}
              </Button>
            </div>

            <div className="flex flex-wrap items-center gap-2.5 max-sm:[&>button]:w-full">
              <Button
                type="button"
                variant="primary"
                className="w-full sm:w-auto"
                onClick={() => void handleCopyPrimary()}
              >
                {copyState === 'copied' ? (
                  <Check size={15} strokeWidth={1.75} aria-hidden="true" />
                ) : (
                  <Copy size={15} strokeWidth={1.75} aria-hidden="true" />
                )}
                {copyState === 'copied'
                  ? '已复制链接'
                  : disabled
                    ? '复制链接，仅供保存'
                    : '复制订阅链接'}
              </Button>
              <SubscriptionImportButton
                disabled={disabled}
                format={effectiveFormat}
                url={activeUrl}
                name={sub.name}
              />

              <Button
                type="button"
                variant="secondary"
                className="w-full sm:w-auto"
                disabled={disabled}
                aria-haspopup="dialog"
                onClick={() => setQrOpen(true)}
              >
                <QrCode size={15} strokeWidth={1.75} aria-hidden="true" />
                扫码导入
              </Button>
            </div>
          </div>
        )}
      </div>

      <div className="flex flex-wrap items-center justify-between gap-2 border-t-[1px] border-border-subtle pt-3 text-(length:--text-xs) text-text-muted">
        <span>多设备沿用同一授权，刷新订阅不消耗流量</span>
        <button
          type="button"
          onClick={() => setGuideOpen(true)}
          className="min-h-10 font-medium text-text-secondary hover:text-foreground hover:underline"
        >
          导入与安全说明
        </button>
      </div>

      <Dialog open={qrOpen && !disabled} onOpenChange={setQrOpen}>
        <DialogContent
          title={`${sub?.name || '个人订阅'} (${formatLabel})`}
          description="使用代理客户端扫码导入。链接与二维码包含个人凭据，请勿分享给他人。"
        >
          {!disabled && activeUrl && (
            <div className="grid min-w-0 gap-4">
              <div className="mx-auto w-56 max-w-full rounded-(--radius-control) border-[1px] border-border bg-white p-4">
                <QRCode
                  value={activeUrl}
                  size={192}
                  className="block h-auto w-full"
                  role="img"
                  aria-label={`${sub?.name || '个人订阅'} 的二维码`}
                />
              </div>
              <div className="flex min-w-0 flex-col gap-2 sm:flex-row sm:items-end">
                <div className="min-w-0 flex-1">
                  <Input
                    label="完整订阅链接"
                    value={activeUrl}
                    readOnly
                    spellCheck={false}
                    onFocus={(e) => e.currentTarget.select()}
                  />
                </div>
                <CopyButton value={activeUrl} label="复制链接" className="w-full sm:w-auto" />
              </div>
            </div>
          )}
        </DialogContent>
      </Dialog>

      <Dialog open={guideOpen} onOpenChange={setGuideOpen}>
        <DialogContent
          title="导入与安全说明"
          description="关于多设备授权、客户端格式与凭据保护的规则"
        >
          <div className="space-y-3 text-(length:--text-xs) leading-relaxed text-text-secondary">
            <div className="space-y-1 rounded-(--radius-control) border-[1px] border-border-subtle bg-background p-3.5">
              <p className="font-medium text-foreground">自动识别与指定格式</p>
              <p>
                选择「自动识别」时，服务端按客户端请求标识自动返回匹配格式。如客户端未正确识别，可手动选择对应格式或直接点击一键导入。
              </p>
            </div>
            <div className="space-y-1 rounded-(--radius-control) border-[1px] border-border-subtle bg-background p-3.5">
              <p className="font-medium text-foreground">授权共享与流量计量</p>
              <p>
                不同客户端格式与多设备导入均沿用同一份个人授权，刷新配置不消耗流量额度。经独享中转访问时，入口与落地分别计入各自额度，互不相加。
              </p>
            </div>
            <div className="space-y-1 rounded-(--radius-control) border-[1px] border-border-subtle bg-background p-3.5">
              <p className="font-medium text-foreground">凭据安全</p>
              <p>
                订阅链接和单节点连接链接均包含个人入站凭据。如怀疑链接泄露，请联系管理员轮换订阅链接与入站凭据。
              </p>
            </div>
          </div>
        </DialogContent>
      </Dialog>
    </section>
  );
}

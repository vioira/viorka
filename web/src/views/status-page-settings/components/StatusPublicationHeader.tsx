import { ExternalLink, EyeOff, Globe, RefreshCw } from 'lucide-react';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Switch } from '@/components/arc/switch/switch';

export type StatusViewMode = 'edit' | 'preview';

export interface StatusPublicationHeaderProps {
  enabled: boolean;
  revision: number;
  dirty: boolean;
  publicUrl: string;
  viewMode: StatusViewMode;
  showBilling: boolean;
  loading: boolean;
  busy: boolean;
  onModeChange: (nextMode: StatusViewMode) => void;
  onShowBillingChange: (checked: boolean) => void;
  onReload: () => void;
  onRequestDisable: () => void;
}

export default function StatusPublicationHeader({
  enabled,
  revision,
  dirty,
  publicUrl,
  viewMode,
  showBilling,
  loading,
  busy,
  onModeChange,
  onShowBillingChange,
  onReload,
  onRequestDisable,
}: StatusPublicationHeaderProps) {
  return (
    <section className="v-card space-y-4" aria-labelledby="public-status-heading">
      {/* Row 1: Publication identity on the left, workspace mode and server actions on the right */}
      <div className="flex flex-col gap-3 lg:flex-row lg:items-center lg:justify-between">
        <div className="flex min-w-0 flex-wrap items-center gap-x-2.5 gap-y-1.5">
          <h2 id="public-status-heading" className="v-card-title">
            对外发布状态
          </h2>
          <Badge tone={enabled ? 'success' : 'neutral'} dot>
            {enabled ? '公开访问中' : '未开放'}
          </Badge>
          <span
            className="font-mono text-(length:--text-xs) text-text-muted tabular-nums"
            title={`当前发布修订 r${revision}`}
          >
            r{revision}
          </span>
          {dirty && <Badge tone="warning">未保存更改</Badge>}
        </div>

        <div className="flex min-w-0 items-center justify-between gap-2 lg:shrink-0 lg:justify-end">
          <SegmentedControl
            label="工作区视图"
            value={viewMode}
            onValueChange={(value) => {
              if (value === 'edit' || value === 'preview') onModeChange(value);
            }}
            options={[
              { value: 'edit', label: '配置编排' },
              { value: 'preview', label: '访客预览' },
            ]}
          />

          <div
            className="mx-0.5 hidden h-5 w-px shrink-0 bg-border-subtle lg:block"
            aria-hidden="true"
          />

          <div className="flex shrink-0 items-center gap-1.5 sm:gap-2">
            <Button
              type="button"
              variant="secondary"
              loading={loading}
              disabled={busy}
              aria-label="重新读取配置"
              title="重新读取服务器配置"
              className="max-sm:w-10! max-sm:px-0!"
              onClick={onReload}
            >
              <RefreshCw size={15} strokeWidth={1.75} aria-hidden="true" />
              <span className="max-sm:sr-only">重新读取</span>
            </Button>

            {enabled && (
              <Button
                type="button"
                variant="danger"
                disabled={busy}
                aria-label="关闭公开页"
                className="max-sm:px-3!"
                onClick={onRequestDisable}
              >
                <EyeOff size={15} strokeWidth={1.75} aria-hidden="true" />
                <span className="sm:hidden">关闭</span>
                <span className="max-sm:hidden">关闭公开页</span>
              </Button>
            )}
          </div>
        </div>
      </div>

      {/* Row 2: Unified public access bar paired with billing visibility toggle */}
      <div className="flex flex-col gap-3 border-t-[1px] border-border-subtle pt-3.5 sm:pt-4 lg:flex-row lg:items-center lg:justify-between lg:gap-4">
        {enabled ? (
          <div className="flex min-h-11 min-w-0 w-full items-center gap-1 rounded-(--radius-control) border-[1px] border-border bg-surface-raised p-1 sm:min-h-(--control-height-md) lg:w-auto lg:max-w-xl lg:flex-1">
            <div className="flex min-w-0 flex-1 items-center gap-2 px-2">
              <Globe
                size={14}
                strokeWidth={1.75}
                className="shrink-0 text-success"
                aria-hidden="true"
              />
              <span
                className="min-w-0 flex-1 truncate font-mono text-(length:--text-xs) text-foreground"
                title={publicUrl}
              >
                {publicUrl}
              </span>
            </div>

            <span className="h-4 w-px shrink-0 bg-border-subtle" aria-hidden="true" />

            <div className="flex shrink-0 items-center gap-0.5">
              <CopyButton
                value={publicUrl}
                label="复制"
                variant="plain"
                className="rounded-(--tooltip-radius)! px-2.5! text-(length:--text-sm)! sm:min-h-8!"
              />
              <a
                href="/"
                target="_blank"
                rel="noopener noreferrer"
                aria-label="在新标签页打开公开状态页"
                className="inline-flex min-h-(--control-height-sm) shrink-0 items-center gap-1.5 rounded-(--tooltip-radius) px-2.5 text-(length:--text-sm) font-medium text-text-secondary transition-colors duration-150 hover:bg-surface-muted hover:text-foreground sm:min-h-8"
              >
                <ExternalLink size={15} strokeWidth={1.75} aria-hidden="true" />
                <span>打开</span>
              </a>
            </div>
          </div>
        ) : (
          <div className="flex min-w-0 items-center gap-2 text-(length:--text-xs) leading-relaxed text-text-secondary">
            <Globe
              size={14}
              strokeWidth={1.75}
              className="shrink-0 text-text-muted"
              aria-hidden="true"
            />
            <span>
              当前未对外开放，访客访问 / 将返回未开放；选定至少 1 台节点并发布后立即生效。
            </span>
          </div>
        )}

        <div className="flex shrink-0 items-center border-t-[1px] border-border-subtle pt-2.5 lg:border-t-0 lg:pt-0">
          <Switch
            label="公开节点价格、租期与到期日"
            checked={showBilling}
            onCheckedChange={onShowBillingChange}
            disabled={busy}
            className="max-lg:flex! max-lg:min-h-11! max-lg:w-full max-lg:flex-row-reverse max-lg:justify-between max-lg:text-left"
          />
        </div>
      </div>
    </section>
  );
}

import { Save } from 'lucide-react';
import { useId, useMemo, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  type CertificateScannerStatus,
  formatShortDate,
  scanOutcomeMeta,
  scanTriggerLabel,
  updateCertificateScanner,
} from '@/api/certificates';
import { ApiError } from '@/api/client';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import { Switch } from '@/components/arc/switch/switch';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';

const COMMON_TIMEZONES = [
  'Asia/Shanghai',
  'UTC',
  'Asia/Tokyo',
  'Asia/Singapore',
  'Asia/Hong_Kong',
  'America/Los_Angeles',
  'America/New_York',
  'Europe/London',
  'Europe/Berlin',
];

export default function ScannerSettingsDialog({
  open,
  scanner,
  canManage,
  session,
  onClose,
  onUpdated,
  onRefresh,
  returnFocus,
}: {
  open: boolean;
  scanner: CertificateScannerStatus | null;
  canManage: boolean;
  session: Session;
  onClose: () => void;
  onUpdated: (next: CertificateScannerStatus) => void;
  onRefresh: () => Promise<void>;
  returnFocus: () => void;
}) {
  const formId = useId();
  const { toast } = useToastStack();
  const [draft, setDraft] = useState<{
    revision: number;
    enabled: boolean;
    daily_time: string;
    timezone: string;
  } | null>(null);
  const [saving, setSaving] = useState(false);
  const settings = draft ?? scanner;
  const enabled = settings?.enabled ?? false;
  const dailyTime = settings?.daily_time ?? '';
  const timezone = settings?.timezone ?? '';
  const stale = Boolean(draft && scanner && draft.revision !== scanner.revision);
  function edit(
    change: Partial<Pick<CertificateScannerStatus, 'enabled' | 'daily_time' | 'timezone'>>,
  ) {
    if (settings)
      setDraft({
        revision: settings.revision,
        enabled,
        daily_time: dailyTime,
        timezone,
        ...change,
      });
  }
  function close() {
    setDraft(null);
    onClose();
  }

  const timezoneOptions = useMemo(() => {
    const list = new Set(COMMON_TIMEZONES);
    if (timezone) list.add(timezone);
    return [...list].map((item) => ({ value: item, label: item }));
  }, [timezone]);

  async function handleSave() {
    if (!scanner || !draft || !canManage || stale || saving) return;
    if (!/^([01][0-9]|2[0-3]):[0-5][0-9]$/.test(dailyTime)) {
      toast({
        id: 'cert-scanner-validation',
        type: 'error',
        title: '扫描时间格式无效',
        description: '请使用 24 小时制 HH:MM 格式，例如 03:30。',
      });
      return;
    }
    setSaving(true);
    try {
      const updated = await updateCertificateScanner(
        {
          revision: draft.revision,
          enabled,
          daily_time: dailyTime,
          timezone,
        },
        session,
      );
      toast({
        id: 'cert-scanner-saved',
        type: 'success',
        title: '已保存目录扫描设置',
        description: updated.enabled
          ? `每日 ${updated.daily_time}（${updated.timezone}）自动扫描。`
          : '已暂停每日定时扫描，仍可手动立即扫描。',
      });
      onUpdated(updated);
      close();
    } catch (error) {
      if (error instanceof ApiError && error.code === 'certificate_scan_settings_stale')
        void onRefresh();
      toast({
        id: 'cert-scanner-save-error',
        type: 'error',
        title: '保存扫描设置失败',
        description: error instanceof Error ? error.message : '配置可能已更新，请刷新后重试。',
      });
    } finally {
      setSaving(false);
    }
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !saving) close();
      }}
    >
      <DialogContent
        title="目录导入设置与扫描记录"
        description="Panel 启动时若检测到停机错过定时槽位，将自动补跑一次并与手动扫描共用去重逻辑。"
        className="[--dialog-width:680px]"
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          returnFocus();
        }}
        footer={
          <div className="flex flex-wrap items-center justify-end gap-2">
            <Button type="button" variant="secondary" disabled={saving} onClick={close}>
              关闭
            </Button>
            {canManage && scanner && (
              <Button
                type="submit"
                form={formId}
                loading={saving}
                disabled={saving || stale || !draft || !scanner.configured}
              >
                <Save size={16} strokeWidth={1.75} aria-hidden="true" />
                保存定时设置
              </Button>
            )}
          </div>
        }
      >
        {!scanner ? (
          <p className="text-(length:--text-xs) text-text-secondary">
            尚未读取目录扫描配置，请关闭后刷新列表重试。
          </p>
        ) : (
          <div className="space-y-5">
            <form
              id={formId}
              className="space-y-4"
              noValidate
              onSubmit={(event) => {
                event.preventDefault();
                void handleSave();
              }}
            >
              <div className="rounded-(--radius-control) border-[1px] border-border bg-background p-3.5 text-(length:--text-xs)">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="font-medium text-foreground">只读导入目录</span>
                  <Badge size="sm" tone={scanner.configured ? 'info' : 'neutral'}>
                    {scanner.configured ? '已配置' : '未配置'}
                  </Badge>
                </div>
                <p className="mt-1.5 wrap-anywhere font-mono text-foreground">
                  {scanner.configured
                    ? scanner.directory
                    : '未设置环境变量 VIORKA_CERTIFICATES_DIR'}
                </p>
                <p className="mt-1 text-text-secondary">
                  每个一级子目录对应一张证书，例如 edge/fullchain.pem 与 edge/privkey.pem。支持
                  Certbot live 目录指向同名 archive 子目录的版本链接。
                </p>
                <p className="mt-2 text-text-secondary">
                  续期钩子
                  {scanner.trigger_configured
                    ? '已启用，可携带专用令牌调用 POST /api/v1/certificates/scanner/trigger。'
                    : '未启用，可用 VIORKA_CERTIFICATE_SCAN_TOKEN 配置专用令牌。'}
                </p>
              </div>

              {stale && (
                <Button type="button" variant="secondary" onClick={() => setDraft(null)}>
                  载入已变更的扫描设置
                </Button>
              )}
              <div className="grid grid-cols-1 gap-4 sm:grid-cols-2">
                <div className="space-y-2">
                  <Switch
                    label="启用每日自动扫描"
                    checked={enabled}
                    disabled={!canManage || !scanner.configured || saving}
                    onCheckedChange={(enabled) => edit({ enabled })}
                  />
                  <Input
                    label="每日扫描时间"
                    type="time"
                    className="font-mono tabular-nums"
                    value={dailyTime}
                    disabled={!canManage || !scanner.configured || saving}
                    onChange={(event) => edit({ daily_time: event.target.value })}
                  />
                </div>
                <div>
                  <Select
                    label="计划时区"
                    value={timezone}
                    options={timezoneOptions}
                    disabled={!canManage || !scanner.configured || saving}
                    onValueChange={(timezone) => edit({ timezone })}
                    description="按该时区计算每日定时槽位与停机补跑判断。"
                  />
                </div>
              </div>
            </form>

            <section
              aria-label="最近扫描记录"
              className="space-y-2.5 border-t border-border-subtle pt-4"
            >
              <h3 className="text-(length:--text-sm) font-medium text-foreground">最近扫描记录</h3>
              {scanner.recent_runs.length === 0 ? (
                <p className="rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/50 px-3.5 py-3 text-(length:--text-xs) text-text-secondary">
                  暂无目录扫描记录。
                </p>
              ) : (
                <div className="max-h-72 space-y-2.5 overflow-y-auto pr-0.5">
                  {scanner.recent_runs.map((run) => (
                    <article
                      key={run.id}
                      className="space-y-2 rounded-(--radius-control) border-[1px] border-border bg-background p-3 text-(length:--text-xs)"
                    >
                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2">
                          <span className="font-medium tabular-nums text-foreground">
                            {formatShortDate(run.finished_at || run.started_at)}
                          </span>
                          <Badge size="sm" tone="neutral">
                            {run.triggered_by === 'system:certificate-hook'
                              ? '续期钩子'
                              : scanTriggerLabel(run.trigger)}
                          </Badge>
                          {run.status === 'failed' || run.status === 'partial_failed' ? (
                            <Badge size="sm" tone="danger">
                              {run.status === 'failed' ? '扫描失败' : '部分失败'}
                            </Badge>
                          ) : null}
                        </div>
                        <span className="tabular-nums text-text-secondary">
                          共 {run.total_dirs} 组，更新 {run.updated_count}，无变化{' '}
                          {run.unchanged_count}，失败 {run.failed_count}
                        </span>
                      </div>

                      {run.items.length > 0 && (
                        <div className="divide-y-[1px] divide-border-subtle border-t border-border-subtle pt-1.5">
                          {run.items.map((item) => {
                            const meta = scanOutcomeMeta(item.outcome);
                            return (
                              <div
                                key={`${run.id}-${item.source_dir_key}`}
                                className="flex items-start justify-between gap-3 py-1.5"
                              >
                                <div className="min-w-0 space-y-0.5">
                                  <div className="flex flex-wrap items-center gap-1.5">
                                    <span className="font-mono font-medium text-foreground">
                                      {item.source_dir_key}/
                                    </span>
                                    {item.version > 0 && (
                                      <span className="font-mono tabular-nums text-text-secondary">
                                        v{item.version}
                                      </span>
                                    )}
                                  </div>
                                  {item.error_message && (
                                    <p className="wrap-anywhere text-danger">
                                      {item.error_message}
                                    </p>
                                  )}
                                </div>
                                <Badge size="sm" tone={meta.tone}>
                                  {meta.label}
                                </Badge>
                              </div>
                            );
                          })}
                        </div>
                      )}
                    </article>
                  ))}
                </div>
              )}
            </section>
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
}

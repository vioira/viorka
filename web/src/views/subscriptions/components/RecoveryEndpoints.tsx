import { Check, Globe, Pencil, RotateCcw } from 'lucide-react';
import { useId, useState } from 'react';
import type { RecoveryService, RecoveryStatus } from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';
import {
  countConfirmableServices,
  countUnconfirmedServices,
  isServiceConfirmable,
  RECOVERY_CHANGE_LABELS,
  sortRecoveryServices,
} from './recovery-meta';

export interface RecoveryEndpointsProps {
  stepNumber: number;
  engine: RecoveryStatus;
  onConfirmEndpoint: (service: RecoveryService, host: string, port: number) => Promise<boolean>;
}

interface EndpointDraft {
  serviceId: string;
  host: string;
  port: string;
  hostError: string;
  portError: string;
}

export default function RecoveryEndpoints({
  stepNumber,
  engine,
  onConfirmEndpoint,
}: RecoveryEndpointsProps) {
  const formIdPrefix = useId();
  const [draft, setDraft] = useState<EndpointDraft | null>(null);
  const [savingServiceId, setSavingServiceId] = useState<string | null>(null);

  const matched = engine.state === 'matched';
  const sortedServices = sortRecoveryServices(engine.services);
  const confirmableCount = countConfirmableServices(engine);
  const unconfirmedCount = countUnconfirmedServices(engine);
  const confirmedCount = confirmableCount - unconfirmedCount;
  const completed = matched && unconfirmedCount === 0;

  function openEditor(service: RecoveryService) {
    setDraft({
      serviceId: service.id,
      host: service.public_host || engine.node_public_host || '',
      port: String(service.public_port || service.listen_port || ''),
      hostError: '',
      portError: '',
    });
  }

  async function quickConfirm(service: RecoveryService) {
    if (savingServiceId || !service.public_host || !service.public_port) return;
    setSavingServiceId(service.id);
    try {
      const ok = await onConfirmEndpoint(service, service.public_host, service.public_port);
      if (ok && draft?.serviceId === service.id) setDraft(null);
    } finally {
      setSavingServiceId(null);
    }
  }

  async function submitDraft(service: RecoveryService) {
    if (!draft || draft.serviceId !== service.id || savingServiceId) return;
    const trimmedHost = draft.host.trim();
    const portNumber = Number(draft.port);
    const hostError = trimmedHost ? '' : '请输入公网域名或 IP 地址。';
    const portError =
      Number.isInteger(portNumber) && portNumber >= 1 && portNumber <= 65535
        ? ''
        : '端口须为 1 至 65535 的整数。';
    if (hostError || portError) {
      setDraft((prev) => (prev ? { ...prev, hostError, portError } : null));
      return;
    }

    setSavingServiceId(service.id);
    try {
      const ok = await onConfirmEndpoint(service, trimmedHost, portNumber);
      if (ok) setDraft(null);
    } finally {
      setSavingServiceId(null);
    }
  }

  return (
    <section
      aria-label={`步骤 ${stepNumber}：确认服务公网入口`}
      className="rounded-(--radius-control) border border-border bg-surface p-4 sm:p-5"
    >
      <div className="flex flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 items-start gap-3">
          <span
            aria-hidden="true"
            className={`mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full border text-(length:--text-xs) font-medium tabular-nums ${
              completed
                ? 'border-success/35 bg-(--success-muted) text-(--status-positive-text)'
                : matched
                  ? 'border-warning/35 bg-(--warning-muted) text-(--status-warning-text)'
                  : 'border-border bg-surface-muted text-text-secondary'
            }`}
          >
            {completed ? <Check size={13} strokeWidth={2} /> : stepNumber}
          </span>
          <div className="min-w-0 space-y-1">
            <div className="flex flex-wrap items-center gap-2">
              <h3 className="text-(length:--text-sm) font-medium text-foreground">
                确认服务公网入口
              </h3>
              <Badge
                tone={
                  !matched
                    ? 'neutral'
                    : confirmableCount === 0
                      ? 'success'
                      : unconfirmedCount > 0
                        ? 'warning'
                        : 'success'
                }
                size="sm"
                className="tabular-nums"
              >
                {!matched
                  ? '等待配置核对'
                  : confirmableCount === 0
                    ? '无待确认服务'
                    : unconfirmedCount > 0
                      ? `已确认 ${confirmedCount} / ${confirmableCount}`
                      : `全部 ${confirmableCount} 项已确认`}
              </Badge>
            </div>
            <p className="text-(length:--text-xs) text-text-secondary">
              {matched
                ? '确认用于生成订阅链接的公网地址与端口；确认仅保存记录，不验证公网连通性。'
                : '完成步骤 1 的配置核对或采用后，可在此逐项确认启用服务的公网地址与端口。'}
            </p>
          </div>
        </div>
      </div>

      <div className="mt-4">
        {sortedServices.length === 0 ? (
          <p className="rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-3.5 py-3 text-(length:--text-xs) text-text-secondary">
            当前引擎没有需要确认公网入口的服务。
          </p>
        ) : (
          <ul className="divide-y divide-border-subtle overflow-hidden rounded-(--radius-control) border border-border">
            {sortedServices.map((service) => {
              const confirmable = isServiceConfirmable(service);
              const canConfirm = matched && confirmable;
              const isEditing = draft?.serviceId === service.id;
              const isSaving = savingServiceId === service.id;
              const changeMeta = RECOVERY_CHANGE_LABELS[service.change] ?? {
                label: service.change,
                tone: 'neutral' as const,
              };
              const hasSavedEndpoint = Boolean(service.public_host && service.public_port > 0);
              const suggestedHost = engine.node_public_host;
              const suggestedPort = service.listen_port;

              return (
                <li
                  key={service.id}
                  className={`space-y-3 px-4 py-3.5 ${
                    confirmable ? 'bg-surface' : 'bg-surface-muted/35 opacity-80'
                  }`}
                >
                  <div className="flex flex-wrap items-start justify-between gap-3">
                    <div className="min-w-0 flex-1 space-y-1.5">
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="text-(length:--text-sm) font-medium text-foreground wrap-anywhere">
                          {service.name}
                        </span>
                        <Badge tone={changeMeta.tone} size="sm">
                          {changeMeta.label}
                        </Badge>
                        {!service.enabled && service.change !== 'removed' && (
                          <Badge tone="neutral" size="sm">
                            已停用
                          </Badge>
                        )}
                        {service.credentials_changed && (
                          <Badge tone="warning" size="sm">
                            凭证已变化
                          </Badge>
                        )}
                        {confirmable &&
                          (service.confirmed ? (
                            <Badge tone="success" size="sm">
                              已确认
                            </Badge>
                          ) : matched ? (
                            <Badge tone="warning" size="sm">
                              待确认
                            </Badge>
                          ) : null)}
                      </div>

                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-(length:--text-xs) text-text-secondary tabular-nums">
                        <span className="font-mono text-foreground">
                          {hasSavedEndpoint
                            ? `${service.public_host}:${service.public_port}`
                            : '未配置公网入口'}
                        </span>
                        {service.listen_port > 0 && (
                          <span className="font-mono text-text-muted">
                            监听端口 :{service.listen_port}
                          </span>
                        )}
                        {!hasSavedEndpoint && suggestedHost && confirmable && (
                          <span className="font-mono text-text-muted">
                            默认建议 {suggestedHost}:{suggestedPort || '待填'}
                          </span>
                        )}
                      </div>
                    </div>

                    {canConfirm && !isEditing && (
                      <div className="flex shrink-0 flex-wrap items-center gap-2">
                        {!service.confirmed && hasSavedEndpoint ? (
                          <>
                            <Button
                              type="button"
                              size="sm"
                              variant="secondary"
                              disabled={Boolean(savingServiceId)}
                              onClick={() => openEditor(service)}
                            >
                              <Pencil size={14} strokeWidth={1.75} aria-hidden="true" />
                              修改入口
                            </Button>
                            <Button
                              type="button"
                              size="sm"
                              variant="primary"
                              loading={isSaving}
                              disabled={Boolean(savingServiceId)}
                              onClick={() => void quickConfirm(service)}
                            >
                              <Check size={14} strokeWidth={1.75} aria-hidden="true" />
                              确认当前入口
                            </Button>
                          </>
                        ) : (
                          <Button
                            type="button"
                            size="sm"
                            variant={service.confirmed ? 'secondary' : 'primary'}
                            disabled={Boolean(savingServiceId)}
                            onClick={() => openEditor(service)}
                          >
                            {service.confirmed ? (
                              <Pencil size={14} strokeWidth={1.75} aria-hidden="true" />
                            ) : (
                              <Globe size={14} strokeWidth={1.75} aria-hidden="true" />
                            )}
                            {service.confirmed ? '修改公网入口' : '配置并确认入口'}
                          </Button>
                        )}
                      </div>
                    )}
                  </div>

                  {isEditing && draft && (
                    <form
                      id={`${formIdPrefix}-${service.id}`}
                      noValidate
                      className="space-y-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 p-3.5"
                      onKeyDown={(event) => {
                        if (event.key === 'Escape' && !isSaving) {
                          event.preventDefault();
                          setDraft(null);
                        }
                      }}
                      onSubmit={(event) => {
                        event.preventDefault();
                        void submitDraft(service);
                      }}
                    >
                      <div className="grid items-start gap-3 sm:grid-cols-[minmax(0,1fr)_136px]">
                        <Input
                          label="公网地址"
                          placeholder="域名或公网 IP"
                          value={draft.host}
                          error={draft.hostError || undefined}
                          maxLength={253}
                          required
                          disabled={isSaving}
                          onChange={(event) =>
                            setDraft((prev) =>
                              prev ? { ...prev, host: event.target.value, hostError: '' } : null,
                            )
                          }
                        />
                        <Input
                          label="公网端口"
                          type="number"
                          min={1}
                          max={65535}
                          required
                          disabled={isSaving}
                          value={draft.port}
                          error={draft.portError || undefined}
                          onChange={(event) =>
                            setDraft((prev) =>
                              prev ? { ...prev, port: event.target.value, portError: '' } : null,
                            )
                          }
                        />
                      </div>

                      <div className="flex flex-wrap items-center justify-between gap-2">
                        <div className="flex flex-wrap items-center gap-2 text-(length:--text-xs) text-text-secondary">
                          {suggestedHost &&
                            (draft.host !== suggestedHost ||
                              (suggestedPort > 0 && draft.port !== String(suggestedPort))) && (
                              <Button
                                type="button"
                                size="sm"
                                variant="ghost"
                                disabled={isSaving}
                                onClick={() =>
                                  setDraft((prev) =>
                                    prev
                                      ? {
                                          ...prev,
                                          host: suggestedHost,
                                          port: suggestedPort ? String(suggestedPort) : prev.port,
                                          hostError: '',
                                          portError: '',
                                        }
                                      : null,
                                  )
                                }
                              >
                                <RotateCcw size={13} strokeWidth={1.75} aria-hidden="true" />
                                使用节点默认地址
                              </Button>
                            )}
                          {service.listen_port > 0 && (
                            <span className="font-mono tabular-nums text-text-muted">
                              服务监听端口 :{service.listen_port}
                            </span>
                          )}
                        </div>

                        <div className="flex items-center gap-2">
                          <Button
                            type="button"
                            size="sm"
                            variant="secondary"
                            disabled={isSaving}
                            onClick={() => setDraft(null)}
                          >
                            取消
                          </Button>
                          <Button type="submit" size="sm" loading={isSaving}>
                            <Check size={14} strokeWidth={1.75} aria-hidden="true" />
                            确认并保存
                          </Button>
                        </div>
                      </div>
                    </form>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </div>
    </section>
  );
}

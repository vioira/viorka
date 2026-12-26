import { useId, useLayoutEffect, useState } from 'react';
import { flushSync } from 'react-dom';
import type { EngineService } from '@/api/engines';
import { isPlainProxy, isQuicProtocol } from '@/api/protocol-presets';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import CertificateSelector, { useServiceCertificate } from './CertificateSelector';
import Hysteria2Fields, { hysteria2Issue } from './Hysteria2Fields';
import PortPicker from './PortPicker';

type ServiceValidationErrors = Partial<Record<keyof EngineService, string>>;

function validateServiceFields(
  value: EngineService,
  opts: {
    realm: boolean;
    needsTarget: boolean;
    needsServerName: boolean;
  },
): ServiceValidationErrors {
  const errors: ServiceValidationErrors = {};

  if (!value.name.trim()) {
    errors.name = opts.realm ? '请填写转发规则名称。' : '请填写代理服务名称。';
  }
  if (!value.listen_host.trim()) {
    errors.listen_host = '请填写监听 IP。';
  }
  if (!Number.isInteger(value.listen_port) || value.listen_port < 1 || value.listen_port > 65535) {
    errors.listen_port = '监听端口须为 1 至 65535 的整数。';
  }
  if (opts.needsTarget) {
    if (!value.target_host.trim()) {
      errors.target_host = opts.realm ? '请填写转发目标 IP 或域名。' : '请填写 REALITY 握手目标。';
    }
    if (
      !Number.isInteger(value.target_port) ||
      value.target_port < 1 ||
      value.target_port > 65535
    ) {
      errors.target_port = '目标端口须为 1 至 65535 的整数。';
    }
  }
  if (opts.needsServerName && !value.server_name.trim()) {
    errors.server_name = '请填写服务器名称（SNI）。';
  }
  const hasPublicHost = Boolean(value.public_host.trim());
  if (!hasPublicHost && value.public_port > 0) {
    errors.public_host = '填写公网端口时须同时填写公网 IP 或域名。';
  }
  if ((hasPublicHost && value.public_port <= 0) || value.public_port > 65535) {
    errors.public_port = '公网端口须为 1 至 65535 的整数（与公网地址成对填写）。';
  }
  return errors;
}

export function useServiceEditorChanges(
  initial: EngineService,
  value: EngineService,
  onDirtyChange: (dirty: boolean) => void,
  otherChanges = false,
) {
  const keys = Object.keys({ ...initial, ...value }) as (keyof EngineService)[];
  const dirty = otherChanges || keys.some((key) => value[key] !== initial[key]);
  useLayoutEffect(() => {
    onDirtyChange(dirty);
    return () => onDirtyChange(false);
  }, [dirty, onDirtyChange]);
}

export default function ServiceEditor({
  service,
  engine,
  nodeId,
  showPortPool,
  certificateCapable = false,
  hoppingCapable,
  hysteria2OptionsCapable,
  editing,
  returnFocus,
  onDirtyChange,
  onClose,
  onSave,
}: {
  service: EngineService;
  engine: string;
  nodeId: string;
  showPortPool: boolean;
  certificateCapable?: boolean;
  hoppingCapable?: boolean;
  hysteria2OptionsCapable?: boolean;
  editing: boolean;
  returnFocus: () => void;
  onDirtyChange: (dirty: boolean) => void;
  onClose: () => void;
  onSave: (service: EngineService) => void;
}) {
  const formId = useId();
  const { toast, dismiss } = useToastStack();
  const [value, setValue] = useState(service);
  const [fieldErrors, setFieldErrors] = useState<ServiceValidationErrors>({});
  useServiceEditorChanges(service, value, onDirtyChange);
  const [followServicePort, setFollowServicePort] = useState(
    !editing && Boolean(service.public_host),
  );
  const realm = engine === 'realm';
  const quic = isQuicProtocol(service.protocol);
  const simpleTCP = service.protocol === 'shadowsocks' || isPlainProxy(service.protocol);
  const needsTarget = !simpleTCP && !quic;
  const needsServerName = !realm && !simpleTCP && !quic;
  const candidates = useServiceCertificate(
    nodeId,
    quic && certificateCapable,
    value.certificate_id,
    value.server_name,
  );
  const certificateReady = !quic || candidates.ready;
  const fields: {
    key: keyof EngineService;
    label: string;
    numeric?: boolean;
    wide?: boolean;
  }[] = [
    { key: 'name', label: realm ? '规则名称' : '服务名称', wide: true },
    { key: 'listen_host', label: '监听 IP' },
    { key: 'listen_port', label: '监听端口', numeric: true },
    ...(needsTarget
      ? [
          { key: 'target_host' as const, label: realm ? '转发目标 IP 或域名' : 'REALITY 握手目标' },
          { key: 'target_port' as const, label: '目标端口', numeric: true },
        ]
      : []),
    ...(needsServerName
      ? [{ key: 'server_name' as const, label: '服务器名称（SNI）', wide: true }]
      : []),
    { key: 'public_host', label: '公网 IP 或域名（可选）' },
    {
      key: 'public_port',
      label: quic ? '公网 UDP 映射端口（可选）' : '公网端口（可选）',
      numeric: true,
    },
  ];
  const clearFieldError = (keys: (keyof EngineService)[]) => {
    setFieldErrors((prev) => {
      let changed = false;
      const next = { ...prev };
      for (const k of keys) {
        if (next[k]) {
          delete next[k];
          changed = true;
        }
      }
      return changed ? next : prev;
    });
  };
  return (
    <Drawer
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DrawerContent
        title={realm ? (editing ? '编辑 TCP 转发规则' : '添加 TCP 转发规则') : '编辑代理服务'}
        aria-describedby={undefined}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          returnFocus();
        }}
        footer={
          <>
            <Button type="button" variant="ghost" onClick={onClose}>
              取消
            </Button>
            <Button type="submit" variant="secondary" form={formId} disabled={!certificateReady}>
              {editing ? '更新草稿' : '加入草稿'}
            </Button>
          </>
        }
      >
        <form
          id={formId}
          className="space-y-4"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            if (!certificateReady) return;
            const errors = validateServiceFields(value, {
              realm,
              needsTarget,
              needsServerName,
            });
            if (Object.keys(errors).length > 0) {
              flushSync(() => setFieldErrors(errors));
              const first = event.currentTarget.querySelector<HTMLElement>(
                '[aria-invalid="true"]:not(:disabled), [role="alert"][tabindex="-1"]',
              );
              first?.focus();
              return;
            }
            const issue = hysteria2Issue(value, hoppingCapable, hysteria2OptionsCapable);
            if (issue) {
              toast({
                id: 'engine-service-validation',
                type: 'error',
                ...issue,
              });
              return;
            }
            dismiss('engine-service-validation');
            onSave({
              ...value,
              ...(quic
                ? {
                    certificate_source: 'panel' as const,
                    sni_override: undefined,
                    server_name: candidates.serverName,
                  }
                : {}),
            });
          }}
        >
          <div className="grid min-w-0 gap-4 min-[480px]:grid-cols-2">
            {showPortPool && (
              <div className="min-[480px]:col-span-2">
                <PortPicker
                  node={nodeId}
                  transport={quic || value.protocol === 'udp' ? 'udp' : 'tcp'}
                  onPick={(m) => {
                    setFollowServicePort(false);
                    clearFieldError(['listen_host', 'listen_port', 'public_host', 'public_port']);
                    setValue({
                      ...value,
                      listen_host: m.private_host,
                      listen_port: m.private_port,
                      public_host: m.public_host,
                      public_port: m.public_port,
                    });
                  }}
                />
              </div>
            )}
            {fields.map((field) => (
              <div
                key={field.key}
                className={field.wide ? 'min-w-0 min-[480px]:col-span-2' : 'min-w-0'}
              >
                <Input
                  name={field.key}
                  label={field.label}
                  error={fieldErrors[field.key]}
                  value={
                    field.numeric
                      ? value[field.key] === 0
                        ? ''
                        : String(value[field.key])
                      : String(value[field.key])
                  }
                  inputMode={field.numeric ? 'numeric' : undefined}
                  maxLength={field.numeric ? 5 : 253}
                  onChange={(event) => {
                    const next = event.target.value;
                    if (field.numeric && !/^\d*$/.test(next)) return;
                    if (field.key === 'public_port') setFollowServicePort(false);
                    clearFieldError(
                      field.key === 'public_host' || field.key === 'public_port'
                        ? ['public_host', 'public_port']
                        : [field.key],
                    );
                    setValue({
                      ...value,
                      ...(field.key === 'listen_port' && followServicePort
                        ? { public_port: Number(next) }
                        : {}),
                      [field.key]: field.numeric ? Number(next) : next,
                    });
                  }}
                />
              </div>
            ))}
          </div>
          {quic && (
            <div className="border-t border-border-subtle pt-4">
              <CertificateSelector
                candidates={candidates}
                certificateCapable={certificateCapable}
                onChange={(certificate_id, server_name) =>
                  setValue((old) => ({ ...old, certificate_id, server_name }))
                }
              />
            </div>
          )}
          {value.protocol === 'hysteria2' ? (
            <Hysteria2Fields
              value={value}
              onChange={setValue}
              hoppingCapable={hoppingCapable}
              optionsCapable={hysteria2OptionsCapable}
              nat={showPortPool}
            />
          ) : (
            <p className="text-(length:--text-xs) text-text-secondary">
              NAT 节点使用实际的公网映射。
            </p>
          )}
          <Checkbox
            label={realm ? '启用转发规则' : '启用服务'}
            checked={value.enabled}
            onCheckedChange={(enabled) => setValue({ ...value, enabled: enabled === true })}
          />
        </form>
      </DrawerContent>
    </Drawer>
  );
}

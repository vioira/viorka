import { useId, useLayoutEffect, useState } from 'react';
import type { EngineService } from '@/api/engines';
import { isPlainProxy, isQuicProtocol } from '@/api/protocol-presets';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import CertificateSelector, { useCertificateCandidates } from './CertificateSelector';
import PortPicker from './PortPicker';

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
  editing: boolean;
  returnFocus: () => void;
  onDirtyChange: (dirty: boolean) => void;
  onClose: () => void;
  onSave: (service: EngineService) => void;
}) {
  const formId = useId();
  const [value, setValue] = useState(service);
  useServiceEditorChanges(service, value, onDirtyChange);
  const [followServicePort, setFollowServicePort] = useState(
    !editing && Boolean(service.public_host),
  );
  const { toast } = useToastStack();
  const realm = engine === 'realm';
  const quic = isQuicProtocol(service.protocol);
  const simpleTCP = service.protocol === 'shadowsocks' || isPlainProxy(service.protocol);
  const needsTarget = !simpleTCP && !quic;
  const needsServerName = !realm && !simpleTCP;
  const certSource: 'local' | 'panel' =
    value.certificate_source ??
    (!certificateCapable || (editing && value.certificate_id) ? 'local' : 'panel');
  const needsPanelCertificate = quic && certSource === 'panel';
  const candidates = useCertificateCandidates(
    nodeId,
    value.server_name,
    certificateCapable && needsPanelCertificate,
    value.certificate_id,
  );
  const certificateReady = !needsPanelCertificate || candidates.selected;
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
            if (
              !value.name.trim() ||
              !value.listen_host ||
              (quic &&
                (certSource === 'panel'
                  ? !certificateReady
                  : !/^[A-Za-z0-9_-]{1,64}$/.test(value.certificate_id ?? ''))) ||
              (needsTarget &&
                (!value.target_host || value.target_port < 1 || value.target_port > 65535)) ||
              value.listen_port < 1 ||
              value.listen_port > 65535 ||
              Boolean(value.public_host.trim()) !== value.public_port > 0 ||
              value.public_port > 65535 ||
              (needsServerName && !value.server_name)
            ) {
              toast({
                id: 'engine-service-validation',
                type: 'error',
                title: '请补全服务配置',
                description: quic
                  ? certSource === 'panel'
                    ? '请选择覆盖 SNI 的面板证书，并检查监听地址及端口。'
                    : '请检查证书标识、SNI、监听地址及端口。'
                  : !needsTarget
                    ? '请填写名称、监听地址和有效端口，公网地址与端口须同时填写。'
                    : '名称、监听地址、目标和端口必填；REALITY 需要服务器名称。公网地址和 1–65535 端口须同时填写。',
              });
              return;
            }
            onSave({
              ...value,
              ...(quic
                ? {
                    certificate_source: certSource,
                    certificate_id: (value.certificate_id ?? '').trim(),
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
                  label={field.label}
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
                serverName={value.server_name}
                certificateCapable={certificateCapable}
                source={certSource}
                certificateId={value.certificate_id ?? ''}
                onChange={({ certificate_source, certificate_id }) =>
                  setValue((old) => ({ ...old, certificate_source, certificate_id }))
                }
              />
            </div>
          )}
          <p className="text-(length:--text-xs) text-text-secondary">
            NAT 节点使用实际的公网映射。
          </p>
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

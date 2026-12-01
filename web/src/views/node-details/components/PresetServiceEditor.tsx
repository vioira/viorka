import { useId, useState } from 'react';
import type { EngineService } from '@/api/engines';
import { isPlainProxy, isQuicProtocol, type ProtocolPreset } from '@/api/protocol-presets';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import RealityTargetFields from '@/components/proxy/RealityTargetFields';
import CertificateSelector, { useCertificateCandidates } from './CertificateSelector';
import PresetPicker, { type InboundCapabilities, presetIssue } from './PresetPicker';

export function referenceService(
  service: EngineService,
  preset: ProtocolPreset,
  nodeName: string,
): EngineService {
  const split = preset.config.target.lastIndexOf(':');
  const vless = preset.config.protocol === 'vless';
  const quic = isQuicProtocol(preset.config.protocol);
  return {
    ...service,
    preset_id: preset.id,
    protocol: preset.config.protocol === 'vless' ? undefined : preset.config.protocol,
    certificate_source: quic ? service.certificate_source : undefined,
    certificate_id: quic ? service.certificate_id : undefined,
    method: preset.config.method,
    port_override: undefined,
    target_override: undefined,
    sni_override: undefined,
    name: `${nodeName}-${preset.config.name}`,
    listen_port: preset.config.port,
    server_name: preset.config.server_name,
    target_host: !vless ? '' : preset.config.target.slice(0, split).replace(/^\[|\]$/g, ''),
    target_port: !vless ? 0 : Number(preset.config.target.slice(split + 1)),
  };
}

export default function PresetServiceEditor({
  service,
  engine,
  capabilities,
  nodeId,
  csrfToken,
  editing,
  nodeName,
  returnFocus,
  onClose,
  onSave,
}: {
  service: EngineService;
  engine: string;
  nodeId: string;
  csrfToken: string;
  capabilities: InboundCapabilities;
  editing: boolean;
  nodeName: string;
  returnFocus: () => void;
  onClose: () => void;
  onSave: (service: EngineService) => void;
}) {
  const formId = useId();
  const listenPortId = useId();
  const publicPortId = useId();
  const [value, setValue] = useState(service);
  const [followPresetName, setFollowPresetName] = useState(!editing);
  const [followListenHost, setFollowListenHost] = useState(!editing);
  const [followPublicHost, setFollowPublicHost] = useState(!editing);
  const [followServicePort, setFollowServicePort] = useState(!editing);
  const [preset, setPreset] = useState<ProtocolPreset | null>(null);
  const [portOverride, setPortOverride] = useState<string | null>(null);
  const port =
    portOverride ?? (value.port_override === undefined ? '' : String(value.port_override));
  const listenPort = port ? Number(port) : (preset?.config.port ?? value.listen_port);
  const publicPort = followServicePort
    ? value.public_host.trim()
      ? listenPort
      : 0
    : value.public_port;
  const { toast } = useToastStack();
  const quic = isQuicProtocol(preset?.config.protocol);
  const plainProxy = isPlainProxy(preset?.config.protocol);
  const certificateCapable = Boolean(capabilities.certificate_capable);
  const certSource: 'local' | 'panel' =
    value.certificate_source ??
    (!certificateCapable || (editing && value.certificate_id) ? 'local' : 'panel');
  const target = value.target_override ?? preset?.config.target ?? '';
  const serverName = value.sni_override ?? preset?.config.server_name ?? '';
  const needsPanelCertificate = quic && certSource === 'panel';
  const candidates = useCertificateCandidates(
    nodeId,
    serverName,
    certificateCapable && needsPanelCertificate,
    value.certificate_id,
  );
  const certificateReady = !needsPanelCertificate || candidates.selected;
  const [resetKey, setResetKey] = useState(0);
  const ready = preset !== null && !presetIssue(preset, engine, capabilities);
  const targetOverridden = value.target_override !== undefined || value.sni_override !== undefined;
  const needsRealityVerify = preset?.config.protocol === 'vless' && !serverName;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent
        title={editing ? '编辑服务' : '添加服务'}
        description={`节点 ${nodeName}，${engine} 引擎`}
        className="[--dialog-width:600px]"
        footer={
          <div className="flex w-full flex-wrap items-center justify-between gap-3">
            <span className="text-(length:--text-xs) text-text-secondary">
              {needsRealityVerify ? '完成握手目标检测后即可提交' : ''}
            </span>
            <div className="flex items-center gap-2.5">
              <Button type="button" variant="ghost" onClick={onClose}>
                取消
              </Button>
              <Button
                type="submit"
                variant="primary"
                form={formId}
                disabled={!ready || !certificateReady}
              >
                {editing ? '更新草稿' : '加入草稿'}
              </Button>
            </div>
          </div>
        }
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          returnFocus();
        }}
      >
        <form
          id={formId}
          className="space-y-5"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            if (!ready || !preset) return;
            if (quic) {
              if (certSource === 'panel') {
                if (!certificateReady) {
                  toast({
                    id: 'engine-service-validation',
                    type: 'error',
                    title: '请选择面板证书',
                    description: '请选择覆盖当前 SNI 且已授权到此节点的证书。',
                  });
                  return;
                }
              } else if (!/^[A-Za-z0-9_-]{1,64}$/.test(value.certificate_id ?? '')) {
                toast({
                  id: 'engine-service-validation',
                  type: 'error',
                  title: '请填写节点证书标识',
                  description: '标识须为 1 至 64 位字母、数字、下划线或连字符。',
                });
                return;
              }
            }
            if (preset.config.protocol === 'vless' && !serverName) {
              toast({
                id: 'engine-service-validation',
                type: 'error',
                title: '请先检测握手目标',
                description: '验证通过后将自动提取可用证书域名（SNI），也可使用优选域名。',
              });
              return;
            }
            const split = target.lastIndexOf(':');
            if (
              !value.name.trim() ||
              !value.listen_host.trim() ||
              listenPort < 1 ||
              listenPort > 65535 ||
              Boolean(value.public_host.trim()) !== publicPort > 0 ||
              publicPort > 65535
            ) {
              toast({
                id: 'engine-service-validation',
                type: 'error',
                title: '请检查节点参数',
                description: '端口须为 1 至 65535，请填写监听地址，公网地址与端口须同时填写。',
              });
              return;
            }
            onSave({
              ...value,
              certificate_source: quic ? certSource : undefined,
              certificate_id: quic ? (value.certificate_id ?? '').trim() : undefined,
              name: value.name.trim(),
              listen_host: value.listen_host.trim(),
              server_name: serverName,
              port_override: port ? listenPort : undefined,
              target_host: target.slice(0, Math.max(0, split)).replace(/^\[|\]$/g, ''),
              target_port: target ? Number(target.slice(split + 1)) : 0,
              listen_port: listenPort,
              public_host: value.public_host.trim(),
              public_port: publicPort,
            });
          }}
        >
          {/* Section 1: Protocol Preset & Listen Settings */}
          <div className="min-w-0 space-y-4">
            <PresetPicker
              capabilities={capabilities}
              engine={engine}
              value={value.preset_id ?? ''}
              onResolve={setPreset}
              onSelect={(next) => {
                setPreset(next);
                const referenced = referenceService(value, next, nodeName);
                const plain = isPlainProxy(next.config.protocol);
                setValue({
                  ...referenced,
                  name: followPresetName ? referenced.name : value.name,
                  ...(followListenHost && {
                    listen_host: plain ? '127.0.0.1' : service.listen_host,
                  }),
                  ...(followPublicHost && { public_host: plain ? '' : service.public_host }),
                });
                setPortOverride('');
              }}
            />

            <Input
              label="服务名称"
              value={value.name}
              maxLength={128}
              disabled={!ready}
              onChange={(event) => {
                setFollowPresetName(false);
                setValue({ ...value, name: event.target.value });
              }}
            />

            <div className="grid min-w-0 gap-3.5 min-[480px]:grid-cols-[minmax(0,1fr)_minmax(0,0.68fr)]">
              <Input
                label="监听 IP"
                className="font-mono"
                value={value.listen_host}
                maxLength={45}
                description={
                  plainProxy
                    ? '本机程序可使用回环地址。供内网设备使用时，请填写节点的内网 IP。'
                    : undefined
                }
                onChange={(event) => {
                  setFollowListenHost(false);
                  setValue({ ...value, listen_host: event.target.value });
                }}
              />
              <div className="min-w-0">
                <div className="mb-2 flex items-center justify-between gap-2">
                  <label
                    htmlFor={listenPortId}
                    className="text-(length:--text-sm) font-medium text-text-muted"
                  >
                    监听端口
                  </label>
                  {port && (
                    <span className="text-(length:--text-xs) font-medium text-accent">已覆盖</span>
                  )}
                </div>
                <Input
                  id={listenPortId}
                  label="监听端口"
                  hideLabel
                  className="font-mono tabular-nums"
                  inputMode="numeric"
                  maxLength={5}
                  disabled={!ready}
                  value={port}
                  placeholder={preset ? `沿用默认 ${preset.config.port}` : '沿用协议配置'}
                  onChange={(event) => {
                    if (/^\d*$/.test(event.target.value)) setPortOverride(event.target.value);
                  }}
                />
              </div>
            </div>

            {preset && (quic || preset.config.protocol === 'shadowsocks') && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-(--radius-control) border border-border-subtle bg-background px-3.5 py-2.5 text-(length:--text-xs)">
                <span className="text-text-secondary">
                  {preset.config.protocol === 'shadowsocks' ? '加密方式' : '证书域名（SNI）'}
                </span>
                <span className="wrap-anywhere font-mono text-foreground">
                  {preset.config.method || preset.config.server_name}
                </span>
              </div>
            )}
          </div>

          {/* Section 2: REALITY Target or QUIC Certificate */}
          {preset?.config.protocol === 'vless' && (
            <div className="min-w-0 border-t border-border-subtle pt-4">
              <RealityTargetFields
                key={`${preset.id}-${resetKey}`}
                target={target}
                serverName={serverName}
                nodeId={nodeId}
                csrfToken={csrfToken}
                nodeName={nodeName}
                overridden={targetOverridden}
                onReset={() => {
                  setResetKey((n) => n + 1);
                  setValue((old) => ({
                    ...old,
                    target_override: undefined,
                    sni_override: undefined,
                  }));
                }}
                onChange={(nextTarget, nextName) => {
                  // Rechecking the inherited pair only refreshes certificate choices.
                  if (nextTarget === target && nextName === serverName) return;
                  setValue((old) => ({
                    ...old,
                    target_override: nextTarget,
                    sni_override: nextName,
                  }));
                }}
              />
            </div>
          )}

          {quic && (
            <div className="min-w-0 border-t border-border-subtle pt-4">
              <CertificateSelector
                candidates={candidates}
                serverName={serverName}
                certificateCapable={certificateCapable}
                source={certSource}
                certificateId={value.certificate_id ?? ''}
                disabled={!ready}
                onChange={({ certificate_source, certificate_id }) =>
                  setValue((old) => ({ ...old, certificate_source, certificate_id }))
                }
              />
            </div>
          )}

          {/* Section 3: Public Endpoint */}
          <fieldset className="min-w-0 space-y-3 border-t border-border-subtle pt-4">
            <legend className="sr-only">公网入口（可选）</legend>
            <div className="flex flex-wrap items-baseline justify-between gap-2">
              <div className="flex items-center gap-2">
                <span className="text-(length:--text-sm) font-medium text-foreground">
                  公网入口
                </span>
                <Badge size="sm" tone="neutral">
                  可选
                </Badge>
              </div>
              <span className="text-(length:--text-xs) text-text-secondary">
                {plainProxy
                  ? '留空时使用具体的监听 IP 生成连接。监听所有地址时，请填写客户端可达的入口。'
                  : 'NAT 节点请填公网映射，留空不生成连接'}
              </span>
            </div>
            <div className="grid min-w-0 gap-3.5 min-[480px]:grid-cols-[minmax(0,1fr)_minmax(0,0.68fr)]">
              <Input
                label="公网 IP 或域名"
                placeholder="例如 node.example.com"
                className="font-mono"
                value={value.public_host}
                maxLength={253}
                onChange={(event) => {
                  setFollowPublicHost(false);
                  setValue({ ...value, public_host: event.target.value });
                }}
              />
              <div className="min-w-0">
                <div className="mb-2 flex items-center justify-between gap-2">
                  <label
                    htmlFor={publicPortId}
                    className="text-(length:--text-sm) font-medium text-text-muted"
                  >
                    {quic ? '公网 UDP 映射端口' : '公网端口'}
                  </label>
                  {followServicePort && Boolean(value.public_host.trim()) && (
                    <span className="text-(length:--text-xs) text-text-secondary">
                      跟随监听端口
                    </span>
                  )}
                </div>
                <Input
                  id={publicPortId}
                  label={quic ? '公网 UDP 映射端口' : '公网端口'}
                  hideLabel
                  value={publicPort || ''}
                  inputMode="numeric"
                  maxLength={5}
                  className="font-mono tabular-nums"
                  onChange={(event) => {
                    if (/^\d*$/.test(event.target.value)) {
                      setFollowServicePort(false);
                      setValue({ ...value, public_port: Number(event.target.value) });
                    }
                  }}
                />
              </div>
            </div>
          </fieldset>
        </form>
      </DialogContent>
    </Dialog>
  );
}

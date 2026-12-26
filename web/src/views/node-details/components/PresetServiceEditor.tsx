import { Info } from 'lucide-react';
import { useId, useState } from 'react';
import type { EngineService } from '@/api/engines';
import {
  isPlainProxy,
  isQuicProtocol,
  type PresetConfig,
  type ProtocolPreset,
} from '@/api/protocol-presets';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import RealityTargetFields from '@/components/proxy/RealityTargetFields';
import { serviceNameIssue, suggestedServiceName } from '@/components/proxy/service-names';
import CertificateSelector, { useServiceCertificate } from './CertificateSelector';
import Hysteria2Fields, { hysteria2Issue } from './Hysteria2Fields';
import PortPicker from './PortPicker';
import PresetPicker, { type InboundCapabilities, presetIssue } from './PresetPicker';
import { useServiceEditorChanges } from './ServiceEditor';
import { singboxMeteringUnavailable } from './SingboxMeteringHelp';

const sharedShadowsocksMethods = [
  'aes-128-gcm',
  'aes-256-gcm',
  'chacha20-ietf-poly1305',
  '2022-blake3-aes-128-gcm',
  '2022-blake3-aes-256-gcm',
];

export function sharedPresetSupported(engine: string, { protocol, method }: PresetConfig) {
  if (engine === 'xray') return protocol === 'vless';
  if (engine !== 'sing-box') return false;
  if (protocol === 'shadowsocks') return sharedShadowsocksMethods.includes(method ?? '');
  return !method && (protocol === 'vless' || isPlainProxy(protocol) || isQuicProtocol(protocol));
}

export function sharedEntryNotice({
  editing,
  engine,
  capabilities,
  mayCreateShared,
  sharedUsers,
}: {
  editing: boolean;
  engine: string;
  capabilities: InboundCapabilities;
  mayCreateShared: boolean;
  sharedUsers: boolean | undefined;
}): { disabled: boolean; description?: string; tooltip?: string } {
  const disabled = editing || (!mayCreateShared && !sharedUsers);
  if (editing) {
    return { disabled, tooltip: '凭据模式在创建入口时确定。' };
  }
  if (engine === 'xray') {
    if (mayCreateShared) {
      return { disabled, description: '每个订阅用户使用独立 UUID，分别统计用量。' };
    }
    const reason = '此 Agent 未声明 Xray 共享开户能力。';
    return disabled ? { disabled, tooltip: reason } : { disabled, description: reason };
  }
  if (!capabilities.singbox_users_capable) {
    const reason = `${singboxMeteringUnavailable}请在「更多操作」的「共享开户与按用户计量」中查看环境要求。`;
    return disabled ? { disabled, tooltip: reason } : { disabled, description: reason };
  }
  if (!capabilities.singbox_metering) {
    const reason = '请先在「更多操作」中启用「共享开户与按用户计量」。';
    return disabled ? { disabled, tooltip: reason } : { disabled, description: reason };
  }
  return {
    disabled,
    description: '分别统计每位用户的用量。授权批次生效时会重启当前实例，并中断该实例的现有连接。',
  };
}

export function referenceService(
  service: EngineService,
  preset: ProtocolPreset,
  nodeName: string,
  engine = 'xray',
  nodeCountryCode?: string,
): EngineService {
  const split = preset.config.target.lastIndexOf(':');
  const vless = preset.config.protocol === 'vless';
  const quic = isQuicProtocol(preset.config.protocol);
  const hy2 = preset.config.protocol === 'hysteria2';
  const certificateId = quic ? (preset.config.certificate_id ?? service.certificate_id) : undefined;
  const keepName =
    quic &&
    isQuicProtocol(service.protocol) &&
    !!certificateId &&
    certificateId === service.certificate_id;
  return {
    ...service,
    preset_id: preset.id,
    hopping_ports: hy2 ? service.hopping_ports : undefined,
    hop_interval: hy2 ? service.hop_interval : undefined,
    masquerade: hy2 ? service.masquerade : undefined,
    masquerade_url: hy2 ? service.masquerade_url : undefined,
    masquerade_title: hy2 ? service.masquerade_title : undefined,
    masquerade_body: hy2 ? service.masquerade_body : undefined,
    obfs: hy2 ? service.obfs : undefined,
    shared_users: sharedPresetSupported(engine, preset.config) ? service.shared_users : undefined,
    protocol: preset.config.protocol === 'vless' ? undefined : preset.config.protocol,
    certificate_source: quic ? 'panel' : undefined,
    certificate_id: certificateId,
    method: preset.config.method,
    port_override: undefined,
    target_override: undefined,
    sni_override: undefined,
    name: suggestedServiceName(nodeName, preset.config.name, nodeCountryCode),
    listen_port: preset.config.port,
    server_name: keepName ? service.server_name : quic ? '' : preset.config.server_name,
    target_host: !vless ? '' : preset.config.target.slice(0, split).replace(/^\[|\]$/g, ''),
    target_port: !vless ? 0 : Number(preset.config.target.slice(split + 1)),
  };
}

export default function PresetServiceEditor({
  service,
  engine,
  capabilities,
  nodeId,
  showPortPool,
  csrfToken,
  administrator,
  editing,
  nodeName,
  nodeCountryCode,
  returnFocus,
  onDirtyChange,
  onClose,
  onSave,
}: {
  service: EngineService;
  engine: string;
  nodeId: string;
  showPortPool: boolean;
  csrfToken: string;
  administrator: boolean;
  capabilities: InboundCapabilities;
  editing: boolean;
  nodeName: string;
  nodeCountryCode?: string;
  returnFocus: () => void;
  onDirtyChange: (dirty: boolean) => void;
  onClose: () => void;
  onSave: (service: EngineService) => void;
}) {
  const formId = useId();
  const listenPortId = useId();
  const publicPortId = useId();
  const sharedReasonId = useId();
  const [value, setValue] = useState(service);
  const [sharedPreference, setSharedPreference] = useState(service.shared_users);
  const [followPresetName, setFollowPresetName] = useState(!editing);
  const [followListenHost, setFollowListenHost] = useState(!editing);
  const [followServicePort, setFollowServicePort] = useState(!editing);
  const [preset, setPreset] = useState<ProtocolPreset | null>(null);
  const [portOverride, setPortOverride] = useState<string | null>(null);
  const port =
    portOverride ?? (value.port_override === undefined ? '' : String(value.port_override));
  useServiceEditorChanges(
    service,
    value,
    onDirtyChange,
    port !== String(service.port_override ?? '') || sharedPreference !== service.shared_users,
  );
  const listenPort = port ? Number(port) : (preset?.config.port ?? value.listen_port);
  const publicPort = followServicePort
    ? value.public_host.trim()
      ? listenPort
      : 0
    : value.public_port;
  const { toast, dismiss } = useToastStack();
  const quic = isQuicProtocol(preset?.config.protocol);
  const plainProxy = isPlainProxy(preset?.config.protocol);
  const certificateCapable = Boolean(capabilities.certificate_capable);
  const target = value.target_override ?? preset?.config.target ?? '';
  const boundId = preset?.config.certificate_id;
  const certificateId = boundId ?? value.certificate_id;
  const candidates = useServiceCertificate(
    nodeId,
    quic && certificateCapable,
    certificateId,
    value.server_name,
    preset?.config.certificate_domains,
  );
  const serverName = quic
    ? candidates.serverName
    : (value.sni_override ?? preset?.config.server_name ?? '');
  const certificateReady = !quic || candidates.ready;
  const [resetKey, setResetKey] = useState(0);
  const supportsShared = preset !== null && sharedPresetSupported(engine, preset.config);
  const mayCreateShared =
    supportsShared &&
    (engine === 'xray'
      ? capabilities.shared_users_capable === true
      : administrator &&
        capabilities.singbox_users_capable === true &&
        capabilities.singbox_metering === true);
  const sharedUsers = editing
    ? service.shared_users
    : supportsShared && (sharedPreference ?? (engine === 'sing-box' && mayCreateShared));
  const {
    disabled: sharedDisabled,
    description: sharedDescription,
    tooltip: sharedTooltip,
  } = sharedEntryNotice({
    editing,
    engine,
    capabilities,
    mayCreateShared,
    sharedUsers,
  });
  const selectionIssue = ({ config }: ProtocolPreset) =>
    editing &&
    service.shared_users &&
    (config.protocol !== (service.protocol ?? 'vless') ||
      (config.method ?? '') !== (service.method ?? ''))
      ? '共享入口创建后不可更改入站协议或加密方式。'
      : '';
  const ready =
    preset !== null && !presetIssue(preset, engine, capabilities) && !selectionIssue(preset);
  const sharedChoiceValid = editing || !sharedUsers || mayCreateShared;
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
                disabled={!ready || !certificateReady || !sharedChoiceValid}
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
            if (!ready || !preset || !sharedChoiceValid) return;
            const name = value.name.trim();
            const nameIssue = serviceNameIssue(name, '服务名称');
            if (nameIssue) {
              toast({ id: 'engine-service-validation', type: 'error', title: nameIssue });
              return;
            }
            if (!certificateReady) return;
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
            const issue = hysteria2Issue(
              value,
              capabilities.hopping_capable,
              capabilities.hysteria2_options_capable,
            );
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
              shared_users: sharedUsers || undefined,
              certificate_source: quic ? 'panel' : undefined,
              certificate_id: quic ? certificateId : undefined,
              sni_override: quic ? undefined : value.sni_override,
              name,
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
              selectionIssue={selectionIssue}
              onSelect={(next) => {
                setPreset(next);
                const referenced = referenceService(value, next, nodeName, engine, nodeCountryCode);
                const plain = isPlainProxy(next.config.protocol);
                setValue({
                  ...referenced,
                  name: followPresetName ? referenced.name : value.name,
                  ...(followListenHost && {
                    listen_host: plain ? '127.0.0.1' : service.listen_host,
                  }),
                });
                setPortOverride('');
              }}
            />

            {ready && showPortPool && (
              <PortPicker
                node={nodeId}
                transport={quic ? 'udp' : 'tcp'}
                onPick={(m) => {
                  setFollowListenHost(false);
                  setFollowServicePort(false);
                  setPortOverride(String(m.private_port));
                  setValue({
                    ...value,
                    listen_host: m.private_host,
                    listen_port: m.private_port,
                    public_host: m.public_host,
                    public_port: m.public_port,
                  });
                }}
              />
            )}
            {supportsShared &&
              (engine === 'xray' || administrator || sharedUsers) &&
              (sharedTooltip ? (
                <div className="min-w-0">
                  <Tooltip content={sharedTooltip} openOnClick>
                    <span
                      // biome-ignore lint/a11y/noNoninteractiveTabindex: Tooltip content must also be reachable by keyboard while the inner checkbox is disabled.
                      tabIndex={0}
                      aria-describedby={sharedReasonId}
                      className="inline-flex max-w-full cursor-not-allowed items-center gap-1.5 rounded-(--radius-control) pr-1"
                    >
                      <span className="pointer-events-none">
                        <Checkbox
                          label="使用个人凭据共享入口"
                          checked={sharedUsers === true}
                          disabled={sharedDisabled}
                          aria-describedby={sharedReasonId}
                          onCheckedChange={(checked) => setSharedPreference(checked === true)}
                        />
                      </span>
                      <Info
                        size={14}
                        strokeWidth={1.75}
                        aria-hidden="true"
                        className="shrink-0 text-text-muted"
                      />
                    </span>
                  </Tooltip>
                  <span id={sharedReasonId} className="sr-only">
                    {sharedTooltip}
                  </span>
                </div>
              ) : (
                <Checkbox
                  label="使用个人凭据共享入口"
                  description={sharedDescription}
                  checked={sharedUsers === true}
                  disabled={sharedDisabled}
                  onCheckedChange={(checked) => setSharedPreference(checked === true)}
                />
              ))}
            <div className="[&_label]:text-text-secondary!">
              <Input
                label="服务名称"
                className="text-ellipsis focus:text-clip enabled:border-text-muted! enabled:focus:border-(--accent-strong)!"
                value={value.name}
                title={value.name}
                maxLength={128}
                disabled={!ready}
                onChange={(event) => {
                  setFollowPresetName(false);
                  setValue({ ...value, name: event.target.value });
                }}
              />
            </div>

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

            {preset?.config.protocol === 'shadowsocks' && (
              <div className="flex flex-wrap items-center justify-between gap-2 rounded-(--radius-control) border border-border-subtle bg-background px-3.5 py-2.5 text-(length:--text-xs)">
                <span className="text-text-secondary">加密方式</span>
                <span className="wrap-anywhere font-mono text-foreground">
                  {preset.config.method}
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
                bound={!!boundId}
                certificateCapable={certificateCapable}
                disabled={!ready}
                onChange={(certificate_id, server_name) =>
                  setValue((old) => ({ ...old, certificate_id, server_name }))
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
                onChange={(event) => setValue({ ...value, public_host: event.target.value })}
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
            {preset?.config.protocol === 'hysteria2' && (
              <Hysteria2Fields
                value={value}
                onChange={setValue}
                hoppingCapable={capabilities.hopping_capable}
                optionsCapable={capabilities.hysteria2_options_capable}
                nat={showPortPool}
              />
            )}
          </fieldset>
        </form>
      </DialogContent>
    </Dialog>
  );
}

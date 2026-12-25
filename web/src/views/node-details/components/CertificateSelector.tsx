import { useId, useState } from 'react';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import PanelCertificateField, {
  coversServerName,
  serviceDomains,
  usePanelCertificates,
} from '@/components/proxy/PanelCertificateField';
import { validDNSHost } from '@/utils/endpoint-host';

export function concreteServerName(pattern: string, prefix: string) {
  if (!pattern.startsWith('*.')) return pattern;
  const name = prefix + pattern.slice(1);
  return !prefix.includes('.') && validDNSHost(name) ? name.toLowerCase() : '';
}

export function serviceCertificateName(domains: string[], serverName: string) {
  if (domains.length === 1 && !domains[0].startsWith('*.')) return domains[0];
  return coversServerName(domains, serverName) ? serverName.toLowerCase() : '';
}

export function useServiceCertificate(
  nodeId: string,
  enabled: boolean,
  certificateId: string | undefined,
  serverName: string,
  scope?: string[],
) {
  const candidates = usePanelCertificates(enabled, nodeId);
  const certificate = candidates.items?.find((cert) => cert.id === certificateId);
  const domains = serviceDomains(certificate?.domains ?? [], scope);
  const name = serviceCertificateName(domains, serverName);
  return {
    ...candidates,
    certificateId,
    certificate,
    domains,
    serverName: name,
    ready: candidates.verified && !!name,
  };
}

function CertificateDomain({
  domains,
  serverName,
  disabled,
  onChange,
}: {
  domains: string[];
  serverName: string;
  disabled: boolean;
  onChange: (name: string) => void;
}) {
  const id = useId();
  const [pattern, setPattern] = useState(
    () =>
      domains.find((name) => name === serverName) ??
      domains.find(
        (name) => name.startsWith('*.') && (!serverName || coversServerName([name], serverName)),
      ) ??
      '',
  );
  const [prefix, setPrefix] = useState(() =>
    pattern.startsWith('*.') && serverName ? serverName.split('.')[0] : '',
  );
  const wildcard = pattern.startsWith('*.');
  const suffix = pattern.slice(1);
  const invalid = wildcard && !!prefix && !concreteServerName(pattern, prefix);
  const label = '证书域名（SNI）';
  if (domains.length === 1 && !wildcard)
    return <Input label={label} value={domains[0]} readOnly className="font-mono" />;
  return (
    <div className="min-w-0 space-y-2">
      {domains.length > 1 && (
        <Select
          label={label}
          value={pattern}
          disabled={disabled}
          placeholder="选择证书覆盖的域名"
          options={domains.map((name) => ({ value: name, label: name }))}
          onValueChange={(name) => {
            if (!domains.includes(name)) return;
            setPattern(name);
            onChange(concreteServerName(name, prefix));
          }}
        />
      )}
      {wildcard && (
        <>
          {domains.length === 1 && (
            <label
              htmlFor={id}
              className="block text-(length:--text-sm) font-medium text-foreground"
            >
              {label}
            </label>
          )}
          <div className="flex min-w-0 items-center gap-2">
            <div className="min-w-0 flex-1">
              <Input
                id={id}
                label="子域名前缀"
                hideLabel
                disabled={disabled}
                value={prefix}
                required
                autoComplete="off"
                autoCapitalize="none"
                spellCheck={false}
                placeholder="子域名前缀"
                aria-invalid={invalid || undefined}
                aria-describedby={`${id}-suffix ${id}-hint`}
                className="font-mono"
                onChange={(event) => {
                  const next = event.target.value;
                  setPrefix(next);
                  onChange(concreteServerName(pattern, next));
                }}
              />
            </div>
            <span
              id={`${id}-suffix`}
              className="max-w-[55%] font-mono text-(length:--text-sm) text-foreground wrap-anywhere"
            >
              {suffix}
            </span>
          </div>
          <p
            id={`${id}-hint`}
            className={`text-(length:--text-xs) wrap-anywhere ${invalid ? 'text-danger' : 'text-text-secondary'}`}
          >
            {invalid
              ? `前缀限 1 至 ${Math.min(63, 253 - suffix.length)} 位字母、数字或连字符，首尾不能是连字符。`
              : serverName
                ? `完整域名 ${serverName}`
                : '只需填写一级子域名前缀，例如 osaka。'}
          </p>
        </>
      )}
    </div>
  );
}

export default function CertificateSelector({
  candidates,
  bound = false,
  certificateCapable,
  disabled = false,
  onChange,
}: {
  candidates: ReturnType<typeof useServiceCertificate>;
  bound?: boolean;
  certificateCapable: boolean;
  disabled?: boolean;
  onChange: (certificateId: string, serverName: string) => void;
}) {
  const { certificateId, certificate, domains, serverName, verified } = candidates;
  if (!certificateCapable)
    return (
      <p className="text-(length:--text-sm) text-text-secondary">
        节点不支持面板证书，请更新 Agent 并检查证书存储权限。
      </p>
    );
  return (
    <div className="min-w-0 space-y-4">
      <PanelCertificateField
        mode={bound ? 'bound' : 'service'}
        candidates={candidates}
        certificateId={certificateId}
        disabled={disabled}
        onChange={(cert) => {
          if (cert && !bound) onChange(cert.id, serviceCertificateName(cert.domains, serverName));
        }}
      />
      {certificate &&
        (domains.length ? (
          <CertificateDomain
            key={`${certificate.id}:${domains.join(',')}`}
            domains={domains}
            serverName={serverName}
            disabled={disabled || !verified}
            onChange={(name) => onChange(certificate.id, name)}
          />
        ) : (
          <p className="text-(length:--text-xs) text-text-secondary">
            此节点的证书版本未覆盖协议配置中的域名，请先同步证书。
          </p>
        ))}
    </div>
  );
}

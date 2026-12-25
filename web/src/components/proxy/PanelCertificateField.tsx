import { ExternalLink } from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router';
import { type CertificateSummary, formatCalendarDate, listCertificates } from '@/api/certificates';
import { readAllPages } from '@/api/pagination';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { RefreshButton } from '@/components/refresh-button';
import { useServerEvent } from '@/hooks/realtime';
import { validDNSHost } from '@/utils/endpoint-host';

export function coversServerName(domains: string[], serverName: string) {
  if (!validDNSHost(serverName)) return false;
  const name = serverName.toLowerCase();
  const dot = name.indexOf('.');
  return domains.some((domain) => {
    const pattern = domain.toLowerCase();
    return pattern === name || (dot > 0 && pattern === `*${name.slice(dot)}`);
  });
}

function coversPattern(scope: string[], name: string) {
  return name.startsWith('*.') ? scope.includes(name) : coversServerName(scope, name);
}

export function certificateDomainsWithin(names: string[], scope: string[]) {
  return names.length > 0 && names.every((name) => coversPattern(scope, name));
}

// A node may still be pinned to an earlier version of the panel certificate.
// Only offer the intersection of that version and the saved preset scope.
export function serviceDomains(names: string[], scope?: string[]) {
  const allowed = scope
    ? [
        ...names.filter((name) => coversPattern(scope, name)),
        ...scope.filter((name) => coversPattern(names, name)),
      ]
    : names;
  return [...new Set(allowed)].sort();
}

export function usePanelCertificates(
  enabled: boolean,
  nodeId?: string,
  originalDomains?: string[],
) {
  const { toast, dismiss } = useToastStack();
  const [result, setResult] = useState<{
    nodeId?: string;
    items: CertificateSummary[];
    verified: boolean;
  } | null>(null);
  const [loading, setLoading] = useState(false);
  const abortRef = useRef<AbortController | null>(null);

  const toastId = `cert-selector-${nodeId ?? 'preset'}`;

  const loadCandidates = useCallback(async () => {
    if (!enabled || nodeId === '') {
      abortRef.current?.abort();
      setResult(null);
      setLoading(false);
      return;
    }
    abortRef.current?.abort();
    const abort = new AbortController();
    abortRef.current = abort;
    setLoading(true);
    try {
      const candidates = await readAllPages(
        100,
        (pageIndex, pageSize) =>
          listCertificates(
            { node_id: nodeId, status: nodeId ? 'available' : 'preset', pageIndex, pageSize },
            abort.signal,
          ),
        (cert) => cert.id,
      );
      if (abort.signal.aborted) return;
      dismiss(toastId);
      setResult({ nodeId, items: candidates, verified: true });
    } catch (error) {
      if (!abort.signal.aborted) {
        setResult((previous) => previous && { ...previous, verified: false });
        toast({
          id: toastId,
          type: 'error',
          title: '未能读取可用证书',
          description: error instanceof Error ? error.message : '请刷新候选证书后重试。',
        });
      }
    } finally {
      if (!abort.signal.aborted) setLoading(false);
    }
  }, [enabled, nodeId, toast, dismiss, toastId]);

  useEffect(() => {
    void loadCandidates();
    return () => {
      abortRef.current?.abort();
      dismiss(toastId);
    };
  }, [loadCandidates, dismiss, toastId]);

  useServerEvent(
    (event) => {
      if (
        enabled &&
        (event.type === 'ready' ||
          (event.type === 'change' &&
            (event.change.kind === 'certificate.updated' ||
              event.change.kind === 'certificate.scan.completed')))
      )
        void loadCandidates();
    },
    enabled
      ? [
          { kind: 'certificate.updated', all: true },
          { kind: 'certificate.scan.completed', all: true },
        ]
      : [],
  );

  const available = enabled && result && result.nodeId === nodeId ? result.items : null;
  const items =
    available && originalDomains
      ? available.filter((cert) => certificateDomainsWithin(cert.domains, originalDomains))
      : available;
  return {
    items,
    loading,
    verified: Boolean(items && !loading && result?.verified),
    loadCandidates,
  };
}

function certificateLabel(cert: CertificateSummary) {
  const names = cert.domains.slice(0, 2).join('、');
  const extra = cert.domains.length > 2 ? ` 等 ${cert.domains.length} 个域名` : '';
  return `${cert.name}（${names}${extra}）`;
}

export default function PanelCertificateField({
  candidates,
  certificateId,
  originalDomains,
  disabled = false,
  mode,
  onChange,
}: {
  candidates: ReturnType<typeof usePanelCertificates>;
  certificateId?: string;
  originalDomains?: string[];
  disabled?: boolean;
  mode: 'preset' | 'bound' | 'service';
  onChange: (cert: CertificateSummary | undefined) => void;
}) {
  const { items, verified, loading, loadCandidates } = candidates;
  const hint = useId();
  const preset = mode === 'preset';
  const bound = mode === 'bound';
  const optional = preset && !originalDomains;
  const cert = items?.find((item) => item.id === certificateId);
  const unavailable = verified && !!certificateId && !cert;
  const label = preset
    ? optional
      ? '默认域名证书（可选）'
      : '默认域名证书'
    : bound
      ? '面板证书（跟随协议配置）'
      : '面板证书';
  const options = [
    ...(optional ? [{ value: 'none', label: '在添加服务时选择' }] : []),
    ...(unavailable && !bound
      ? [{ value: certificateId, label: '原证书已不可用，请重新选择', disabled: true }]
      : []),
    ...(items ?? []).map((item) => ({ value: item.id, label: certificateLabel(item) })),
  ];
  const placeholder = loading
    ? '正在读取证书…'
    : !verified
      ? '请刷新可用证书'
      : !items?.length
        ? '暂无可用证书'
        : '选择面板证书';
  function guidance() {
    if (!verified) return undefined;
    if (bound && !cert) return '请检查默认证书的有效期及此节点的证书授权。';
    if (preset && originalDomains) {
      if (cert && cert.domains.join(',') === originalDomains.join(','))
        return '换证须覆盖已用域名，且不能扩大范围或取消绑定。';
      return `新证书须覆盖已用域名，且不能超出原范围 ${originalDomains.join('、')}。`;
    }
    if (preset && !items?.length) return '暂无可用证书，可在添加服务时选择。';
    if (preset)
      return cert
        ? '绑定后，服务使用此证书。换证时不能扩大域名范围或取消绑定。'
        : '留空时，各节点可分别选择已授权的面板证书。';
    if (!items?.length) return '此节点暂无可用证书，请检查证书授权和有效期。';
    if (!cert) return '仅列出此节点已获授权的有效证书。';
    return undefined;
  }
  return (
    <div className="min-w-0 space-y-2">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <span className="text-(length:--text-sm) font-medium text-foreground">{label}</span>
        <Link
          target="_blank"
          rel="noopener"
          aria-label="管理证书（在新标签页打开）"
          to="/proxy/certificates"
          className="inline-flex items-center gap-1 text-(length:--text-xs) text-(--accent-strong) hover:underline focus-visible:underline"
        >
          管理证书 <ExternalLink size={12} strokeWidth={1.75} aria-hidden="true" />
        </Link>
      </div>
      <div className="flex min-w-0 items-center gap-2">
        <div className="min-w-0 flex-1">
          {bound ? (
            <div className="flex min-h-10 flex-wrap items-center justify-between gap-x-3 gap-y-1 rounded-(--radius-control) border border-border-subtle bg-surface-muted px-3 py-2 text-(length:--text-sm) wrap-anywhere">
              {cert ? (
                <>
                  <span>{cert.name}</span>
                  <span className="text-(length:--text-xs) text-text-secondary">
                    {formatCalendarDate(cert.not_after)} 到期
                  </span>
                </>
              ) : unavailable ? (
                '协议配置绑定的证书不可用'
              ) : (
                placeholder
              )}
            </div>
          ) : (
            <Select
              name="certificate_id"
              label={label}
              hideLabel
              aria-invalid={unavailable || undefined}
              aria-describedby={hint}
              value={cert || unavailable ? certificateId : optional && !certificateId ? 'none' : ''}
              placeholder={placeholder}
              options={options}
              disabled={disabled || !verified || (!items?.length && !unavailable)}
              onValueChange={(id) => {
                if (!verified || !id) return;
                const next = items?.find((item) => item.id === id);
                if (next || (optional && id === 'none')) onChange(next);
              }}
            />
          )}
        </div>
        <RefreshButton
          label="刷新候选证书"
          loading={loading}
          disabled={disabled || loading}
          onClick={() => void loadCandidates()}
        />
      </div>
      <div
        id={hint}
        className="space-y-1 text-(length:--text-xs) text-text-secondary wrap-anywhere"
      >
        {preset && cert && (
          <p>
            {cert.domains.join('、')}，{formatCalendarDate(cert.not_after)} 到期
          </p>
        )}
        {guidance()}
      </div>
    </div>
  );
}

import { ExternalLink, RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { Link } from 'react-router';
import {
  type CertificateSummary,
  certificateSourceLabel,
  formatCalendarDate,
  listCertificates,
} from '@/api/certificates';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useServerEvent } from '@/hooks/realtime';

export function useCertificateCandidates(
  nodeId: string,
  serverName: string,
  enabled: boolean,
  certificateId: string | undefined,
) {
  const { toast } = useToastStack();
  const [result, setResult] = useState<{
    nodeId: string;
    sni: string;
    items: CertificateSummary[];
    verified: boolean;
  } | null>(null);
  const [loading, setLoading] = useState(false);
  const abortRef = useRef<AbortController | null>(null);

  const trimmedSni = serverName.trim();

  const loadCandidates = useCallback(async () => {
    if (!enabled || !nodeId || !trimmedSni) {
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
      const params = { node_id: nodeId, sni: trimmedSni, limit: 100 };
      const candidates: CertificateSummary[] = [];
      const cursors = new Set<string>();
      let after = '';
      do {
        const page = await listCertificates({ ...params, after }, abort.signal);
        if (abort.signal.aborted) return;
        candidates.push(...page.items);
        after = page.next_cursor;
        if (after && cursors.has(after)) throw new Error('证书分页未前进，请刷新候选证书。');
        cursors.add(after);
      } while (after);
      setResult({ nodeId, sni: trimmedSni, items: candidates, verified: true });
    } catch (error) {
      if (!abort.signal.aborted) {
        setResult((previous) => previous && { ...previous, verified: false });
        toast({
          id: `cert-selector-${nodeId}`,
          type: 'error',
          title: '未能读取可用证书',
          description: error instanceof Error ? error.message : '请刷新候选证书后重试。',
        });
      }
    } finally {
      if (!abort.signal.aborted) setLoading(false);
    }
  }, [enabled, nodeId, trimmedSni, toast]);

  useEffect(() => {
    void loadCandidates();
    return () => abortRef.current?.abort();
  }, [loadCandidates]);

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

  const items =
    enabled && result?.nodeId === nodeId && result.sni === trimmedSni ? result.items : null;
  const verified = Boolean(items && !loading && result?.verified);
  const selected = verified && items?.some((item) => item.id === certificateId) === true;
  return { items, loading, verified, selected, loadCandidates };
}

export default function CertificateSelector({
  candidates,
  serverName,
  certificateCapable,
  source,
  certificateId,
  disabled = false,
  error,
  onChange,
}: {
  candidates: ReturnType<typeof useCertificateCandidates>;
  serverName: string;
  certificateCapable: boolean;
  source: 'local' | 'panel';
  certificateId: string;
  disabled?: boolean;
  error?: string;
  onChange: (next: { certificate_source: 'local' | 'panel'; certificate_id: string }) => void;
}) {
  const fieldId = useId();
  const hintId = `${fieldId}-description`;
  const errorId = `${fieldId}-error`;
  const { items, loading, verified, loadCandidates } = candidates;
  const trimmedSni = serverName.trim();
  const effectiveSource = certificateCapable ? source : 'local';
  if (!certificateCapable) {
    return (
      <Input
        name="certificate_id"
        label="节点证书标识"
        error={error}
        description="当前节点 Agent 尚未支持面板证书，继续填写节点本地证书目录名（例如 edge），升级后可切换为面板证书。"
        className="font-mono"
        value={source === 'panel' ? '' : certificateId}
        maxLength={64}
        disabled={disabled}
        onChange={(event) =>
          onChange({ certificate_source: 'local', certificate_id: event.target.value })
        }
      />
    );
  }

  const options = (items ?? []).map((cert) => ({
    value: cert.id,
    label: `${cert.name}（v${cert.target_version}，${certificateSourceLabel(cert.source)}，到期 ${formatCalendarDate(cert.not_after)}）`,
  }));
  const selectedExists = options.some((item) => item.value === certificateId);
  const selectOptions =
    effectiveSource === 'panel' && certificateId && !selectedExists && items !== null
      ? [
          ...options,
          {
            value: certificateId,
            label: `${certificateId}（当前不再匹配 SNI 或未授权此节点）`,
            disabled: true,
          },
        ]
      : options;

  return (
    <div className="min-w-0 space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <fieldset disabled={disabled} className="min-w-0">
          <SegmentedControl
            label="选择证书来源"
            value={effectiveSource}
            onValueChange={(next) => {
              const nextSource = next as 'local' | 'panel';
              onChange({
                certificate_source: nextSource,
                certificate_id: nextSource === effectiveSource ? certificateId : '',
              });
            }}
            options={[
              { value: 'panel', label: '面板证书' },
              { value: 'local', label: '节点本地证书' },
            ]}
          />
        </fieldset>
        <Link
          target="_blank"
          rel="noopener"
          aria-label="管理证书（在新标签页打开）"
          to="/proxy/certificates"
          className="inline-flex items-center gap-1 text-(length:--text-xs) text-accent hover:underline"
        >
          管理证书
          <ExternalLink size={12} strokeWidth={1.75} aria-hidden="true" />
        </Link>
      </div>

      {effectiveSource === 'local' ? (
        <Input
          name="certificate_id"
          label="节点证书标识"
          error={error}
          description="填写节点本地证书目录名（例如 edge）。"
          className="font-mono"
          value={certificateId}
          maxLength={64}
          disabled={disabled}
          onChange={(event) =>
            onChange({ certificate_source: 'local', certificate_id: event.target.value })
          }
        />
      ) : (
        <div className="min-w-0 space-y-2">
          <div className="flex items-end gap-2">
            <div className="min-w-0 flex-1">
              <Select
                name="certificate_id"
                label="选择面板证书"
                id={fieldId}
                aria-invalid={error ? true : undefined}
                aria-describedby={error ? `${hintId} ${errorId}` : hintId}
                placeholder={
                  !trimmedSni
                    ? '请先确定服务 SNI'
                    : loading
                      ? '正在读取可用证书...'
                      : items === null
                        ? '可用证书尚未读取'
                        : options.length === 0
                          ? '暂无匹配证书'
                          : '请选择覆盖当前 SNI 的证书'
                }
                value={certificateId}
                options={selectOptions}
                disabled={disabled || !verified || !items?.length}
                onValueChange={(next) =>
                  onChange({ certificate_source: 'panel', certificate_id: next })
                }
              />
            </div>
            <Button
              type="button"
              variant="secondary"
              loading={loading}
              disabled={disabled || loading || !trimmedSni}
              onClick={() => void loadCandidates()}
            >
              <RefreshCw size={14} strokeWidth={1.75} aria-hidden="true" />
              刷新
            </Button>
          </div>
          {error && (
            <p
              id={errorId}
              role="alert"
              tabIndex={-1}
              className="text-(length:--text-xs) text-danger"
            >
              {error}
            </p>
          )}
          <p id={hintId} className="text-(length:--text-xs) text-text-secondary">
            {!trimmedSni
              ? '填写或选择含 SNI 的协议配置后，将仅列出覆盖该 SNI 且授权到此节点的证书。'
              : items !== null && options.length === 0
                ? `当前没有同时覆盖 ${trimmedSni} 且授权给此节点的有效证书，请先在证书管理上传并授权。`
                : `仅列出覆盖 ${trimmedSni} 且已获准分发至此节点的证书，续期时无需修改预设或服务。`}
          </p>
        </div>
      )}
    </div>
  );
}

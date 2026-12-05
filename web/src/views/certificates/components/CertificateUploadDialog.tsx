import { ArrowLeft, FileUp, Upload } from 'lucide-react';
import { type ChangeEvent, useEffect, useId, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  type CertificateDetail,
  type CertificateSummary,
  type CertificateVersionPreview,
  createCertificate,
  expectedActionLabel,
  formatCalendarDate,
  getCertificate,
  previewCertificateVersion,
  shortFingerprint,
  uploadCertificateVersion,
} from '@/api/certificates';
import { ApiError } from '@/api/client';
import { type NodeListItem, nodeState } from '@/api/nodes';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { Textarea } from '@/components/arc/textarea/textarea';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { formatBytes } from '@/utils/byte-units';

const MAX_FULLCHAIN_BYTES = 64 * 1024;
const MAX_PRIVKEY_BYTES = 16 * 1024;

export default function CertificateUploadDialog({
  open,
  mode,
  target,
  session,
  nodes,
  onClose,
  onSaved,
  returnFocus,
}: {
  open: boolean;
  mode: 'create' | 'version';
  target: CertificateSummary | null;
  session: Session;
  nodes: NodeListItem[] | null;
  onClose: () => void;
  onSaved: (detail: CertificateDetail) => void;
  returnFocus: () => void;
}) {
  const formId = useId();
  const fullchainInputRef = useRef<HTMLInputElement>(null);
  const privkeyInputRef = useRef<HTMLInputElement>(null);
  const { toast } = useToastStack();

  const [name, setName] = useState('');
  const [fullchain, setFullchain] = useState('');
  const [privkey, setPrivkey] = useState('');
  const [selectedNodes, setSelectedNodes] = useState<string[]>([]);
  const [preview, setPreview] = useState<CertificateVersionPreview | null>(null);
  const [busy, setBusy] = useState(false);
  const fileReads = useRef({ fullchain: 0, privkey: 0 });
  const [reading, setReading] = useState({ fullchain: false, privkey: false });
  const readingFiles = reading.fullchain || reading.privkey;

  useEffect(() => {
    setName(open && mode === 'version' && target ? target.name : '');
    fileReads.current.fullchain++;
    fileReads.current.privkey++;
    setReading({ fullchain: false, privkey: false });
    setFullchain('');
    setPrivkey('');
    setSelectedNodes([]);
    setPreview(null);
    setBusy(false);
  }, [open, mode, target]);

  async function readPemFile(event: ChangeEvent<HTMLInputElement>, kind: 'fullchain' | 'privkey') {
    const file = event.target.files?.[0];
    event.target.value = '';
    if (!file) return;
    const request = ++fileReads.current[kind];
    const setPEM = kind === 'fullchain' ? setFullchain : setPrivkey;
    const limit = kind === 'fullchain' ? MAX_FULLCHAIN_BYTES : MAX_PRIVKEY_BYTES;
    if (file.size > limit) {
      setReading((previous) => ({ ...previous, [kind]: false }));
      toast({
        id: `cert-file-size-${kind}`,
        type: 'error',
        title: `${kind === 'fullchain' ? '证书链' : '私钥'}文件超过大小限制`,
        description: `请上传不超过 ${formatBytes(limit)} 的常规 PEM 文件。`,
      });
      return;
    }
    setReading((previous) => ({ ...previous, [kind]: true }));
    try {
      const content = await file.text();
      if (fileReads.current[kind] === request) setPEM(content.trim());
    } catch {
      if (fileReads.current[kind] !== request) return;
      toast({
        id: `cert-file-read-${kind}`,
        type: 'error',
        title: '无法读取所选文件',
        description: '请检查文件权限后重试，或直接粘贴 PEM 内容。',
      });
    } finally {
      if (fileReads.current[kind] === request)
        setReading((previous) => ({ ...previous, [kind]: false }));
    }
  }

  function validateInputs(): boolean {
    if (mode === 'create' && !name.trim()) {
      toast({
        id: 'cert-upload-validation',
        type: 'error',
        title: '请填写证书名称',
        description: '名称须为 1 至 128 个字符且不能与现有证书重复。',
      });
      return false;
    }
    const chainBytes = new TextEncoder().encode(fullchain.trim()).length;
    const keyBytes = new TextEncoder().encode(privkey.trim()).length;
    if (!fullchain.trim() || !privkey.trim()) {
      toast({
        id: 'cert-upload-validation',
        type: 'error',
        title: '请提供证书链与私钥',
        description: '必须同时提供 fullchain.pem 与 privkey.pem 内容。',
      });
      return false;
    }
    if (chainBytes > MAX_FULLCHAIN_BYTES || keyBytes > MAX_PRIVKEY_BYTES) {
      toast({
        id: 'cert-upload-validation',
        type: 'error',
        title: 'PEM 内容超过大小限制',
        description: 'fullchain.pem 上限 64 KB，privkey.pem 上限 16 KB。',
      });
      return false;
    }
    return true;
  }

  async function handleSubmitForm() {
    if (busy || readingFiles || !validateInputs()) return;
    setBusy(true);
    try {
      if (mode === 'create') {
        const created = await createCertificate(
          {
            name: name.trim(),
            fullchain_pem: fullchain.trim(),
            privkey_pem: privkey.trim(),
            ...(selectedNodes.length ? { node_ids: selectedNodes } : {}),
          },
          session,
        );
        toast({
          id: 'cert-created',
          type: 'success',
          title: `已创建证书 ${created.certificate.name}`,
          description: `版本号 v${created.certificate.latest_version}，私钥已加密保存。`,
        });
        onSaved(created);
        onClose();
        return;
      }

      if (!target) return;
      const { certificate } = await getCertificate(target.id);
      const result = await previewCertificateVersion(
        target.id,
        {
          base_version: certificate.latest_version,
          fullchain_pem: fullchain.trim(),
          privkey_pem: privkey.trim(),
        },
        session,
      );
      setPreview(result);
    } catch (error) {
      toast({
        id: 'cert-upload-error',
        type: 'error',
        title: mode === 'create' ? '创建证书失败' : '新版本校验失败',
        description:
          error instanceof Error
            ? error.message
            : '请核对证书链、私钥配对、有效期与 SNI 覆盖范围。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function handleCommitVersion(deploy: boolean) {
    if (busy || !target || !preview) return;
    setBusy(true);
    try {
      const updated = await uploadCertificateVersion(
        target.id,
        {
          base_version: preview.base_version,
          confirmation: preview.confirmation,
          fullchain_pem: fullchain.trim(),
          privkey_pem: privkey.trim(),
          deploy,
        },
        session,
      );
      toast({
        id: 'cert-version-saved',
        type: 'success',
        title: deploy
          ? `已设置目标版本 ${updated.certificate.name} v${updated.certificate.latest_version}`
          : `已保存新版本 ${updated.certificate.name} v${updated.certificate.latest_version}`,
        description: deploy
          ? preview.impact.node_count
            ? '可在证书详情查看节点部署进度。'
            : '当前没有服务引用此证书。'
          : '新版本已加密入库。',
      });
      onSaved(updated);
      onClose();
    } catch (error) {
      if (error instanceof ApiError && error.code === 'certificate_version_stale') setPreview(null);
      toast({
        id: 'cert-version-error',
        type: 'error',
        title: deploy ? '部署更新失败' : '保存新版本失败',
        description: error instanceof Error ? error.message : '请重新预览影响范围后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  const capableNodes = (nodes ?? []).filter((node) => node.certificate_capable === true);
  const title =
    mode === 'create' ? '上传证书' : target ? `上传新版本：${target.name}` : '上传证书新版本';
  const description =
    mode === 'create'
      ? '上传 fullchain.pem 与 privkey.pem，私钥在控制平面加密保存且不会再次回显。'
      : preview
        ? preview.unchanged
          ? `与当前 v${preview.base_version} 内容一致，无需保存。`
          : `当前版本 v${preview.base_version}，确认后将写入 v${preview.next_version}。`
        : target
          ? `当前最新版本 v${target.latest_version}，提交前将检查对全部引用服务 SNI 的覆盖范围。`
          : undefined;

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next && !busy) onClose();
      }}
    >
      <DialogContent
        title={title}
        description={description}
        className="[--dialog-width:640px]"
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          returnFocus();
        }}
        footer={
          preview ? (
            <div className="flex w-full flex-wrap items-center justify-between gap-2">
              <Button
                type="button"
                variant="secondary"
                disabled={busy}
                onClick={() => setPreview(null)}
              >
                <ArrowLeft size={16} strokeWidth={1.75} aria-hidden="true" />
                返回修改
              </Button>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  type="button"
                  variant="secondary"
                  loading={busy}
                  disabled={busy || preview.unchanged}
                  onClick={() => void handleCommitVersion(false)}
                >
                  仅保存新版本
                </Button>
                <Button
                  type="button"
                  variant="primary"
                  loading={busy}
                  disabled={
                    busy ||
                    preview.unchanged ||
                    (preview.impact.node_count > 0 && !preview.node_deployment_available)
                  }
                  onClick={() => void handleCommitVersion(true)}
                >
                  <Upload size={16} strokeWidth={1.75} aria-hidden="true" />
                  {preview.impact.node_count ? '部署更新' : '保存并设为目标版本'}
                </Button>
              </div>
            </div>
          ) : (
            <div className="flex flex-wrap items-center justify-end gap-2">
              <Button type="button" variant="secondary" disabled={busy} onClick={onClose}>
                取消
              </Button>
              <Button
                type="submit"
                form={formId}
                loading={busy}
                disabled={
                  busy ||
                  readingFiles ||
                  (mode === 'create' && !name.trim()) ||
                  !fullchain.trim() ||
                  !privkey.trim()
                }
              >
                <Upload size={16} strokeWidth={1.75} aria-hidden="true" />
                {mode === 'create' ? '创建证书' : '校验并查看影响范围'}
              </Button>
            </div>
          )
        }
      >
        {preview ? (
          <div className="space-y-4">
            <section className="space-y-2.5 rounded-(--radius-control) border-[1px] border-border bg-background p-3.5 text-(length:--text-xs)">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="font-medium text-foreground">新版本解析结果</span>
                <Badge size="sm" tone={preview.unchanged ? 'warning' : 'success'}>
                  {preview.unchanged ? '内容与当前版本一致' : `v${preview.next_version} 校验通过`}
                </Badge>
              </div>
              <dl className="grid grid-cols-1 gap-x-4 gap-y-2 sm:grid-cols-2">
                <div className="min-w-0">
                  <dt className="text-text-secondary">覆盖域名</dt>
                  <dd className="mt-0.5 wrap-anywhere font-mono text-foreground">
                    {preview.parsed.domains.join('，') || '无 SAN'}
                  </dd>
                </div>
                <div className="min-w-0">
                  <dt className="text-text-secondary">叶子证书指纹</dt>
                  <dd className="mt-0.5 font-mono tabular-nums text-foreground">
                    {shortFingerprint(preview.parsed.leaf_sha256)}
                  </dd>
                </div>
                <div className="min-w-0">
                  <dt className="text-text-secondary">签发者</dt>
                  <dd className="mt-0.5 wrap-anywhere text-foreground">{preview.parsed.issuer}</dd>
                </div>
                <div className="min-w-0">
                  <dt className="text-text-secondary">有效期</dt>
                  <dd className="mt-0.5 font-mono tabular-nums text-foreground">
                    {formatCalendarDate(preview.parsed.not_before)} 至{' '}
                    {formatCalendarDate(preview.parsed.not_after)}
                  </dd>
                </div>
              </dl>
            </section>

            <section aria-label="影响范围" className="space-y-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <h3 className="text-(length:--text-sm) font-medium text-foreground">
                  影响范围（{preview.impact.node_count} 台节点，{preview.impact.service_count}{' '}
                  个已发布服务）
                </h3>
                <div className="flex flex-wrap gap-1.5 text-(length:--text-xs) tabular-nums">
                  {preview.impact.online_running_engines > 0 && (
                    <Badge size="sm" tone="info">
                      运行中引擎 {preview.impact.online_running_engines}
                    </Badge>
                  )}
                  {preview.impact.stopped_engines > 0 && (
                    <Badge size="sm" tone="neutral">
                      已停止引擎 {preview.impact.stopped_engines}
                    </Badge>
                  )}
                  {preview.impact.offline_nodes > 0 && (
                    <Badge size="sm" tone="warning">
                      离线节点 {preview.impact.offline_nodes}
                    </Badge>
                  )}
                </div>
              </div>

              {preview.impact.items.length === 0 ? (
                <p className="rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/50 px-3.5 py-3 text-(length:--text-xs) text-text-secondary">
                  当前没有已发布服务引用此证书，新版本将加密保存至证书库。
                </p>
              ) : (
                <div className="max-h-60 overflow-y-auto rounded-(--radius-control) border-[1px] border-border bg-background">
                  <div className="divide-y-[1px] divide-border-subtle">
                    {preview.impact.items.map((item) => (
                      <div
                        key={`${item.node_id}-${item.engine_id}-${item.service_id}`}
                        className="space-y-1 px-3.5 py-2.5 text-(length:--text-xs)"
                      >
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <div className="flex flex-wrap items-center gap-1.5 font-medium text-foreground">
                            <span>{item.node_name}</span>
                            <Badge size="sm" tone="neutral">
                              {item.engine_name}
                            </Badge>
                            {item.has_unpublished_draft && (
                              <Badge size="sm" tone="warning">
                                忽略未发布草稿
                              </Badge>
                            )}
                          </div>
                          <span className="font-mono text-text-secondary">{item.server_name}</span>
                        </div>
                        <p className="text-text-secondary">
                          {item.service_name}（{item.protocol}）：
                          {expectedActionLabel(item.expected_action)}
                        </p>
                      </div>
                    ))}
                  </div>
                </div>
              )}
            </section>
          </div>
        ) : (
          <form
            id={formId}
            className="space-y-4"
            noValidate
            onSubmit={(event) => {
              event.preventDefault();
              void handleSubmitForm();
            }}
          >
            {mode === 'create' && (
              <Input
                label="证书名称"
                placeholder="例如 edge-wildcard"
                maxLength={128}
                value={name}
                disabled={busy}
                onChange={(event) => setName(event.target.value)}
              />
            )}

            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-(length:--text-xs) text-text-secondary">
                  证书链须将叶子证书放在最前，后接中间证书（上限 64 KB）
                </span>
                <input
                  ref={fullchainInputRef}
                  disabled={busy}
                  type="file"
                  accept=".pem,.crt,.cer,text/plain"
                  hidden
                  aria-label="选择 fullchain.pem 文件"
                  onChange={(event) => void readPemFile(event, 'fullchain')}
                />
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => fullchainInputRef.current?.click()}
                >
                  <FileUp size={14} strokeWidth={1.75} aria-hidden="true" />
                  读取 fullchain.pem
                </Button>
              </div>
              <Textarea
                label="证书链（fullchain.pem）"
                rows={4}
                className="font-mono text-(length:--text-xs)"
                placeholder="-----BEGIN CERTIFICATE-----"
                value={fullchain}
                disabled={busy || reading.fullchain}
                onChange={(event) => setFullchain(event.target.value)}
              />
            </div>

            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-(length:--text-xs) text-text-secondary">
                  提交后以 AES-256-GCM 加密保存，不写入普通日志或审计（上限 16 KB）
                </span>
                <input
                  ref={privkeyInputRef}
                  disabled={busy}
                  type="file"
                  accept=".pem,.key,text/plain"
                  hidden
                  aria-label="选择 privkey.pem 文件"
                  onChange={(event) => void readPemFile(event, 'privkey')}
                />
                <Button
                  type="button"
                  size="sm"
                  variant="secondary"
                  disabled={busy}
                  onClick={() => privkeyInputRef.current?.click()}
                >
                  <FileUp size={14} strokeWidth={1.75} aria-hidden="true" />
                  读取 privkey.pem
                </Button>
              </div>
              <Textarea
                label="私钥（privkey.pem）"
                rows={4}
                className="font-mono text-(length:--text-xs)"
                placeholder="-----BEGIN PRIVATE KEY-----"
                autoComplete="off"
                spellCheck={false}
                value={privkey}
                disabled={busy || reading.privkey}
                onChange={(event) => setPrivkey(event.target.value)}
              />
            </div>

            {mode === 'create' && !nodes && (
              <p className="text-(length:--text-xs) text-text-secondary">
                尚未读取可授权节点。可先创建证书，稍后在详情中授权。
              </p>
            )}
            {mode === 'create' && capableNodes.length > 0 && (
              <fieldset className="space-y-2 border-t border-border-subtle pt-3">
                <legend className="text-(length:--text-sm) font-medium text-foreground">
                  授权可分发节点（可选）
                </legend>
                <div className="grid max-h-40 grid-cols-1 gap-2 overflow-y-auto sm:grid-cols-2">
                  {capableNodes.map((node) => {
                    const checked = selectedNodes.includes(node.id);
                    return (
                      <div
                        key={node.id}
                        className="flex items-center justify-between gap-2 rounded-(--radius-control) border-[1px] border-border-subtle bg-background px-3 py-2"
                      >
                        <Checkbox
                          label={node.name}
                          checked={checked}
                          disabled={busy}
                          onCheckedChange={(next) => {
                            setSelectedNodes((previous) =>
                              next === true
                                ? [...previous, node.id]
                                : previous.filter((item) => item !== node.id),
                            );
                          }}
                        />
                        <Badge size="sm" tone={node.state === 'online' ? 'success' : 'neutral'}>
                          {nodeState(node.state)}
                        </Badge>
                      </div>
                    );
                  })}
                </div>
              </fieldset>
            )}
          </form>
        )}
      </DialogContent>
    </Dialog>
  );
}

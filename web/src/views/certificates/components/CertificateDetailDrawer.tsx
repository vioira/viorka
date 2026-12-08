import { RefreshCw, RotateCcw, Send, Trash2, Upload } from 'lucide-react';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  type CertificateDetail,
  type CertificateSummary,
  certificateDeployFeedback,
  certificateExpiry,
  certificateSourceLabel,
  deleteCertificate,
  deployCertificate,
  deploymentStateMeta,
  formatCalendarDate,
  formatShortDate,
  getCertificate,
  reconcileCertificateNode,
  revokeCertificateVersion,
  setCertificateGrants,
  shortFingerprint,
} from '@/api/certificates';
import { type NodeListItem, nodeState } from '@/api/nodes';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent, useDrawerItem } from '@/components/arc/drawer/drawer';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import { useServerEvent } from '@/hooks/realtime';

export default function CertificateDetailDrawer({
  certificateId,
  savedDetail,
  session,
  canManage,
  nodes,
  onClose,
  onUploadVersion,
  onChanged,
  returnFocus,
}: {
  certificateId: string | null;
  savedDetail: CertificateDetail | null;
  session: Session;
  canManage: boolean;
  nodes: NodeListItem[] | null;
  onClose: () => void;
  onUploadVersion: (cert: CertificateSummary) => void;
  onChanged: () => void;
  returnFocus: () => void;
}) {
  const { toast } = useToastStack();
  const [detail, setDetail] = useState<CertificateDetail | null>(null);
  const [loading, setLoading] = useState(false);
  const [grantEdits, setGrantEdits] = useState<Record<string, boolean>>({});
  const [savingGrants, setSavingGrants] = useState(false);
  const [deploying, setDeploying] = useState(false);
  const [reconcilingNode, setReconcilingNode] = useState<string | null>(null);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [revokeVersion, setRevokeVersion] = useState<number | null>(null);
  const revokeTrigger = useRef<HTMLButtonElement | null>(null);
  const versionsHeading = useRef<HTMLHeadingElement | null>(null);
  const [revoking, setRevoking] = useState(false);
  const [confirmDeploy, setConfirmDeploy] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const controllerRef = useRef<AbortController | null>(null);

  const loadDetail = useCallback(
    async (id: string) => {
      controllerRef.current?.abort();
      const abort = new AbortController();
      controllerRef.current = abort;
      setLoading(true);
      try {
        const result = await getCertificate(id, abort.signal);
        if (abort.signal.aborted) return;
        setDetail(result);
      } catch (error) {
        if (!abort.signal.aborted) {
          toast({
            id: `cert-detail-${id}`,
            type: 'error',
            title: '未能读取证书详情',
            description: error instanceof Error ? error.message : '请刷新重试。',
          });
        }
      } finally {
        if (!abort.signal.aborted) setLoading(false);
      }
    },
    [toast],
  );

  useServerEvent(
    (event) => {
      if (!certificateId || deleting || savingGrants) return;
      if (event.type === 'change' && event.change.kind === 'node') {
        const node = event.change.node;
        const granted = detail?.granted_nodes.find((grant) => grant.node_id === node?.id);
        if (
          node &&
          granted &&
          (node.state !== granted.node_state ||
            node.name !== granted.node_name ||
            (node.certificate_capable === true) !== granted.certificate_capable)
        )
          void loadDetail(certificateId);
        return;
      }
      if (
        event.type === 'ready' ||
        (event.type === 'change' &&
          (event.change.kind === 'nodes' ||
            event.change.kind === 'certificate.scan.completed' ||
            (event.change.kind === 'certificate.updated' &&
              (!event.change.certificate_id || event.change.certificate_id === certificateId))))
      ) {
        void loadDetail(certificateId);
      }
    },
    certificateId
      ? [
          { kind: 'certificate.updated', all: true },
          { kind: 'certificate.scan.completed', all: true },
          { kind: 'nodes', all: true },
          { kind: 'node', all: true },
        ]
      : [],
  );

  useEffect(() => {
    setGrantEdits({});
    setRevokeVersion(null);
    if (!certificateId) {
      controllerRef.current?.abort();
      setConfirmDelete(false);
      setConfirmDeploy(false);
      return;
    }
    setDetail((previous) => (previous?.certificate.id === certificateId ? previous : null));
    void loadDetail(certificateId);
    return () => controllerRef.current?.abort();
  }, [certificateId, loadDetail]);

  useEffect(() => {
    if (savedDetail) setDetail(savedDetail);
  }, [savedDetail]);

  const closing = useDrawerItem(detail);
  const active = certificateId
    ? detail?.certificate.id === certificateId
      ? detail
      : null
    : closing;
  const cert = active?.certificate;

  const savedGrants = useMemo(
    () => new Set(active?.granted_nodes.map((node) => node.node_id)),
    [active],
  );
  const grantsDirty = Object.entries(grantEdits).some(
    ([id, selected]) => selected !== savedGrants.has(id),
  );
  const grantSelection = [...new Set([...savedGrants, ...Object.keys(grantEdits)])].filter(
    (id) => grantEdits[id] ?? savedGrants.has(id),
  );

  const mergedNodes = useMemo(() => {
    const map = new Map<
      string,
      {
        id: string;
        name: string;
        state: string;
        certificateCapable: boolean;
        referencedServices: number;
      }
    >();
    for (const node of nodes ?? []) {
      map.set(node.id, {
        id: node.id,
        name: node.name,
        state: node.state,
        certificateCapable: node.certificate_capable === true,
        referencedServices: 0,
      });
    }
    for (const granted of active?.granted_nodes ?? []) {
      const existing = map.get(granted.node_id);
      map.set(granted.node_id, {
        id: granted.node_id,
        name: granted.node_name || existing?.name || granted.node_id,
        state: granted.node_state || existing?.state || 'offline',
        certificateCapable: granted.certificate_capable,
        referencedServices: granted.referenced_services,
      });
    }
    return [...map.values()];
  }, [nodes, active]);

  async function handleSaveGrants() {
    if (!cert || !canManage || savingGrants) return;
    setSavingGrants(true);
    try {
      const updated = await setCertificateGrants(cert.id, grantSelection, session);
      setDetail(updated);
      setGrantEdits({});
      onChanged();
      toast({
        id: `cert-grants-${cert.id}`,
        type: 'success',
        title: '已保存节点分发授权',
        description: `当前授权 ${updated.granted_nodes.length} 台节点。`,
      });
    } catch (error) {
      toast({
        id: `cert-grants-err-${cert.id}`,
        type: 'error',
        title: '更新节点授权失败',
        description: error instanceof Error ? error.message : '请检查节点是否仍有引用服务。',
      });
    } finally {
      setSavingGrants(false);
    }
  }

  async function handleRevoke() {
    if (!cert || !canManage || revokeVersion === null || revoking) return;
    setRevoking(true);
    try {
      setDetail(await revokeCertificateVersion(cert.id, revokeVersion, session));
      setRevokeVersion(null);
      onChanged();
      toast({
        id: `cert-revoked-${cert.id}`,
        type: 'success',
        title: `已吊销证书版本 v${revokeVersion}`,
      });
    } catch (error) {
      toast({
        id: `cert-revoke-error-${cert.id}`,
        type: 'error',
        title: '未能吊销证书版本',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setRevoking(false);
    }
  }

  async function handleDeployAll() {
    if (!cert || !canManage || deploying) return;
    setDeploying(true);
    try {
      const result = await deployCertificate(cert.id, { version: cert.latest_version }, session);
      setConfirmDeploy(false);
      toast({
        id: `cert-deploy-${cert.id}`,
        type: 'success',
        title: `已设置目标版本 v${result.target_version}`,
        description: certificateDeployFeedback(result),
      });
      await loadDetail(cert.id);
      onChanged();
    } catch (error) {
      toast({
        id: `cert-deploy-err-${cert.id}`,
        type: 'error',
        title: '发起部署更新失败',
        description: error instanceof Error ? error.message : '请稍后重试。',
      });
    } finally {
      setDeploying(false);
    }
  }

  async function handleReconcileNode(nodeId: string, nodeName: string) {
    if (!cert || !canManage || reconcilingNode) return;
    setReconcilingNode(nodeId);
    try {
      const result = await reconcileCertificateNode(cert.id, nodeId, session);
      toast({
        id: `cert-reconcile-${cert.id}-${nodeId}`,
        type: 'info',
        title: `已提交 ${nodeName} 核对任务`,
        description:
          result.operation === 'certificate.inspect'
            ? '先查询节点当前证书版本与指纹，再决定是否重试。'
            : '已重新排入证书同步任务。',
      });
      await loadDetail(cert.id);
      onChanged();
    } catch (error) {
      toast({
        id: `cert-reconcile-err-${cert.id}-${nodeId}`,
        type: 'error',
        title: `提交 ${nodeName} 核对失败`,
        description: error instanceof Error ? error.message : '请确认该节点没有正在执行的任务。',
      });
    } finally {
      setReconcilingNode(null);
    }
  }

  async function handleDelete() {
    if (!cert || !canManage || deleting) return;
    setDeleting(true);
    try {
      await deleteCertificate(cert.id, session);
      toast({
        id: `cert-deleted-${cert.id}`,
        type: 'success',
        title: `已删除证书 ${cert.name}`,
      });
      setConfirmDelete(false);
      onClose();
      onChanged();
    } catch (error) {
      toast({
        id: `cert-delete-err-${cert.id}`,
        type: 'error',
        title: '删除证书失败',
        description: error instanceof Error ? error.message : '请先解除全部引用服务后重试。',
      });
    } finally {
      setDeleting(false);
    }
  }

  const canDeploy = Boolean(
    canManage &&
      cert &&
      !cert.latest_revoked &&
      (cert.referenced_service_count > 0 || cert.target_version < cert.latest_version),
  );

  return (
    <>
      <Drawer
        open={certificateId !== null}
        onOpenChange={(open) => {
          if (!open && revokeVersion === null && !confirmDeploy && !confirmDelete) onClose();
        }}
      >
        <DrawerContent
          title={cert?.name ?? '证书详情'}
          description={
            cert
              ? `${certificateSourceLabel(cert.source)}${cert.source_dir_key ? ` (${cert.source_dir_key}/)` : ''}，最新 v${cert.latest_version}`
              : undefined
          }
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            returnFocus();
          }}
          footer={
            <div className="flex w-full flex-wrap items-center justify-between gap-2">
              <div>
                {canManage && cert && (
                  <Button
                    type="button"
                    variant="danger"
                    size="sm"
                    disabled={cert.referenced_service_count > 0 || deleting}
                    onClick={() => setConfirmDelete(true)}
                  >
                    <Trash2 size={14} strokeWidth={1.75} aria-hidden="true" />
                    删除证书
                  </Button>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button type="button" variant="secondary" onClick={onClose}>
                  关闭
                </Button>
                {canDeploy && (
                  <Button
                    type="button"
                    variant="secondary"
                    loading={deploying}
                    disabled={
                      deploying ||
                      ((cert?.referenced_service_count ?? 0) > 0 &&
                        !active?.node_deployment_available)
                    }
                    onClick={() =>
                      cert?.referenced_service_count
                        ? setConfirmDeploy(true)
                        : void handleDeployAll()
                    }
                  >
                    <Send size={15} strokeWidth={1.75} aria-hidden="true" />
                    {cert?.referenced_service_count ? '部署更新' : '设为目标版本'}
                  </Button>
                )}
                {canManage && cert?.source === 'manual' && (
                  <Button type="button" onClick={() => onUploadVersion(cert)}>
                    <Upload size={15} strokeWidth={1.75} aria-hidden="true" />
                    上传新版本
                  </Button>
                )}
              </div>
            </div>
          }
        >
          {!active ? (
            loading ? (
              <div className="space-y-3 py-4 text-(length:--text-xs) text-text-secondary">
                正在读取证书详情与部署状态...
              </div>
            ) : (
              <EmptyStates
                headingLevel={3}
                compact
                variant="unknown"
                title="证书详情尚未读取"
                action={
                  certificateId ? (
                    <Button variant="secondary" onClick={() => void loadDetail(certificateId)}>
                      <RefreshCw size={15} strokeWidth={1.75} aria-hidden="true" />
                      重新读取
                    </Button>
                  ) : undefined
                }
              />
            )
          ) : (
            <div className="space-y-6">
              {/* Metadata */}
              <section aria-label="证书元数据" className="space-y-2.5">
                <div className="flex items-center justify-between gap-2">
                  <h3 className="text-(length:--text-xs) font-medium text-text-secondary">
                    证书元数据
                  </h3>
                  <Button
                    type="button"
                    size="sm"
                    variant="ghost"
                    loading={loading}
                    disabled={loading}
                    onClick={() => void loadDetail(active.certificate.id)}
                  >
                    <RefreshCw size={14} strokeWidth={1.75} aria-hidden="true" />
                    刷新
                  </Button>
                </div>
                <dl className="divide-y-[1px] divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-background text-(length:--text-xs)">
                  <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
                    <dt className="shrink-0 text-text-secondary">证书 ID</dt>
                    <dd className="flex items-center gap-1.5 font-mono text-foreground">
                      <span className="wrap-anywhere">{active.certificate.id}</span>
                      <CopyButton value={active.certificate.id} label="复制证书 ID" />
                    </dd>
                  </div>
                  <div className="flex items-start justify-between gap-3 px-3.5 py-2.5">
                    <dt className="shrink-0 text-text-secondary">覆盖域名</dt>
                    <dd className="space-y-0.5 text-right font-mono text-foreground wrap-anywhere">
                      {active.certificate.domains.map((domain) => (
                        <div key={domain}>{domain}</div>
                      ))}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
                    <dt className="shrink-0 text-text-secondary">签发者</dt>
                    <dd className="text-right text-foreground wrap-anywhere">
                      {active.certificate.issuer}
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
                    <dt className="shrink-0 text-text-secondary">到期时间</dt>
                    <dd className="flex flex-wrap items-center justify-end gap-2 font-mono tabular-nums text-foreground">
                      <span>{formatCalendarDate(active.certificate.not_after)}</span>
                      <Badge size="sm" tone={certificateExpiry(active.certificate).tone}>
                        {certificateExpiry(active.certificate).label}
                      </Badge>
                    </dd>
                  </div>
                  <div className="flex items-center justify-between gap-3 px-3.5 py-2.5">
                    <dt className="shrink-0 text-text-secondary">最新版本指纹</dt>
                    <dd className="flex items-center gap-1.5 font-mono tabular-nums text-foreground">
                      <span>{shortFingerprint(active.certificate.latest_fingerprint)}</span>
                      <CopyButton
                        value={active.certificate.latest_fingerprint}
                        label="复制 SHA-256 指纹"
                      />
                    </dd>
                  </div>
                  {active.certificate.last_scan_error && (
                    <div className="flex items-start justify-between gap-3 px-3.5 py-2.5">
                      <dt className="shrink-0 text-danger">最近扫描异常</dt>
                      <dd className="text-right text-danger wrap-anywhere">
                        {active.certificate.last_scan_error}
                      </dd>
                    </div>
                  )}
                </dl>
              </section>

              {/* Deployments by node and service */}
              <section aria-label="节点与服务部署状态" className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h3 className="text-(length:--text-xs) font-medium text-text-secondary">
                    节点与服务部署进度（{active.deployments.length}）
                  </h3>
                  <span className="text-(length:--text-xs) text-text-secondary">
                    基于已发布配置切换，本地 QUIC 握手确认指纹后标记生效
                  </span>
                </div>

                {active.deployments.length === 0 ? (
                  <p className="rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/50 px-3.5 py-3 text-(length:--text-xs) text-text-secondary">
                    当前尚无已发布服务引用此证书，证书保留在证书库中。
                  </p>
                ) : (
                  <div className="space-y-2.5">
                    {active.deployments.map((dep) => {
                      const stateMeta = deploymentStateMeta(dep.state);
                      const canReconcile =
                        canManage &&
                        (dep.state === 'failed' ||
                          dep.state === 'unknown' ||
                          dep.state === 'restore_pending' ||
                          dep.state === 'active' ||
                          dep.state === 'stopped_ready');
                      return (
                        <article
                          key={`${dep.node_id}-${dep.engine_id}-${dep.service_id}`}
                          className="space-y-2 rounded-(--radius-control) border-[1px] border-border bg-background p-3.5 text-(length:--text-xs)"
                        >
                          <div className="flex flex-wrap items-start justify-between gap-2">
                            <div className="min-w-0 space-y-1">
                              <div className="flex flex-wrap items-center gap-1.5">
                                <span className="font-medium text-foreground">{dep.node_name}</span>
                                <Badge
                                  size="sm"
                                  tone={dep.node_state === 'online' ? 'success' : 'neutral'}
                                >
                                  {nodeState(dep.node_state)}
                                </Badge>
                                <Badge size="sm" tone="neutral">
                                  {dep.engine_name}
                                </Badge>
                                {dep.has_unpublished_draft && (
                                  <Badge size="sm" tone="warning">
                                    未发布草稿隔离
                                  </Badge>
                                )}
                              </div>
                              <p className="text-text-secondary wrap-anywhere">
                                {dep.service_name}（{dep.protocol} UDP :{dep.listen_port}，SNI{' '}
                                <span className="font-mono text-foreground">{dep.server_name}</span>
                                ）
                              </p>
                            </div>
                            <Badge size="sm" tone={stateMeta.tone}>
                              {stateMeta.label}
                            </Badge>
                          </div>

                          <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border-subtle pt-2 tabular-nums">
                            <div className="flex flex-wrap items-center gap-3 text-text-secondary">
                              <span>
                                当前版本：
                                <strong className="font-mono font-medium text-foreground">
                                  {dep.current_version > 0 ? `v${dep.current_version}` : '未生效'}
                                </strong>
                              </span>
                              <span>
                                待部署版本：
                                <strong className="font-mono font-medium text-foreground">
                                  {dep.pending_version > 0 ? `v${dep.pending_version}` : '无'}
                                </strong>
                              </span>
                              {dep.observed_fingerprint && (
                                <span className="font-mono">
                                  指纹 {shortFingerprint(dep.observed_fingerprint)}
                                </span>
                              )}
                            </div>

                            {canReconcile && (
                              <Button
                                type="button"
                                size="sm"
                                variant="secondary"
                                loading={reconcilingNode === dep.node_id}
                                disabled={
                                  Boolean(reconcilingNode) ||
                                  !active.node_deployment_available ||
                                  !dep.certificate_capable ||
                                  dep.node_state !== 'online' ||
                                  Boolean(dep.active_task_id)
                                }
                                onClick={() => void handleReconcileNode(dep.node_id, dep.node_name)}
                              >
                                <RotateCcw size={13} strokeWidth={1.75} aria-hidden="true" />
                                {dep.state === 'failed' ? '查证并重试' : '核对指纹'}
                              </Button>
                            )}
                          </div>

                          {dep.error_message && (
                            <p className="wrap-anywhere rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted/50 px-2.5 py-1.5 text-danger">
                              {dep.error_message}
                            </p>
                          )}
                        </article>
                      );
                    })}
                  </div>
                )}
              </section>

              {/* Node distribution grants */}
              <section aria-label="授权可分发节点" className="space-y-2.5">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <h3 className="text-(length:--text-xs) font-medium text-text-secondary">
                    授权可分发节点（已选 {grantSelection.length}）
                  </h3>
                  {canManage && grantsDirty && (
                    <Button
                      type="button"
                      size="sm"
                      loading={savingGrants}
                      disabled={savingGrants}
                      onClick={() => void handleSaveGrants()}
                    >
                      保存节点授权
                    </Button>
                  )}
                </div>

                {mergedNodes.length === 0 ? (
                  <p className="text-(length:--text-xs) text-text-secondary">
                    {canManage && !nodes ? '尚未读取可授权节点，请刷新列表。' : '暂无可用节点。'}
                  </p>
                ) : (
                  <div className="grid grid-cols-1 gap-2 sm:grid-cols-2">
                    {mergedNodes.map((node) => {
                      const checked = grantSelection.includes(node.id);
                      const lockedByRef = node.referencedServices > 0;
                      const unsupported = !node.certificateCapable;
                      const disabled =
                        !canManage ||
                        !nodes ||
                        savingGrants ||
                        lockedByRef ||
                        (unsupported && !savedGrants.has(node.id));
                      return (
                        <div
                          key={node.id}
                          className="space-y-1 rounded-(--radius-control) border-[1px] border-border bg-background px-3 py-2.5 text-(length:--text-xs)"
                        >
                          <div className="flex items-center justify-between gap-2">
                            <Checkbox
                              label={node.name}
                              checked={checked}
                              disabled={disabled}
                              onCheckedChange={(next) => {
                                setGrantEdits((previous) => ({
                                  ...previous,
                                  [node.id]: next === true,
                                }));
                              }}
                            />
                            <Badge size="sm" tone={node.state === 'online' ? 'success' : 'neutral'}>
                              {nodeState(node.state)}
                            </Badge>
                          </div>
                          {unsupported && (
                            <p className="text-warning">旧版 Agent，升级后才可分发面板证书</p>
                          )}
                          {lockedByRef && (
                            <p className="text-text-secondary">
                              已有 {node.referencedServices} 个引用服务，解除后才可收回授权
                            </p>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </section>

              {/* Version history */}
              <section aria-label="版本历史" className="space-y-2.5">
                <h3
                  tabIndex={-1}
                  ref={versionsHeading}
                  className="text-(length:--text-xs) font-medium text-text-secondary"
                >
                  版本历史（{active.versions.length}）
                </h3>
                <div className="divide-y-[1px] divide-border-subtle rounded-(--radius-control) border-[1px] border-border bg-background text-(length:--text-xs)">
                  {active.versions.map((ver) => (
                    <div
                      key={ver.version}
                      className="flex flex-wrap items-center justify-between gap-2 px-3.5 py-2.5 tabular-nums"
                    >
                      <div className="min-w-0 space-y-0.5">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <Badge
                            size="sm"
                            tone={
                              ver.version === active.certificate.latest_version ? 'info' : 'neutral'
                            }
                          >
                            v{ver.version}
                          </Badge>
                          {ver.revoked && (
                            <Badge size="sm" tone="danger">
                              已吊销
                            </Badge>
                          )}
                          <span className="font-mono text-foreground">
                            {shortFingerprint(ver.leaf_sha256)}
                          </span>
                        </div>
                        <p className="text-text-secondary">
                          {ver.source_note === 'manual_upload'
                            ? '管理员手动上传'
                            : ver.source_note === 'directory_scan'
                              ? '目录扫描导入'
                              : ver.source_note || '已入库'}
                          ，入库时间 {formatShortDate(ver.created_at)}
                        </p>
                      </div>
                      <div className="flex flex-wrap items-center gap-2">
                        <span className="font-mono text-text-secondary">
                          到期 {formatCalendarDate(ver.not_after)}
                        </span>
                        {canManage && !ver.revoked && (
                          <Button
                            variant="secondary"
                            size="sm"
                            onClick={(event) => {
                              revokeTrigger.current = event.currentTarget;
                              setRevokeVersion(ver.version);
                            }}
                            aria-label={`吊销证书版本 v${ver.version}`}
                          >
                            吊销版本
                          </Button>
                        )}
                      </div>
                    </div>
                  ))}
                </div>
              </section>
            </div>
          )}
        </DrawerContent>
      </Drawer>

      <Dialog
        open={revokeVersion !== null}
        onOpenChange={(open) => {
          if (!open && !revoking) setRevokeVersion(null);
        }}
      >
        <DialogContent
          title="吊销证书版本"
          onKeyDown={(event) => {
            // The confirmation can receive focus before Radix registers it above the drawer.
            if (event.key === 'Escape' && !revoking) {
              event.preventDefault();
              setRevokeVersion(null);
            }
          }}
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            const button = revokeTrigger.current;
            (button?.isConnected ? button : versionsHeading.current)?.focus();
          }}
          description={`吊销「${cert?.name ?? ''}」v${revokeVersion} 后，面板将永久禁止分发此版本。已运行的服务需要另行部署有效证书。`}
          footer={
            <>
              <Button
                type="button"
                variant="secondary"
                disabled={revoking}
                onClick={() => setRevokeVersion(null)}
              >
                取消
              </Button>
              <Button
                type="button"
                variant="danger"
                loading={revoking}
                onClick={() => void handleRevoke()}
              >
                确认吊销
              </Button>
            </>
          }
        />
      </Dialog>

      <Dialog
        open={confirmDeploy}
        onOpenChange={(open) => {
          if (!deploying) setConfirmDeploy(open);
        }}
      >
        <DialogContent
          title="部署证书更新"
          description={
            cert
              ? `将「${cert.name}」的目标版本设为 v${cert.latest_version}，影响 ${cert.referenced_service_count} 个已发布服务。运行中的引擎应用证书时可能短暂中断连接；已停止的引擎保持停止，离线节点重连后继续部署。`
              : undefined
          }
          footer={
            <>
              <Button
                type="button"
                variant="secondary"
                disabled={deploying}
                onClick={() => setConfirmDeploy(false)}
              >
                取消
              </Button>
              <Button
                type="button"
                disabled={deploying || !cert}
                loading={deploying}
                onClick={() => void handleDeployAll()}
              >
                确认部署
              </Button>
            </>
          }
        />
      </Dialog>

      <Dialog
        open={confirmDelete}
        onOpenChange={(open) => {
          if (!open && !deleting) setConfirmDelete(false);
        }}
      >
        <DialogContent
          title="删除证书"
          description={
            cert
              ? `确定删除证书「${cert.name}」及其全部加密历史版本吗？删除后无法恢复。`
              : '确定删除此证书吗？'
          }
          footer={
            <>
              <Button
                type="button"
                variant="secondary"
                disabled={deleting}
                onClick={() => setConfirmDelete(false)}
              >
                取消
              </Button>
              <Button
                type="button"
                variant="danger"
                loading={deleting}
                disabled={deleting}
                onClick={() => void handleDelete()}
              >
                确认删除
              </Button>
            </>
          }
        />
      </Dialog>
    </>
  );
}

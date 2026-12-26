import { ArrowUpRight, KeyRound, Link2, Plus, Waypoints } from 'lucide-react';
import { useEffect, useMemo, useRef, useState } from 'react';
import { Link, useLocation, useNavigate, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import {
  type Connection,
  type EngineDraft,
  type EngineRecord,
  type EngineService,
  engineAction,
  engineConnections,
  type NodeEngineCatalog,
  type OutboundIPMode,
  saveDraft,
  supportsOutboundIPMode,
} from '@/api/engines';
import type { EngineRecoveryState } from '@/api/nodes';
import { hasPublishedRelayLanding, landingRole, type RelaySummary } from '@/api/relays';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerContent, useDrawerItem } from '@/components/arc/drawer/drawer';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EngineConnectionsDialog from '@/components/engine-connections';
import { summarizeServiceRelays } from '@/components/proxy/relay-meta';
import RelayDiagnostics from '@/views/relay-routes/components/RelayDiagnostics';
import RelayDraftDrawer from '@/views/relay-routes/components/RelayDraftDrawer';
import RelayPublishDialog from '@/views/relay-routes/components/RelayPublishDialog';
import RelayRemovalDialog from '@/views/relay-routes/components/RelayRemovalDialog';
import ServiceRelays from '@/views/relay-routes/components/ServiceRelays';
import { useRelayDetail } from '@/views/relay-routes/components/use-relays';
import DraftLeaveGuard from './DraftLeaveGuard';
import { draftPortConflict } from './draft-port-conflict';
import EngineConfiguration from './EngineConfiguration';
import EngineOperation from './EngineOperation';
import EnginePipeline from './EnginePipeline';
import EngineRuntime from './EngineRuntime';
import EngineServiceTable from './EngineServiceTable';
import PresetServiceEditor from './PresetServiceEditor';
import RealmRelayTable from './RealmRelayTable';
import ReviewDiffDialog from './ReviewDiffDialog';
import ServiceEditor from './ServiceEditor';
import { serviceGrantsPath, serviceRemovalBlock } from './ServiceRemoval';
import StickyDraftDock from './StickyDraftDock';

function newService(engine: string, publicHost: string): EngineService {
  const port = engine === 'realm' ? 10080 : 443;
  return {
    id: crypto.randomUUID(),
    name: '',
    enabled: true,
    pending_delete: false,
    listen_host: engine === 'sing-box' ? '::' : '0.0.0.0',
    listen_port: port,
    target_host: '',
    target_port: 443,
    server_name: '',
    public_host: publicHost,
    public_port: publicHost ? port : 0,
  };
}

export default function EnginePanel({
  engine,
  catalog,
  publicHost,
  nodeName,
  nodeCountryCode,
  showPortPool,
  active,
  session,
  online,
  readOnly,
  profile,
  recoveryState,
  relays,
  relaysLoaded,
  relaysLoading,
  refresh,
  onReloadRelays,
  onSaved,
}: {
  engine: EngineRecord;
  catalog?: NodeEngineCatalog;
  publicHost: string;
  nodeName: string;
  nodeCountryCode?: string;
  showPortPool: boolean;
  active: boolean;
  session: Session;
  online: boolean;
  readOnly: boolean;
  profile?: string;
  recoveryState: EngineRecoveryState;
  relays: RelaySummary[];
  relaysLoaded: boolean;
  relaysLoading: boolean;
  refresh: () => Promise<void>;
  onReloadRelays: () => Promise<void>;
  onSaved: (draft: EngineDraft) => void;
}) {
  const { toast, dismiss } = useToastStack();
  const navigate = useNavigate();
  const [baseDraft, setBaseDraft] = useState<EngineDraft>(engine.draft);
  const [contentDirty, setContentDirty] = useState(false);
  const [modeOverride, setModeOverride] = useState<OutboundIPMode>();
  const draft = modeOverride ? { ...baseDraft, outbound_ip_mode: modeOverride } : baseDraft;
  const dirty = contentDirty || modeOverride !== undefined;
  const [saving, setSaving] = useState(false);
  const [reviewOpen, setReviewOpen] = useState(false);
  const [rotating, setRotating] = useState<EngineService | null>(null);
  const rotationFocus = useRef<HTMLElement | null>(null);
  const [selected, setSelected] = useState<EngineService | null>(null);
  const [editorDirty, setEditorDirty] = useState(false);
  const addServiceTrigger = useRef<HTMLButtonElement>(null);
  const editorFocus = useRef<HTMLElement | null>(null);
  const [connections, setConnections] = useState<Connection[] | null>(null);
  const [revealing, setRevealing] = useState(false);
  const locked = useRef(false);
  const revealRequest = useRef(0);
  const revealFocus = useRef<HTMLElement | null>(null);

  // In-place relay workflows for both landing engines (sing-box/xray) and entry engine (realm).
  const [relayDrawerServiceId, setRelayDrawerServiceId] = useState<string | null>(null);
  const [relayDraftContext, setRelayDraftContext] = useState<{
    entryId: string;
    landingEngineId: string;
    landingServiceId: string;
    route?: RelaySummary;
  } | null>(null);
  const [relayReview, setRelayReview] = useState<RelaySummary | null>(null);
  const [relayInspectId, setRelayInspectId] = useState<string | null>(null);
  const [relayRemovalId, setRelayRemovalId] = useState<string | null>(null);
  const relayFocus = useRef<HTMLElement | null>(null);
  const relayListHint = useRef<HTMLParagraphElement>(null);

  const restricted = Boolean(profile && profile !== engine.name);
  const canManage = !readOnly && session.user.role !== 'viewer';
  const canEdit =
    !engine.reenrollment_check &&
    canManage &&
    engine.ownership === 'managed' &&
    engine.status !== 'not_installed' &&
    engine.version !== '' &&
    engine.last_error !== 'engine_external';
  const canSave = canEdit && supportsOutboundIPMode(engine, draft);

  const { state } = useLocation();
  const [params, setParams] = useSearchParams();
  useEffect(() => {
    if (!active || !canEdit || params.get('create') !== '1' || draft.services.length >= 32) return;
    editorFocus.current = addServiceTrigger.current;
    setSelected(newService(engine.name, publicHost));
    const next = new URLSearchParams(params);
    next.delete('create');
    setParams(next, { state, replace: true });
  }, [active, canEdit, params, setParams, state, draft.services.length, engine.name, publicHost]);

  useEffect(() => {
    if (!dirty && engine.draft.version >= draft.version) setBaseDraft(engine.draft);
  }, [engine.draft, dirty, draft.version]);

  useEffect(() => {
    if (!active) {
      setSelected(null);
      setConnections(null);
      setReviewOpen(false);
      setRevealing(false);
      setRelayDrawerServiceId(null);
      setRelayDraftContext(null);
      setRelayReview(null);
      setRelayInspectId(null);
      setRelayRemovalId(null);
    }
    return () => {
      revealRequest.current += 1;
    };
  }, [active]);

  function resetDraft(saved: EngineDraft) {
    setBaseDraft(saved);
    setContentDirty(false);
    setModeOverride(undefined);
  }

  function update(services: EngineService[]) {
    setBaseDraft((current) => ({ ...current, services }));
    setContentDirty(true);
  }

  function editService(service: EngineService, trigger: HTMLElement | null) {
    editorFocus.current = trigger ?? addServiceTrigger.current;
    setSelected(service);
  }

  function updateService(service: EngineService) {
    const previous = draft.services.find((item) => item.id === service.id);
    if (previous && !canChangeService(previous, service)) return;
    const conflict = draftPortConflict(service, draft.services, showPortPool);
    if (conflict) {
      toast({
        id: 'engine-port-conflict',
        type: 'error',
        title: '端口已被草稿占用',
        description: `请检查服务「${conflict.name}」的监听端口、公网端口和跳跃范围。`,
      });
      return;
    }
    update(
      previous
        ? draft.services.map((item) => (item.id === service.id ? service : item))
        : [...draft.services, service],
    );
    setSelected(null);
  }

  function returnToService() {
    (editorFocus.current ?? addServiceTrigger.current)?.focus();
  }

  async function save(review = false) {
    if (locked.current || !active || !canSave) return;
    locked.current = true;
    setSaving(true);
    try {
      const saved = await saveDraft(engine.id, draft, session);
      resetDraft(saved);
      toast({
        type: 'success',
        title: '草稿已保存',
      });
      onSaved(saved);
      if (review) setReviewOpen(true);
    } catch (error) {
      toast({
        id: `draft-${engine.id}`,
        type: 'error',
        title: '草稿未能保存',
        description: error instanceof Error ? error.message : '请刷新后检查版本。',
      });
    } finally {
      locked.current = false;
      setSaving(false);
    }
  }

  async function reveal(trigger: HTMLButtonElement, serviceId?: string) {
    const request = ++revealRequest.current;
    revealFocus.current = trigger;
    setRevealing(true);
    try {
      const result = await engineConnections(engine.id, session);
      if (request === revealRequest.current)
        setConnections(serviceId ? result.filter((item) => item.service_id === serviceId) : result);
    } catch (error) {
      if (request === revealRequest.current)
        toast({
          id: `connections-${engine.id}`,
          type: 'error',
          title: '未能读取连接信息',
          description:
            error instanceof Error
              ? error.message
              : '需要成功应用配置、登记对外入口并获得凭证权限。',
        });
    } finally {
      if (request === revealRequest.current) setRevealing(false);
    }
  }

  const realm = engine.name === 'realm';
  const managedRelayIds = useMemo(
    () => (realm && relaysLoaded ? new Set(relays.map((r) => r.id)) : new Set<string>()),
    [realm, relaysLoaded, relays],
  );
  const manualRealmServices = useMemo(
    () =>
      realm && relaysLoaded
        ? draft.services.filter((s) => !managedRelayIds.has(s.id))
        : draft.services,
    [realm, relaysLoaded, draft.services, managedRelayIds],
  );

  function grantsPath(id: string) {
    if (
      session.user.role === 'admin' &&
      engine.draft.services.some((service) => service.id === id && service.shared_users)
    ) {
      return serviceGrantsPath(engine.id, id);
    }
  }

  function canChangeService(service: EngineService, changes: Partial<EngineService>) {
    const id = `service-removal-${engine.id}-${service.id}`;
    if (changes.pending_delete || (service.enabled && changes.enabled === false)) {
      const reason = serviceRemovalBlock(engine, service.id);
      if (reason) {
        const path = grantsPath(service.id);
        toast({
          id,
          type: 'warning',
          title: changes.pending_delete ? '暂不能删除服务' : '暂不能停用服务',
          description: reason,
          action: path ? { label: '查看授权', onClick: () => void navigate(path) } : undefined,
        });
        return false;
      }
    }
    dismiss(id);
    return true;
  }

  function patchService(service: EngineService, changes: Partial<EngineService>) {
    if (!canChangeService(service, changes)) return;
    update(draft.services.map((item) => (item.id === service.id ? { ...item, ...changes } : item)));
  }

  const editingService =
    selected !== null && draft.services.some((item) => item.id === selected.id);
  const landingRelaySummary = useMemo(
    () => (!realm && relaysLoaded ? summarizeServiceRelays(relays, engine.id) : null),
    [realm, relaysLoaded, relays, engine.id],
  );
  const showRelayDetails = !relayDraftContext && !relayReview;
  const { data: inspectedRelay, reload: reloadInspected } = useRelayDetail(
    active && realm && showRelayDetails ? relayInspectId : null,
  );
  const relayRemoval = relayRemovalId ? relays.find((r) => r.id === relayRemovalId) : undefined;
  useEffect(() => {
    if (!canManage || !relayRemoval?.can_manage) setRelayRemovalId(null);
  }, [canManage, relayRemoval?.can_manage]);

  function returnToRelay() {
    (relayFocus.current?.isConnected ? relayFocus.current : relayListHint.current)?.focus();
  }

  function refreshAfterRemoval() {
    relayFocus.current = relayListHint.current;
    setRelayRemovalId(null);
    void refreshAll();
  }

  const relayDrawerService = useMemo(
    () =>
      relayDrawerServiceId
        ? (draft.services.find((s) => s.id === relayDrawerServiceId) ?? null)
        : null,
    [draft.services, relayDrawerServiceId],
  );
  const shownRelayService = useDrawerItem(relayDrawerService);

  async function refreshAll() {
    await Promise.all([refresh(), onReloadRelays()]);
  }

  return (
    <section
      className={`min-w-0 space-y-4${active && dirty ? ' pb-32 sm:pb-24' : ''}`}
      aria-label={engine.name}
    >
      {/* 1. Integrated Console Header: Runtime Identity + 3-Stage Pipeline */}
      <div className="v-card overflow-hidden" style={{ padding: 0 }}>
        <EngineRuntime
          active={active}
          engine={engine}
          catalog={catalog}
          session={session}
          online={online}
          readOnly={readOnly}
          restricted={restricted}
          recoveryState={recoveryState}
          dirty={dirty || saving}
          canEdit={canEdit && !saving}
          draft={draft}
          onOutboundIPModeChange={(mode) => {
            setModeOverride(
              mode === (baseDraft.outbound_ip_mode ?? 'dual_stack') ? undefined : mode,
            );
          }}
          refresh={refreshAll}
        />
        <EnginePipeline
          engine={engine}
          draftVersion={draft.version}
          dirty={dirty}
          session={session}
          online={online}
          canEdit={canEdit && !restricted}
          saving={saving}
          onReview={() => setReviewOpen(true)}
          onRefresh={refreshAll}
        />
      </div>

      {/* 2. Landing Engine Relay Dependency Summary */}
      {!realm && landingRelaySummary && landingRelaySummary.total > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-3 rounded-(--radius-panel) border-[1px] border-border bg-surface px-4 py-3 text-(length:--text-xs)">
          <div className="flex flex-wrap items-center gap-2.5">
            <Waypoints
              size={15}
              strokeWidth={1.75}
              className="shrink-0 text-text-secondary"
              aria-hidden="true"
            />
            <span className="font-medium text-foreground">
              当前引擎承载 {landingRelaySummary.total} 条中转线路的落地目标
            </span>
            {landingRelaySummary.available > 0 && (
              <Badge size="sm" dot tone="success">
                {landingRelaySummary.available} 可供订阅
              </Badge>
            )}
            {landingRelaySummary.pending > 0 && (
              <Badge size="sm" dot tone="warning">
                {landingRelaySummary.pending} 待确认
              </Badge>
            )}
            {landingRelaySummary.attention > 0 && (
              <Badge size="sm" dot tone="danger">
                {landingRelaySummary.attention} 需处理
              </Badge>
            )}
          </div>
          <Link
            to="/proxy/relays"
            className="inline-flex items-center gap-1 font-medium text-accent hover:underline"
          >
            前往中转线路
            <ArrowUpRight size={14} strokeWidth={1.75} aria-hidden="true" />
          </Link>
        </div>
      )}

      <EngineConfiguration
        draft={draft}
        active={active}
        engineName={engine.name}
        serviceEditorOpen={selected !== null}
        disabled={!canEdit || saving}
        managedRelayCount={realm ? relays.length : 0}
        manualRuleCount={realm ? manualRealmServices.filter((s) => !s.pending_delete).length : 0}
        onRoutingChange={(routing) => {
          setBaseDraft((current) => ({ ...current, routing }));
          setContentDirty(true);
        }}
        realmRelays={
          realm && relaysLoaded ? (
            <div className="min-w-0 space-y-3 pt-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <p
                  ref={relayListHint}
                  tabIndex={-1}
                  className="text-(length:--text-xs) text-text-secondary"
                >
                  托管线路独立发布。删除已发布的线路前，请先撤除规则并等待入口节点确认。
                </p>
                {canEdit && (
                  <Button
                    size="sm"
                    disabled={saving || draft.services.length >= 32}
                    onClick={(e) => {
                      relayFocus.current = e.currentTarget;
                      setRelayDraftContext({
                        entryId: engine.id,
                        landingEngineId: '',
                        landingServiceId: '',
                      });
                    }}
                  >
                    <Plus size={15} strokeWidth={1.75} aria-hidden="true" />
                    创建中转线路
                  </Button>
                )}
              </div>
              <RealmRelayTable
                routes={relays}
                loaded={relaysLoaded}
                loading={relaysLoading}
                canManage={canManage}
                disabled={!canEdit || saving || draft.services.length >= 32}
                onCreate={(trigger) => {
                  relayFocus.current = trigger;
                  setRelayDraftContext({
                    entryId: engine.id,
                    landingEngineId: '',
                    landingServiceId: '',
                  });
                }}
                onInspect={(r, trigger) => {
                  relayFocus.current = trigger;
                  setRelayInspectId(r.id);
                }}
                onEdit={(r, trigger) => {
                  relayFocus.current = trigger;
                  setRelayDraftContext({
                    entryId: r.draft.engine_id,
                    landingEngineId: r.draft.landing_engine_id,
                    landingServiceId: r.draft.landing_service_id,
                    route: r,
                  });
                }}
                onPublish={(r, trigger) => {
                  relayFocus.current = trigger;
                  setRelayReview(r);
                }}
                onRemove={(r, trigger) => {
                  relayFocus.current = trigger;
                  setRelayRemovalId(r.id);
                }}
              />
            </div>
          ) : undefined
        }
        services={
          <div className="min-w-0 space-y-3 pt-3">
            <div className="flex flex-wrap items-center justify-between gap-2">
              {engine.name === 'xray' && (
                <h3 className="text-(length:--text-sm) font-medium">代理服务</h3>
              )}
              {realm && (
                <p className="text-(length:--text-xs) text-text-secondary">
                  {relaysLoaded
                    ? '手动 TCP 转发规则随 Realm 引擎草稿统一保存和发布。'
                    : '中转线路尚未读取，当前展示全部 Realm 转发规则。'}
                </p>
              )}
              <div className="ml-auto flex flex-wrap items-center justify-end gap-2">
                {realm && !relaysLoaded && (
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={relaysLoading}
                    onClick={() => void onReloadRelays()}
                  >
                    重试读取中转
                  </Button>
                )}
                {!realm && (
                  <Button
                    variant="ghost"
                    size="sm"
                    disabled={engine.observed_revision === 0 || revealing}
                    onClick={(event) => void reveal(event.currentTarget)}
                  >
                    <Link2 size={15} strokeWidth={1.75} aria-hidden="true" />
                    全部连接信息
                  </Button>
                )}
                <Button
                  ref={addServiceTrigger}
                  variant="secondary"
                  size="sm"
                  disabled={!canEdit || saving || draft.services.length >= 32}
                  onClick={(event) =>
                    editService(newService(engine.name, publicHost), event.currentTarget)
                  }
                >
                  <Plus size={15} strokeWidth={1.75} aria-hidden="true" />
                  {realm ? '添加转发规则' : '添加服务'}
                </Button>
              </div>
            </div>
            <EngineServiceTable
              grantsPath={grantsPath}
              sharedGrants={engine.shared_grants}
              meteredShared={engine.name === 'sing-box'}
              services={realm && relaysLoaded ? manualRealmServices : draft.services}
              managedRelay={(id) => realm && managedRelayIds.has(id)}
              relayOptions={(service) => {
                const serviceRelays = relays.filter((r) => !!landingRole(r, engine.id, service.id));
                return {
                  engineId: engine.id,
                  relays: serviceRelays,
                  loaded: relaysLoaded,
                  enabled: canManage && hasPublishedRelayLanding(engine, service.id),
                  onAdd: (trigger) => {
                    relayFocus.current = trigger;
                    setRelayDraftContext({
                      entryId: '',
                      landingEngineId: engine.id,
                      landingServiceId: service.id,
                    });
                  },
                  onInspect: (trigger) => {
                    relayFocus.current = trigger;
                    setRelayDrawerServiceId(service.id);
                  },
                };
              }}
              realm={realm}
              disabled={!canEdit || saving}
              canReveal={engine.observed_revision > 0 && !revealing}
              canRotate={online && canSave && !dirty && !saving}
              onRotate={(service, trigger) => {
                rotationFocus.current = trigger;
                setRotating(service);
              }}
              onPatch={patchService}
              onEdit={editService}
              onReveal={(id, trigger) => void reveal(trigger, id)}
            />
          </div>
        }
      />

      {/* 3. Floating Sticky Action Bar for Draft Edits */}
      {active && (
        <DraftLeaveGuard
          dirty={dirty || (selected !== null && editorDirty)}
          onDiscard={() => {
            setSelected(null);
            resetDraft(engine.draft);
          }}
        />
      )}
      <StickyDraftDock
        dirty={active && dirty}
        saving={saving}
        canSave={canSave}
        onSave={() => save()}
        onSaveAndReview={restricted ? undefined : () => save(true)}
        onDiscard={() => resetDraft(engine.draft)}
      />

      {/* 4. Review Changes & Deploy Modal (with Relay Impact Warning) */}
      <ReviewDiffDialog
        open={reviewOpen}
        onOpenChange={setReviewOpen}
        engine={engine}
        services={draft.services}
        session={session}
        online={online}
        canEdit={canSave && !restricted}
        singleEngine={profile === engine.name}
        saving={saving || dirty}
        onDone={refreshAll}
        onApplyAction={(key, allowUnreachable, snapshot) =>
          engineAction(engine, 'engine.apply', key, session, {
            impact_snapshot: snapshot,
            allow_unreachable: allowUnreachable,
          })
        }
      />

      {/* Credential Rotation Dialog */}
      {rotating && (
        <EngineOperation
          title="更换凭证"
          icon={KeyRound}
          description={`为 ${rotating.name} 生成新凭证，并应用整个已保存草稿。成功后旧凭证失效，需要重新分发连接信息。`}
          disabled={restricted || !online || !canSave || dirty || saving}
          open
          onOpenChange={(open) => {
            if (!open) setRotating(null);
          }}
          returnFocus={() => rotationFocus.current?.focus()}
          reviewTarget={{ engine, rotate: rotating.id }}
          run={(key, snapshot) =>
            engineAction(engine, 'engine.apply', key, session, {
              impact_snapshot: snapshot,
              rotate_service_id: rotating.id,
            })
          }
          onDone={() => {
            setConnections(null);
            return refreshAll();
          }}
        />
      )}

      {/* Service Editors */}
      {selected && !realm && (selected.preset_id || !editingService) ? (
        <PresetServiceEditor
          nodeId={engine.node_id}
          showPortPool={showPortPool}
          csrfToken={session.csrf_token}
          administrator={session.user.role === 'admin'}
          capabilities={engine}
          nodeName={nodeName}
          nodeCountryCode={nodeCountryCode}
          key={selected.id}
          service={selected}
          engine={engine.name}
          editing={editingService}
          returnFocus={returnToService}
          onDirtyChange={setEditorDirty}
          onClose={() => setSelected(null)}
          onSave={updateService}
        />
      ) : selected ? (
        <ServiceEditor
          key={selected.id}
          nodeId={engine.node_id}
          showPortPool={showPortPool}
          certificateCapable={Boolean(engine.certificate_capable)}
          hoppingCapable={engine.hopping_capable}
          hysteria2OptionsCapable={engine.hysteria2_options_capable}
          editing={editingService}
          service={selected}
          engine={engine.name}
          returnFocus={returnToService}
          onDirtyChange={setEditorDirty}
          onClose={() => setSelected(null)}
          onSave={updateService}
        />
      ) : null}

      {/* Landing Service Attached Relays Drawer */}
      <Drawer
        open={!realm && relayDrawerService !== null && showRelayDetails}
        onOpenChange={(open) => {
          if (!open) setRelayDrawerServiceId(null);
        }}
      >
        <DrawerContent
          title={shownRelayService?.name ?? '关联中转线路'}
          description={`${nodeName}，${engine.name}`}
          className="[--drawer-size:min(34rem,calc(100vw-var(--space-4)))]"
          onCloseAutoFocus={(e) => {
            e.preventDefault();
            relayFocus.current?.focus();
          }}
          footer={
            <Button variant="secondary" onClick={() => setRelayDrawerServiceId(null)}>
              关闭
            </Button>
          }
        >
          {shownRelayService && (
            <ServiceRelays
              key={shownRelayService.id}
              engine={engine.id}
              service={shownRelayService.id}
              canManage={canManage}
              published={hasPublishedRelayLanding(engine, shownRelayService.id)}
              initialRoutes={
                relaysLoaded
                  ? relays.filter((r) => !!landingRole(r, engine.id, shownRelayService.id))
                  : undefined
              }
              onAddRelay={() =>
                setRelayDraftContext({
                  entryId: '',
                  landingEngineId: engine.id,
                  landingServiceId: shownRelayService.id,
                })
              }
              onPublishRelay={(r) => setRelayReview(r)}
            />
          )}
        </DrawerContent>
      </Drawer>

      {/* Realm Managed Relay Diagnostics Drawer */}
      {realm && (
        <RelayDiagnostics
          key={inspectedRelay?.id ?? 'closed'}
          route={inspectedRelay}
          onClose={() => setRelayInspectId(null)}
          onChange={async () => {
            await Promise.all([refreshAll(), reloadInspected()]);
          }}
          onDeleted={refreshAfterRemoval}
          onEdit={(target) => {
            setRelayDraftContext({
              entryId: target.draft.engine_id,
              landingEngineId: target.draft.landing_engine_id,
              landingServiceId: target.draft.landing_service_id,
              route: target,
            });
          }}
          onPublish={(target) => setRelayReview(target)}
          returnFocus={returnToRelay}
        />
      )}

      {canManage && relayRemoval?.can_manage && (
        <RelayRemovalDialog
          route={relayRemoval}
          onClose={() => setRelayRemovalId(null)}
          onSubmitted={refreshAfterRemoval}
          returnFocus={returnToRelay}
        />
      )}

      {/* In-place Relay Draft Drawer */}
      {relayDraftContext && (
        <RelayDraftDrawer
          key={
            relayDraftContext.route?.id ??
            `${relayDraftContext.entryId}/${relayDraftContext.landingEngineId}/${relayDraftContext.landingServiceId}`
          }
          initialEntry={relayDraftContext.entryId}
          engine={relayDraftContext.landingEngineId}
          service={relayDraftContext.landingServiceId}
          route={relayDraftContext.route}
          returnFocus={() => relayFocus.current?.focus()}
          onClose={() => setRelayDraftContext(null)}
          onSaved={(saved, shouldReview) => {
            setRelayDraftContext(null);
            if (shouldReview) setRelayReview(saved);
            if (realm) setRelayInspectId(saved.id);
            void refreshAll();
          }}
        />
      )}

      {/* In-place Relay Publish Dialog */}
      {canManage && relayReview && (
        <RelayPublishDialog
          route={relayReview}
          returnFocus={() => relayFocus.current?.focus()}
          onClose={() => setRelayReview(null)}
          onSubmitted={() => {
            setRelayReview(null);
            void refreshAll();
          }}
        />
      )}

      {/* Revealed Connections Dialog */}
      <EngineConnectionsDialog
        engineId={engine.id}
        connections={connections}
        relays={realm ? [] : relays}
        online={online}
        onClose={() => setConnections(null)}
        returnFocus={revealFocus.current}
        renderActions={(item) => (
          <EngineOperation
            title="更换凭证"
            icon={KeyRound}
            description={`为「${item.name}」生成新凭证，并应用整个已保存的引擎草稿。任务成功后，旧凭证将失效，需要重新分发连接信息。`}
            disabled={
              restricted ||
              !online ||
              !canEdit ||
              dirty ||
              saving ||
              !draft.services.some(
                (service) => service.id === item.service_id && !service.pending_delete,
              )
            }
            reviewTarget={{ engine, rotate: item.service_id }}
            run={(key, snapshot) =>
              engineAction(engine, 'engine.apply', key, session, {
                impact_snapshot: snapshot,
                rotate_service_id: item.service_id,
              })
            }
            onDone={() => {
              setConnections(null);
              return refreshAll();
            }}
          />
        )}
      />
    </section>
  );
}

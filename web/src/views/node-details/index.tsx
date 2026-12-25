import { lazy, Suspense, useRef, useState } from 'react';
import { useLocation, useOutletContext, useParams, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import { defaultPublicHost, type NodeRecord } from '@/api/nodes';
import { telemetryStale } from '@/api/telemetry';
import { Tabs, TabsContent, TabsTrigger } from '@/components/arc/tabs/tabs';
import InitialSkeleton from '@/components/initial-skeleton';
import { useCategoryCatalog } from '@/components/node-classification';
import { PageTabsList } from '@/components/page-tabs';
import { Teleport } from '@/components/teleport';
import { useDocumentTitle } from '@/hooks/use-document-title';
import { useQueryChoice } from '@/hooks/use-query-choice';
import NodeMonitoring from '@/views/nodes/components/NodeMonitoring';
import NodeOverview from './components/NodeOverview';
import NodePorts from './components/NodePorts';
import type { SettingsSectionId } from './components/NodeSettings';
import NodeSwitcher from './components/NodeSwitcher';
import NodeTasks from './components/NodeTasks';
import { useNode } from './use-node';

// Keep the overview independent of the two heavy editors. Once opened,
// each tab stays mounted for this node so switching tabs preserves drafts.
const AgentHealth = lazy(() => import('./components/AgentHealth'));
const EngineServices = lazy(() => import('./components/EngineServices'));
const NodeSettings = lazy(() => import('./components/NodeSettings'));

export default function NodeDetailsPage() {
  const { nodeId = '' } = useParams();
  return <NodePage id={nodeId} />;
}

function NodePage({ id }: { id: string }) {
  const session = useOutletContext<Session>();
  const { state } = useLocation();
  const [params, setParams] = useSearchParams();
  const requested = params.get('tab') ?? 'overview';
  const requestedTab = [
    'overview',
    'engines',
    'metrics',
    'health',
    'tasks',
    'settings',
    'ports',
  ].includes(requested)
    ? requested
    : 'overview';
  const admin = session.user.role === 'admin';
  const canManagePortPool = (node: NodeRecord | null) => admin && node?.kind === 'nat';
  const tabForNode = (node: NodeRecord | null) =>
    requestedTab === 'ports' && !canManagePortPool(node) ? 'overview' : requestedTab;
  const [metricRange, setMetricRange] = useQueryChoice('range', 'live', [
    '1h',
    '6h',
    '24h',
    '2d',
    '7d',
  ]);
  const { node, initialMetrics, metrics, syncing, syncSnapshot, loading, missing, now, refresh } =
    useNode(id, (node) => {
      const tab = tabForNode(node);
      if (tab === 'metrics') return metricRange === 'live' ? 'live' : 'history';
      if (tab === 'overview') return 'live';
      return tab === 'settings' || tab === 'health' ? tab : '';
    });
  const tab = node ? tabForNode(node) : 'overview';
  useDocumentTitle(node ? [node.name, '节点'] : ['节点']);
  const [history, setHistory] = useState(() => ({ id, tabs: new Set([tab]) }));
  const visited = history.tabs;
  if (history.id !== id) setHistory({ id, tabs: new Set([tab]) });
  else if (!visited.has(tab)) setHistory({ id, tabs: new Set([...visited, tab]) });
  const catalogState = useCategoryCatalog(Boolean(node && admin && tab === 'settings'));
  const content = useRef<HTMLDivElement>(null);
  const requestedSectionParam = params.get('section');
  const requestedSection: SettingsSectionId =
    requestedSectionParam === 'general' ||
    requestedSectionParam === 'traffic' ||
    requestedSectionParam === 'monitoring' ||
    requestedSectionParam === 'agent' ||
    (requestedSectionParam === 'security' && admin)
      ? requestedSectionParam
      : 'general';

  const select = (value: string, extra?: Record<string, string | null>) => {
    const hasExtra = Boolean(extra && Object.keys(extra).length > 0);
    if (tab === value && !hasExtra) return;
    const next = new URLSearchParams(params);
    next.set('tab', value);
    if (value !== 'settings') next.delete('section');
    if (value !== 'engines') next.delete('engine');
    if (extra) {
      for (const [key, entry] of Object.entries(extra)) {
        if (entry === null) next.delete(key);
        else next.set(key, entry);
      }
    }
    void setParams(next, { replace: true, preventScrollReset: true, state });
  };

  const telemetry = node?.monitoring?.telemetry;
  const traffic =
    telemetry &&
    !telemetryStale(telemetry, 'fast', now, node?.monitoring?.telemetry_control) &&
    !telemetry.fast?.errors.includes('traffic_unavailable')
      ? telemetry.fast?.traffic
      : undefined;

  return (
    <div ref={content} tabIndex={-1} className="min-w-0">
      <Teleport to="#panel-header">
        <NodeSwitcher node={node} missing={missing} loading={loading} />
      </Teleport>
      <Tabs value={tab} onValueChange={select}>
        <PageTabsList aria-label="节点详情">
          <TabsTrigger value="overview">概览</TabsTrigger>
          <TabsTrigger value="engines" disabled={!node}>
            引擎与服务
          </TabsTrigger>
          {canManagePortPool(node) && <TabsTrigger value="ports">端口池</TabsTrigger>}
          <TabsTrigger value="metrics" disabled={!node}>
            指标
          </TabsTrigger>
          <TabsTrigger value="health" disabled={!node}>
            Agent 健康
          </TabsTrigger>
          <TabsTrigger value="tasks" disabled={!node}>
            任务
          </TabsTrigger>
          <TabsTrigger value="settings" disabled={!node}>
            设置
          </TabsTrigger>
        </PageTabsList>
        {node && node.state !== 'online' && (
          <div className="mt-4 rounded-(--radius-control) border-[1px] border-warning/40 bg-surface-raised px-4 py-2 text-(length:--text-xs) text-text-secondary">
            当前未确认管理连接在线，指标是否有效取决于各组采样时间。已有代理服务的运行状态需另行确认。
          </div>
        )}

        <TabsContent value="overview">
          <NodeOverview
            key={id}
            node={node}
            initialMetrics={initialMetrics}
            connecting={metrics.state === 'connecting'}
            loading={loading}
            missing={missing}
            admin={admin}
            now={now}
            onRefresh={() => refresh()}
            onSelectTab={select}
          />
        </TabsContent>
        <TabsContent value="engines" forceMount hidden={tab !== 'engines'}>
          {node && visited.has('engines') && (
            <Suspense fallback={<InitialSkeleton label="正在加载引擎与服务" />}>
              <EngineServices
                key={`${session.user.id}/${session.user.role}/${id}`}
                visible={tab === 'engines'}
                nodeId={id}
                nodeName={node.name}
                nodeCountryCode={node.location?.country_code}
                showPortPool={node.kind === 'nat'}
                publicHost={defaultPublicHost(node)}
                online={node.state === 'online'}
                engineCapable={node.engine_capable}
                engineProfile={node.engine_profile}
                recoveryState={node.engine_recovery_state ?? 'unsupported'}
                singboxUsersCapable={node.singbox_users_capable === true}
                refreshNode={() => refresh(true)}
              />
            </Suspense>
          )}
        </TabsContent>
        {canManagePortPool(node) && (
          <TabsContent value="ports">
            {tab === 'ports' && <NodePorts key={id} node={id} csrfToken={session.csrf_token} />}
          </TabsContent>
        )}
        <TabsContent value="metrics" forceMount hidden={tab !== 'metrics'}>
          {node && visited.has('metrics') ? (
            <NodeMonitoring
              key={id}
              id={id}
              range={metricRange}
              onRangeChange={setMetricRange}
              active={tab === 'metrics'}
              snapshot={node.monitoring}
              connectionState={metrics.state}
              managementOnline={node.state === 'online'}
              syncing={syncing}
              onRefresh={syncSnapshot}
              onReconnect={metrics.refresh}
            />
          ) : (
            <p className="text-text-secondary">节点尚未读取，请刷新节点。</p>
          )}
        </TabsContent>
        <TabsContent value="health">
          {node && tab === 'health' && (
            <Suspense fallback={<InitialSkeleton label="正在加载 Agent 健康" />}>
              <AgentHealth
                key={id}
                node={node}
                now={now}
                admin={admin}
                stream={metrics.state}
                refresh={() => refresh()}
                loading={loading}
              />
            </Suspense>
          )}
        </TabsContent>
        <TabsContent value="tasks">
          {node ? (
            <NodeTasks key={id} id={id} session={session} />
          ) : (
            <p className="text-text-secondary">节点尚未读取，请刷新节点。</p>
          )}
        </TabsContent>
        <TabsContent value="settings" forceMount hidden={tab !== 'settings'}>
          {node && visited.has('settings') && (
            <Suspense fallback={<InitialSkeleton label="正在加载节点设置" />}>
              <NodeSettings
                key={`settings:${id}`}
                active={tab === 'settings'}
                id={id}
                node={node}
                session={session}
                applied={node.monitoring?.telemetry?.settings}
                traffic={traffic}
                negotiated={!!node.monitoring?.telemetry}
                catalogState={catalogState}
                initialSection={requestedSection}
                onSectionChange={(next) =>
                  select('settings', { section: next === 'general' ? null : next })
                }
                onChanged={() => refresh(true)}
              />
            </Suspense>
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}

import { useEffect, useRef, useState } from 'react';
import { useLocation, useOutletContext, useParams, useSearchParams } from 'react-router';
import type { Session } from '@/api/auth';
import { defaultPublicHost } from '@/api/nodes';
import { telemetryStale } from '@/api/telemetry';
import { Tabs, TabsContent, TabsTrigger } from '@/components/arc/tabs/tabs';
import { useCategoryCatalog } from '@/components/node-classification';
import { PageTabsList } from '@/components/page-tabs';
import { Teleport } from '@/components/teleport';
import { useQueryChoice } from '@/hooks/use-query-choice';
import NodeMonitoring from '@/views/nodes/components/NodeMonitoring';
import EngineServices from './components/EngineServices';
import NodeOverview from './components/NodeOverview';
import NodePorts from './components/NodePorts';
import NodeSettings, { type SettingsSectionId } from './components/NodeSettings';
import NodeSwitcher from './components/NodeSwitcher';
import NodeTasks from './components/NodeTasks';
import { useNode } from './use-node';

export default function NodeDetailsPage() {
  const { nodeId = '' } = useParams();
  return <NodePage id={nodeId} />;
}

function NodePage({ id }: { id: string }) {
  const session = useOutletContext<Session>();
  const { state } = useLocation();
  const [params, setParams] = useSearchParams();
  const requested = params.get('tab') ?? 'overview';
  const tab = [
    'overview',
    'engines',
    'metrics',
    'tasks',
    'settings',
    ...(session.user.role === 'admin' ? ['ports'] : []),
  ].includes(requested)
    ? requested
    : 'overview';
  const [metricRange, setMetricRange] = useQueryChoice('range', 'live', [
    '1h',
    '6h',
    '24h',
    '2d',
    '7d',
  ]);
  const [visited, setVisited] = useState(() => new Set([tab]));
  useEffect(() => {
    setVisited((previous) => new Set([...previous, tab]));
  }, [tab]);
  const view =
    tab === 'metrics'
      ? metricRange === 'live'
        ? 'live'
        : 'history'
      : ['overview', 'settings'].includes(tab)
        ? tab === 'overview'
          ? 'live'
          : tab
        : '';
  const { node, metrics, loading, missing, now, refresh } = useNode(id, view, state?.initialNode);
  const admin = session.user.role === 'admin';
  const catalogState = useCategoryCatalog(Boolean(node && admin && visited.has('settings')));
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
    void setParams(next, { replace: true, preventScrollReset: true });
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
        <NodeSwitcher node={node} missing={missing} />
      </Teleport>
      <Tabs value={tab} onValueChange={select}>
        <PageTabsList aria-label="节点详情">
          <TabsTrigger value="overview">概览</TabsTrigger>
          <TabsTrigger value="engines" disabled={!node}>
            引擎与服务
          </TabsTrigger>
          {admin && (
            <TabsTrigger value="ports" disabled={!node}>
              端口池
            </TabsTrigger>
          )}
          <TabsTrigger value="metrics" disabled={!node}>
            指标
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
            <EngineServices
              key={id}
              visible={tab === 'engines'}
              nodeId={id}
              nodeName={node.name}
              publicHost={defaultPublicHost(node)}
              online={node.state === 'online'}
              recoveryState={node.engine_recovery_state ?? 'unsupported'}
              singboxUsersCapable={node.singbox_users_capable === true}
              refreshNode={() => refresh(true)}
            />
          )}
        </TabsContent>
        {admin && (
          <TabsContent value="ports">
            {node && tab === 'ports' && (
              <NodePorts key={id} node={id} csrfToken={session.csrf_token} />
            )}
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
              onRefresh={() => {
                metrics.refresh();
              }}
            />
          ) : (
            <p className="text-text-secondary">节点尚未读取，请刷新节点。</p>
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
              onChanged={() => refresh(true)}
            />
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}

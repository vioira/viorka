import { ArrowRight, ChevronRight } from 'lucide-react';
import {
  type EngineSummary,
  engineNames,
  engineRuntimeStatus,
  engineStoppedUnexpectedly,
  hasQuotaPause,
} from '@/api/engines';
import type { NodeRecord } from '@/api/nodes';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { formatSoftwareVersion } from '@/utils/software-version';

type EngineRowModel = {
  name: (typeof engineNames)[number];
  installed: boolean;
  version: string;
  statusText: string;
  count: number | null;
  dotClass: string;
  statusClass: string;
  ownership?: string;
};

function buildEngineRows(
  engines: EngineSummary[],
  online: boolean,
  readOnly: boolean,
): { rows: EngineRowModel[]; confirmedTotal: number | null } {
  let hasConfirmed = false;
  let total = 0;

  const rows = engineNames.map((name) => {
    const engine = engines.find((item) => item.name === name);
    const installed = Boolean(engine && engine.status !== 'not_installed');
    const confirmed = Boolean(
      engine &&
        online &&
        !engine.reenrollment_check &&
        !engine.quota_sync_pending &&
        engine.ownership === 'managed' &&
        engine.last_error !== 'engine_external' &&
        engine.observed_revision === engine.published_revision,
    );
    const count =
      !engine || engine.status === 'not_installed'
        ? 0
        : !confirmed
          ? null
          : engine.status === 'stopped'
            ? 0
            : engine.status === 'running'
              ? Math.max(
                  0,
                  engine.published_enabled_services - Object.keys(engine.quota_pauses ?? {}).length,
                )
              : null;

    if (count !== null && installed) {
      hasConfirmed = true;
      total += count;
    }

    const isExternalError = engine?.last_error === 'engine_external';
    const isDanger =
      online &&
      !isExternalError &&
      (engine?.status === 'degraded' ||
        engine?.reenrollment_check === 'failed' ||
        (engine && engineStoppedUnexpectedly(engine)));
    const isWarning =
      isExternalError ||
      (online &&
        ((engine && hasQuotaPause(engine)) ||
          engine?.sync_state === 'syncing' ||
          Boolean(engine?.reenrollment_check && engine.reenrollment_check !== 'failed')));
    const isRunning = online && !isWarning && !isDanger && engine?.status === 'running';

    return {
      name,
      installed,
      version: installed && engine?.version ? formatSoftwareVersion(engine.version) : '',
      statusText: readOnly ? '历史记录' : engine ? engineRuntimeStatus(engine, online) : '未安装',
      count,
      dotClass: isDanger
        ? 'bg-danger'
        : isWarning
          ? 'bg-warning'
          : isRunning
            ? 'bg-success'
            : 'bg-text-muted',
      statusClass: isDanger
        ? 'text-(--status-negative-text)'
        : isWarning
          ? 'text-(--status-warning-text)'
          : isRunning
            ? 'text-(--status-positive-text)'
            : 'text-text-secondary',
      ownership: engine?.ownership,
    };
  });

  return {
    rows: readOnly ? rows.filter((row) => row.ownership) : rows,
    confirmedTotal: hasConfirmed ? total : null,
  };
}

export default function OverviewEngines({
  node,
  engines,
  forbidden,
  loading,
  onRefresh,
  onSelectEngines,
  onSelectEngine,
}: {
  node: NodeRecord | null;
  engines: EngineSummary[] | null;
  forbidden: boolean;
  loading: boolean;
  onRefresh: () => void;
  onSelectEngines: () => void;
  onSelectEngine: (engineName: (typeof engineNames)[number]) => void;
}) {
  const online = node?.state === 'online';
  const readOnly = online && node.engine_capable !== true;
  const summary = engines ? buildEngineRows(engines, online && !readOnly, readOnly) : null;

  return (
    <section className="v-card min-w-0 space-y-3" aria-label="引擎与服务">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div className="flex flex-wrap items-baseline gap-2">
          <h2 className="v-card-title">引擎与服务</h2>
          {summary && summary.confirmedTotal !== null && (
            <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
              {summary.confirmedTotal} 运行服务
            </span>
          )}
        </div>
        <Button variant="ghost" size="sm" disabled={!node || forbidden} onClick={onSelectEngines}>
          {readOnly ? '查看历史记录' : '管理引擎'}
          <ArrowRight size={14} aria-hidden="true" />
        </Button>
      </div>

      {loading && !engines && !forbidden ? (
        <InitialSkeleton label="正在读取引擎状态" lines={3} />
      ) : summary?.rows.length === 0 ? (
        <p className="text-(length:--text-sm) text-text-secondary">暂无引擎历史记录。</p>
      ) : summary ? (
        <ul className="space-y-2">
          {summary.rows.map((row) => (
            <li key={row.name}>
              <button
                type="button"
                disabled={!node || forbidden}
                onClick={() => onSelectEngine(row.name)}
                aria-label={
                  readOnly
                    ? `查看 ${row.name} 历史记录`
                    : `进入 ${row.name} 管理，当前状态：${row.statusText}${
                        row.installed
                          ? `，${row.count === null ? '运行服务数未知' : `${row.count} 个运行服务`}`
                          : ''
                      }`
                }
                className="group flex min-h-14 w-full cursor-pointer items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted/35 px-3 py-2.5 text-left transition-colors duration-(--duration-fast) hover:border-border-strong hover:bg-surface-muted active:bg-surface-muted disabled:cursor-not-allowed disabled:opacity-60"
              >
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span
                      aria-hidden="true"
                      className={`size-2 shrink-0 rounded-full ${row.dotClass}`}
                    />
                    <span className="font-medium text-foreground">{row.name}</span>
                    {row.version && (
                      <span className="font-mono text-(length:--text-xs) text-text-muted tabular-nums">
                        {row.version}
                      </span>
                    )}
                    {row.ownership === 'external' && (
                      <Badge tone="warning" size="md">
                        第三方
                      </Badge>
                    )}
                  </div>
                  <p className={`pl-4 text-(length:--text-xs) ${row.statusClass}`}>
                    {row.statusText}
                  </p>
                </div>

                <div className="flex shrink-0 items-center gap-2">
                  <div className="text-right tabular-nums">
                    {row.installed ? (
                      <>
                        <p className="text-(length:--text-base) font-medium leading-tight text-foreground">
                          {row.count ?? '未知'}
                        </p>
                        <p className="text-(length:--text-xs) text-text-secondary">运行服务</p>
                      </>
                    ) : (
                      <span className="text-(length:--text-xs) text-text-muted">未安装</span>
                    )}
                  </div>
                  <ChevronRight
                    size={16}
                    strokeWidth={1.75}
                    aria-hidden="true"
                    className="shrink-0 text-text-muted transition-transform duration-(--duration-fast) group-hover:translate-x-0.5 motion-reduce:transition-none"
                  />
                </div>
              </button>
            </li>
          ))}
        </ul>
      ) : (
        <EmptyStates
          compact
          headingLevel={3}
          variant={forbidden ? 'forbidden' : 'unknown'}
          title={forbidden ? '没有此节点的引擎访问权限' : '引擎尚未读取'}
          action={
            !forbidden ? (
              <Button variant="secondary" size="sm" onClick={onRefresh}>
                重新读取引擎
              </Button>
            ) : undefined
          }
        />
      )}
    </section>
  );
}

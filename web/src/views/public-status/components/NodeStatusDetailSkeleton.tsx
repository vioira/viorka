import { statusHistoryRanges } from '@/api/public-status';
import { useInitialSkeletonVisible } from '@/components/initial-skeleton';
import {
  assetCard,
  detailLayout,
  environmentGrid,
  observationToolbar,
  telemetryCard,
  telemetryGrid,
  trafficCard,
  trafficLifetime,
  trafficPeriod,
  trafficStats,
  workspaceGrid,
} from './detail-layout';
import { fill, StatusSkeleton, TextBar } from './StatusSkeleton';

export function NodeSwitcherSkeleton() {
  const visible = useInitialSkeletonVisible();
  return (
    <div
      inert
      className={`flex h-(--control-height-md) max-w-full items-center gap-2 px-1 sm:w-72 sm:rounded-(--radius-control) sm:border sm:border-border sm:bg-surface sm:px-3 ${visible ? '' : 'invisible'}`}
    >
      <span className={`size-4 ${fill}`} />
      <TextBar className="w-24 text-(length:--text-sm)" />
    </div>
  );
}

export function NodeMetaSkeleton() {
  const visible = useInitialSkeletonVisible();
  return (
    <div inert className={visible ? 'contents' : 'invisible contents'}>
      <div className="flex h-(--control-height-sm) items-center px-4">
        <TextBar className="w-20 text-(length:--text-sm)" />
      </div>
      <div className="col-span-full flex flex-wrap items-center gap-x-3 gap-y-1.5 text-(length:--text-xs)">
        <TextBar className="w-20" />
        <span className={`h-5 w-11 ${fill}`} />
        <TextBar className="w-44" />
      </div>
    </div>
  );
}

function TelemetrySkeleton() {
  return (
    <div className={telemetryGrid}>
      {['cpu', 'memory', 'network', 'disk'].map((metric) => (
        <div key={metric} className={`${telemetryCard} text-(length:--text-xs)`}>
          <div
            className={`flex min-h-6 items-center justify-between gap-2 ${metric === 'disk' ? 'sm:min-h-(--control-height-sm)' : ''}`}
          >
            <TextBar className="w-14 text-(length:--text-sm) sm:w-24" />
            <TextBar className="w-9" />
          </div>
          {metric === 'network' ? (
            <div className="grid gap-1 sm:grid-cols-2 sm:gap-3">
              {['up', 'down'].map((direction) => (
                <div key={direction} className="flex items-center justify-between sm:block">
                  <TextBar className="w-8" />
                  <TextBar className="w-16 text-(length:--text-sm) sm:text-(length:--text-base)" />
                </div>
              ))}
            </div>
          ) : (
            <div className="space-y-1">
              <TextBar className="w-20 text-(length:--text-2xl) leading-tight sm:w-24 sm:text-(length:--text-3xl) sm:leading-9.5" />
              <div>
                <TextBar className="w-3/4" />
                {metric === 'memory' && (
                  <div className="flex flex-wrap gap-x-1 sm:hidden">
                    <TextBar className="w-14" />
                    <TextBar className="w-16" />
                  </div>
                )}
              </div>
            </div>
          )}
          <div className="mt-auto space-y-1.5 sm:pt-1">
            {metric === 'memory' && <div className={`h-1.5 ${fill}`} />}
            <div className={`${metric === 'network' ? 'h-10' : 'h-1.5'} ${fill}`} />
            {metric === 'disk' && (
              <div className="flex flex-wrap justify-between gap-x-2">
                <TextBar className="w-14" />
                <TextBar className="w-16" />
              </div>
            )}
          </div>
        </div>
      ))}
    </div>
  );
}

function UsageMeterSkeleton({ visible }: { visible: boolean }) {
  if (!visible) {
    return (
      <div className="space-y-1.5">
        <div className="flex items-baseline gap-2">
          <TextBar className="w-21" />
          <TextBar className="w-12 text-(length:--text-xl)" />
          <TextBar className="w-16 text-(length:--text-xs)" />
        </div>
        <TextBar className="w-32 text-(length:--text-xs)" />
      </div>
    );
  }
  return (
    <>
      <div className="flex h-7 items-center justify-between">
        <TextBar className="w-21" />
        <span className={`h-7 w-24 ${fill}`} />
      </div>
      <div className="flex flex-wrap items-baseline gap-2 max-[481px]:flex-col">
        <TextBar className="w-20 text-(length:--text-2xl) leading-(--leading-display)" />
        <TextBar className="w-16" />
      </div>
      <div className="flex h-6 items-center">
        <div className={`h-3.5 w-full ${fill}`} />
      </div>
      <div className="-mx-2 grid grid-cols-[repeat(auto-fit,minmax(6.75rem,1fr))] gap-0.5 leading-(--leading-body)">
        {['rx', 'tx', 'remaining'].map((slot) => (
          <div key={slot} className="space-y-0.5 p-2">
            <TextBar className="w-19 max-w-full" />
            <TextBar className="w-14" />
          </div>
        ))}
      </div>
    </>
  );
}

function TrafficSkeleton({ showMeter }: { showMeter: boolean }) {
  const totals = (
    <>
      <TextBar className="w-14" />
      <div className="space-y-1">
        <TextBar className="w-20" />
        <TextBar className="w-16" />
      </div>
    </>
  );
  return (
    <div className={trafficCard}>
      <div className="space-y-4 text-(length:--text-sm)">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex items-center gap-2">
            <div className="v-card-title">流量与账期</div>
            <span className={`h-6 w-35 ${fill}`} />
          </div>
          <div className="flex h-(--control-height-sm) w-26 items-center justify-center">
            <TextBar className="w-18" />
          </div>
        </div>
        <UsageMeterSkeleton visible={showMeter} />
      </div>
      <div className={trafficStats}>
        <div className="min-w-0 space-y-1.5">{totals}</div>
        <div className={trafficPeriod}>
          <TextBar className="w-14" />
          <TextBar className="w-36" />
          <TextBar className="w-32" />
        </div>
        <div className={trafficLifetime}>{totals}</div>
      </div>
    </div>
  );
}

function AssetSkeleton({ showBilling }: { showBilling?: boolean }) {
  return (
    <div className={`${assetCard} text-(length:--text-xs)`}>
      {showBilling !== false && (
        <div className="space-y-3.5">
          <div className="flex items-center justify-between border-b border-border pb-3">
            {showBilling ? (
              <div className="v-card-title">租用与费用</div>
            ) : (
              <TextBar className="w-22 text-(length:--text-lg)" />
            )}
            <span className={`h-6 w-18 ${fill}`} />
          </div>
          <div className="space-y-1">
            <TextBar className="w-12" />
            <TextBar className="w-28 text-(length:--text-xl)" />
          </div>
          <div className="space-y-1.5">
            <div className="flex justify-between">
              <TextBar className="w-12" />
              <TextBar className="w-20" />
            </div>
            <div className={`h-1.5 ${fill}`} />
          </div>
          <TextBar className="w-3/5" />
        </div>
      )}
      <div className="space-y-2.5 not-first:border-t not-first:border-border not-first:pt-4">
        <div className="font-medium text-text-secondary">运行环境</div>
        <div className={environmentGrid}>
          {['uptime', 'processes', 'lastSeen', 'ip'].map((slot) => (
            <div key={slot} className="space-y-0.5">
              <TextBar className="w-18" />
              <TextBar className={slot === 'uptime' ? 'w-16' : 'w-10'} />
            </div>
          ))}
        </div>
      </div>
    </div>
  );
}

function ObservationSkeleton() {
  const segments =
    'flex h-(--control-height-md) items-center justify-around rounded-full border border-border bg-surface-muted text-(length:--text-sm)';
  return (
    <div className="space-y-4">
      <div className={observationToolbar}>
        <div className="flex min-w-0 flex-wrap items-center gap-2 max-sm:w-full sm:gap-3">
          <div className="v-card-title max-sm:mr-auto">数据观测</div>
          <div className={`${segments} w-28 max-sm:rounded-(--radius-control) sm:w-100`}>
            <TextBar className="w-8" />
            {statusHistoryRanges.map((range) => (
              <TextBar key={range} className="w-10 max-sm:hidden" />
            ))}
          </div>
          <div className="max-sm:w-full">
            <TextBar className="w-18 text-(length:--text-xs)" />
          </div>
        </div>
        <div className={`${segments} w-full sm:w-61`}>
          <TextBar className="w-7" />
          <TextBar className="w-16" />
          <TextBar className="w-14" />
        </div>
      </div>
      <div className="v-card space-y-4">
        <div className="flex h-(--control-height-md) items-center justify-between">
          <div className="v-card-title">线路质量</div>
          <div className={`${segments} w-32`}>
            <TextBar className="w-7" />
            <TextBar className="w-10" />
          </div>
        </div>
        {['first', 'second', 'third'].map((slot) => (
          <div key={slot} className="grid grid-cols-2 gap-4 py-2 text-(length:--text-sm)">
            <TextBar className="w-16" />
            <TextBar className="ml-auto w-10" />
            <div className={`h-4 ${fill}`} />
            <div className={`h-4 ${fill}`} />
          </div>
        ))}
      </div>
    </div>
  );
}

export default function NodeStatusDetailSkeleton({
  cached,
}: {
  cached?: { showBilling: boolean; showMeter: boolean };
}) {
  return (
    <StatusSkeleton
      label={cached ? '正在读取节点观测数据' : '正在读取节点状态'}
      className={detailLayout}
    >
      {!cached && <TelemetrySkeleton />}
      <div className="grid grid-cols-3 justify-items-center border-b border-border sm:hidden">
        {['overview', 'traffic', 'observation'].map((slot) => (
          <div key={slot} className="flex h-(--control-height-md) items-center">
            <TextBar className="w-14 text-(length:--text-sm)" />
          </div>
        ))}
      </div>
      <div className={workspaceGrid}>
        <TrafficSkeleton showMeter={cached?.showMeter ?? true} />
        <AssetSkeleton showBilling={cached?.showBilling} />
      </div>
      <ObservationSkeleton />
    </StatusSkeleton>
  );
}

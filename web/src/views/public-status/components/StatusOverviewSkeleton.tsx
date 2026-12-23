import {
  bandwidthRates,
  bandwidthValue,
  countryBar,
  filterToolbar,
  nodeCard,
  nodeGrid,
  overviewLayout,
  resourceGrid,
  summaryCard,
  summaryGrid,
  summaryValue,
  trafficGrid,
} from './overview-layout';
import PublicStatusTable from './PublicStatusTable';
import { fill, StatusSkeleton, TextBar } from './StatusSkeleton';

const summarySlots = [
  { item: 'online', value: 'w-5', unit: 'w-8' },
  { item: 'bandwidth', value: 'w-20', unit: 'w-8' },
  { item: 'traffic', value: 'w-20', unit: 'w-5' },
  { item: 'billing', value: 'w-28' },
];

function SummarySkeleton() {
  return (
    <div className={summaryGrid(true)}>
      {summarySlots.map(({ item, value, unit }) => (
        <div key={item} className={`${summaryCard} @container text-(length:--text-xs)`}>
          <TextBar className="w-12" />
          <div
            className={
              item === 'bandwidth'
                ? `flex gap-1 ${bandwidthValue}`
                : `flex flex-wrap gap-x-2 ${item === 'online' ? 'text-(length:--text-2xl) leading-tight' : summaryValue}`
            }
          >
            <TextBar className={value} />
            {unit && (
              <div className="flex h-[1lh] items-end">
                <TextBar className={`${unit} text-(length:--text-sm)`} />
              </div>
            )}
          </div>
          {item === 'online' ? (
            <div className={`mt-auto h-1.5 ${fill}`} />
          ) : item === 'bandwidth' ? (
            <div className={bandwidthRates}>
              <TextBar className="w-19" />
              <TextBar className="w-19" />
            </div>
          ) : (
            <div className="flex flex-wrap items-end justify-between gap-1">
              {item === 'billing' ? (
                <TextBar className="w-26 max-w-full @min-[10rem]:w-32" />
              ) : (
                <div className="flex flex-wrap gap-x-2">
                  {['up', 'down'].map((direction) => (
                    <TextBar key={direction} className="w-13 sm:w-21" />
                  ))}
                </div>
              )}
              <TextBar className="ml-auto w-6" />
            </div>
          )}
        </div>
      ))}
    </div>
  );
}

function CountrySkeleton({ table }: { table: boolean }) {
  return (
    <div
      className={
        table ? 'flex flex-wrap items-center gap-1 max-sm:hidden' : `${countryBar} max-sm:hidden`
      }
    >
      {[1, 2, 3, 4].map((slot) => (
        <div key={slot} className="flex h-(--control-height-sm) items-center gap-2 px-3">
          <span className={`h-4 w-5 ${fill}`} />
          <TextBar className="w-12" />
        </div>
      ))}
    </div>
  );
}

function FiltersSkeleton({ table }: { table: boolean }) {
  const control =
    'flex h-(--control-height-md) items-center gap-2 rounded-(--radius-control) border border-border bg-surface-raised px-3';
  return (
    <div className="space-y-2 sm:space-y-3">
      <div className={filterToolbar}>
        <div className="flex min-w-0 gap-2">
          <div className={`${control} flex-1 sm:w-52 sm:flex-none lg:w-56`}>
            <span className={`size-4 ${fill}`} />
            <TextBar className="w-2/3" />
          </div>
          <div className={`${control} w-19 sm:w-35.5`}>
            <TextBar className="w-full" />
          </div>
        </div>
        <div className="flex items-center justify-between gap-2">
          <div className={`${control} w-21 sm:w-40`}>
            <TextBar className="w-16" />
          </div>
          <div className="flex h-(--control-height-md) w-37 items-center justify-between rounded-full border border-border bg-surface-muted px-4">
            <TextBar className="w-8" />
            <TextBar className="w-14" />
          </div>
        </div>
      </div>
      {!table && <CountrySkeleton table={false} />}
    </div>
  );
}

function NodeSkeleton({ className = '' }: { className?: string }) {
  return (
    <div className={`${nodeCard} border-border bg-surface ${className}`}>
      <div className="space-y-2">
        <div className="flex items-center gap-2 text-base">
          <span className={`h-4 w-5 ${fill}`} />
          <TextBar className="w-1/4" />
          <span className={`mr-3 ml-auto size-4 ${fill}`} />
        </div>
        <div className="flex h-5 items-center gap-1.5">
          <span className={`h-4 w-8 ${fill}`} />
          <span className={`h-4 w-8 ${fill}`} />
        </div>
      </div>
      <div className={resourceGrid}>
        {['cpu', 'memory', 'disk', 'load'].map((metric) => (
          <div key={metric} className="space-y-1">
            <div className="flex items-center justify-between">
              <TextBar className="w-11 text-(length:--text-xs)" />
              <TextBar className="w-9" />
            </div>
            <TextBar className={`text-(length:--text-xs) ${metric === 'cpu' ? 'w-8' : 'w-3/5'}`} />
            <div className={`h-2 ${fill}`} />
          </div>
        ))}
      </div>
      <div className={trafficGrid}>
        {['up', 'down'].map((direction) => (
          <div key={direction} className="row-span-3 grid grid-rows-subgrid gap-y-2">
            <div className="flex flex-wrap items-center justify-between gap-1">
              <TextBar className="w-11" />
              <TextBar className="ml-auto w-22 text-(length:--text-xl) leading-none" />
            </div>
            <div className="flex items-center gap-2">
              <div className={`h-1.5 flex-1 ${fill}`} />
              <TextBar className="w-6" />
            </div>
            <div className="flex justify-between">
              <TextBar className="w-10" />
              <TextBar className="w-14" />
            </div>
          </div>
        ))}
      </div>
      <div className="space-y-2 border-t border-border pt-3 text-(length:--text-xs)">
        <div className="flex justify-between">
          <TextBar className="w-1/3" />
          <TextBar className="w-1/4" />
        </div>
        <div className={`h-2 ${fill}`} />
      </div>
      <div className="grid gap-1 border-t border-border py-3">
        {[1, 2, 3].map((slot) => (
          <div
            key={slot}
            className="grid grid-cols-2 grid-rows-[auto_2.5rem] items-center gap-x-4 sm:grid-rows-[auto_1.5rem]"
          >
            <div className="flex justify-between">
              <TextBar className="w-8" />
              <TextBar className="w-12" />
            </div>
            <TextBar className="ml-auto w-11" />
            <div className={`h-2.5 ${fill}`} />
            <div className={`h-2.5 ${fill}`} />
          </div>
        ))}
      </div>
      <div className="space-y-3 text-base">
        <div className="flex justify-between">
          <TextBar className="w-1/3" />
          <TextBar className="w-1/3" />
        </div>
        <TextBar className="w-28" />
      </div>
    </div>
  );
}

export default function StatusOverviewSkeleton({ table, now }: { table: boolean; now: number }) {
  return (
    <StatusSkeleton label="正在读取节点状态" className={overviewLayout}>
      <SummarySkeleton />
      <FiltersSkeleton table={table} />
      {table ? (
        <PublicStatusTable
          nodes={[]}
          showBilling
          now={now}
          loading
          toolbarStart={<CountrySkeleton table />}
        />
      ) : (
        <div className={nodeGrid}>
          <NodeSkeleton />
          <NodeSkeleton className="max-md:hidden" />
          <NodeSkeleton className="max-lg:hidden" />
          <NodeSkeleton className="max-2xl:hidden" />
        </div>
      )}
    </StatusSkeleton>
  );
}

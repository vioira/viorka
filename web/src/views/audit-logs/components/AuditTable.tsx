import { Eye } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { useLocation, useSearchParams } from 'react-router';
import type { AuditRecord } from '@/api/audit';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { CountryFlag } from '@/components/country-flag';
import DataTable, { type DataColumn } from '@/components/data-table';
import type { EmptyStatesProps } from '@/components/empty-states';

function AuditSource({ record }: { record: AuditRecord }) {
  return (
    <div className="min-w-0 space-y-1 wrap-anywhere">
      <span className="block font-mono tabular-nums">{record.ip}</span>
      {record.region && (
        <span className="block text-(length:--text-xs) text-text-secondary">
          <CountryFlag code={record.countryCode} className="mr-1" />
          {record.region}
        </span>
      )}
    </div>
  );
}

function LocalTime({ value }: { value: string }) {
  const [label, setLabel] = useState(value);
  useEffect(() => {
    setLabel(new Date(value).toLocaleString('zh-CN', { hour12: false }));
  }, [value]);
  return (
    <time dateTime={value} className="tabular-nums" title={value}>
      {label}
    </time>
  );
}

export default function AuditTable({
  records,
  error,
  emptyMessage,
  onRetry,
  loaded,
  loading,
  emptyState,
}: {
  records: AuditRecord[];
  loaded: boolean;
  loading: boolean;
  emptyState?: Omit<EmptyStatesProps, 'title'>;
  error: string;
  emptyMessage: string;
  onRetry: () => void;
}) {
  const location = useLocation();
  const [params, setParams] = useSearchParams();
  const selected = records.find((row) => row.id === params.get('record'));
  function select(id?: string) {
    const updated = new URLSearchParams(params);
    if (id) updated.set('record', id);
    else updated.delete('record');
    void setParams(updated, { replace: true, preventScrollReset: true, state: location.state });
  }
  const trigger = useRef<HTMLButtonElement | null>(null);
  const columns: DataColumn<AuditRecord>[] = [
    {
      key: 'time',
      label: '时间',
      width: 192,
      mobileRole: 'subtitle',
      render: (_, row) => (
        <span className="whitespace-nowrap text-text-secondary">
          <LocalTime value={row.time} />
        </span>
      ),
    },
    {
      key: 'action',
      label: '操作',
      width: 208,
      mobileRole: 'title',
      render: (_, row) => (
        <div className="min-w-0 flex flex-wrap items-center">
          <p className="max-w-full truncate font-medium sm:max-w-48" title={row.action}>
            {row.action}
          </p>
          <span className="mx-1">/</span>
          <p className="text-(length:--text-xs) text-text-secondary">
            {row.kind === 'user' ? '用户操作' : '系统事件'}
          </p>
        </div>
      ),
    },
    {
      key: 'actor',
      label: '操作者',
      width: 160,
      render: (_, row) => (
        <span className="block max-w-full truncate sm:max-w-36" title={row.actor}>
          {row.actor}
        </span>
      ),
    },
    {
      key: 'target',
      label: '对象',
      width: 240,
      mobileRole: 'wide',
      render: (_, row) => (
        <span
          className="block max-w-full text-text-secondary wrap-anywhere sm:max-w-56 sm:truncate"
          title={row.target}
        >
          {row.target || '未记录'}
        </span>
      ),
    },
    {
      key: 'ip',
      label: '来源 IP',
      width: 192,
      mobileRole: 'wide',
      render: (_, row) => <AuditSource record={row} />,
    },
    {
      key: 'details',
      label: '详情',
      width: 104,
      sortable: false,
      mobileRole: 'actions',
      render: (_, row) => (
        <Button
          size="sm"
          variant="secondary"
          aria-label={`查看审计记录：${row.action}，${row.actor}`}
          onClick={(event) => {
            trigger.current = event.currentTarget;
            select(row.id);
          }}
        >
          <Eye size={16} aria-hidden="true" />
          详情
        </Button>
      ),
    },
  ];
  return (
    <>
      <DataTable
        loaded={loaded}
        loading={loading}
        emptyState={emptyState}
        rows={records}
        columns={columns}
        rowKey="id"
        defaultSort={{ key: 'time', direction: 'desc' }}
        caption="审计日志"
        error={error}
        onRetry={onRetry}
        emptyMessage={emptyMessage}
      />
      <Drawer
        open={Boolean(selected)}
        onOpenChange={(open) => {
          if (!open) select();
        }}
      >
        <DrawerContent
          title="审计记录详情"
          description="操作记录用于追溯，不代表异步任务已执行成功。"
          onCloseAutoFocus={(event) => {
            event.preventDefault();
            trigger.current?.focus();
          }}
        >
          {selected && (
            <div className="space-y-6">
              <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-4 gap-y-4">
                {[
                  ['记录 ID', selected.id],
                  ['类型', selected.kind === 'user' ? '用户操作' : '系统事件'],
                  ['操作', selected.action],
                  ['操作者', selected.actor],
                  ['对象', selected.target || '未记录'],
                ].map(([label, value]) => (
                  <div key={label} className="contents">
                    <dt className="text-text-secondary">{label}</dt>
                    <dd className="min-w-0 select-text whitespace-pre-wrap wrap-anywhere">
                      {value}
                    </dd>
                  </div>
                ))}
                <dt className="text-text-secondary">来源 IP</dt>
                <dd className="min-w-0 select-text">
                  <AuditSource record={selected} />
                </dd>
                <dt className="text-text-secondary">本地时间</dt>
                <dd className="wrap-anywhere">
                  <LocalTime value={selected.time} />
                </dd>
                <dt className="text-text-secondary">UTC 时间</dt>
                <dd className="select-text wrap-anywhere font-mono">{selected.time}</dd>
              </dl>
              <CopyButton
                label="复制审计记录"
                value={[
                  `记录 ID：${selected.id}`,
                  `类型：${selected.kind === 'user' ? '用户操作' : '系统事件'}`,
                  `操作：${selected.action}`,
                  `操作者：${selected.actor}`,
                  `对象：${selected.target || '未记录'}`,
                  `来源 IP：${selected.ip}`,
                  ...(selected.region ? [`归属地：${selected.region}`] : []),
                  `时间（UTC）：${selected.time}`,
                ].join('\n')}
              />
            </div>
          )}
        </DrawerContent>
      </Drawer>
    </>
  );
}

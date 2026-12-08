import type { RecoveryChange } from '@/api/subscriptions';
import DataTable, { type DataColumn } from '@/components/data-table';

type RecoveryChangeRow = RecoveryChange & { id: string } & Record<string, unknown>;

const columns: DataColumn<RecoveryChangeRow>[] = [
  {
    key: 'resource',
    label: '对象',
    sortable: false,
    render: (value) => (
      <span className="font-medium text-foreground wrap-anywhere">{String(value)}</span>
    ),
  },
  {
    key: 'field',
    label: '字段',
    sortable: false,
    mobileRole: 'subtitle',
    render: (value) => (
      <span className="font-mono text-(length:--text-xs) text-text-secondary wrap-anywhere">
        {String(value)}
      </span>
    ),
  },
  {
    key: 'before',
    label: '面板记录',
    sortable: false,
    mobileRole: 'wide',
    render: (value) => {
      const text = String(value);
      return (
        <span
          className={`whitespace-pre-wrap break-all font-mono text-(length:--text-xs) ${
            text ? 'text-text-secondary' : 'text-text-muted'
          }`}
        >
          {text || '未设置'}
        </span>
      );
    },
  },
  {
    key: 'after',
    label: '节点当前配置',
    sortable: false,
    mobileRole: 'wide',
    render: (value) => {
      const text = String(value);
      return (
        <span
          className={`whitespace-pre-wrap break-all font-mono text-(length:--text-xs) ${
            text ? 'font-medium text-accent' : 'text-text-muted'
          }`}
        >
          {text || '未设置'}
        </span>
      );
    },
  },
];

export default function RecoveryChanges({ changes }: { changes: RecoveryChange[] }) {
  const rows: RecoveryChangeRow[] = changes.map((change, index) => ({
    ...change,
    id: `${change.resource}:${change.field}:${index}`,
  }));

  return (
    <div className="min-w-0">
      <DataTable
        caption="配置差异"
        rows={rows}
        rowKey="id"
        loaded
        emptyMessage="没有字段变化"
        columns={columns}
      />
    </div>
  );
}

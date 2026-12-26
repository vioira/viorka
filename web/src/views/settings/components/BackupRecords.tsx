import { Download, Trash2 } from 'lucide-react';
import { useState } from 'react';
import type { BackupList } from '@/api/settings';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import DataTable from '@/components/data-table';
import { formatBytes } from '@/utils/byte-units';
import { localBackupStatus, remoteBackupStatus } from './backup-status';

export default function BackupRecords({
  data,
  pending,
  loading,
  onDownload,
  onDelete,
}: {
  data: BackupList | null;
  pending: boolean;
  loading: boolean;
  onDownload: (id: string) => Promise<void>;
  onDelete: (id: string) => Promise<boolean>;
}) {
  const [deleting, setDeleting] = useState<string | null>(null);
  return (
    <section className="v-card" aria-label="备份记录">
      <h2 className="v-card-title mb-5">备份记录</h2>
      <DataTable
        rows={(data?.items ?? []).map((item) => ({ ...item }))}
        rowKey="id"
        caption="备份记录"
        loaded={data !== null}
        loading={loading}
        emptyMessage="暂无备份"
        columns={[
          {
            key: 'id',
            label: 'ID',
            sortable: false,
            mobileRole: 'subtitle',
            render: (_, row) => (
              <span
                title={row.id}
                className="block max-w-full truncate font-mono text-(length:--text-xs) sm:max-w-36"
              >
                {row.id}
              </span>
            ),
          },
          {
            key: 'status',
            label: '本地状态',
            sortable: false,
            mobileRole: 'wide',
            render: (_, row) => (
              <span className="block whitespace-normal sm:min-w-28 sm:max-w-52">
                {row.status === 'failed' ? '失败' : localBackupStatus(row)}
                {row.status === 'failed' && row.error_detail && (
                  <span className="block text-text-secondary">{row.error_detail}</span>
                )}
                {row.cleanup_warning && (
                  <span className="block text-text-secondary">{row.cleanup_warning}</span>
                )}
              </span>
            ),
          },
          {
            key: 'remote_status',
            label: 'S3 副本',
            sortable: false,
            mobileRole: 'wide',
            render: (_, row) => (
              <span className="block whitespace-normal sm:min-w-24 sm:max-w-52">
                {remoteBackupStatus(row)}
              </span>
            ),
          },
          {
            key: 'filename',
            label: '文件名',
            sortable: false,
            mobileRole: 'title',
            render: (_, row) => (
              <span title={row.filename} className="block max-w-full truncate sm:max-w-44">
                {row.filename}
              </span>
            ),
          },
          {
            key: 'size',
            label: '大小',
            numeric: true,
            sortable: false,
            render: (_, row) => (
              <span className="tabular-nums whitespace-nowrap">
                {formatBytes(row.size || undefined, '—')}
              </span>
            ),
          },
          {
            key: 'expires_at',
            label: '过期时间',
            sortable: false,
            render: (_, row) => (
              <span className="tabular-nums whitespace-nowrap">
                {row.expires_at
                  ? new Date(row.expires_at).toLocaleString()
                  : row.status === 'unreadable'
                    ? '未知'
                    : '不限天数'}
              </span>
            ),
          },
          {
            key: 'trigger',
            label: '触发方式',
            sortable: false,
            render: (_, row) =>
              row.trigger === 'manual' ? '手动' : row.trigger === 'scheduled' ? '计划' : '未知',
          },
          {
            key: 'created_at',
            label: '开始时间',
            sortable: false,
            render: (_, row) => (
              <span className="tabular-nums whitespace-nowrap">
                {new Date(row.created_at).toLocaleString()}
              </span>
            ),
          },
          {
            key: 'actions',
            label: '操作',
            sortable: false,
            mobileRole: 'actions',
            render: (_, row) => (
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  variant="secondary"
                  aria-label={`下载备份 ${row.id}`}
                  title="下载备份"
                  disabled={pending || row.status !== 'succeeded'}
                  onClick={() => onDownload(row.id)}
                >
                  <Download size={16} aria-hidden="true" />
                  下载
                </Button>
                <Dialog
                  open={deleting === row.id}
                  onOpenChange={(open) => {
                    if (!pending) setDeleting(open ? row.id : null);
                  }}
                >
                  <DialogTrigger asChild>
                    <Button
                      variant="danger"
                      aria-label={`删除备份 ${row.id}`}
                      title="删除备份"
                      disabled={
                        pending ||
                        !!data?.active_id ||
                        row.status === 'running' ||
                        row.status === 'unreadable' ||
                        row.id === data?.pending_restore
                      }
                    >
                      <Trash2 size={16} aria-hidden="true" />
                      删除
                    </Button>
                  </DialogTrigger>
                  <DialogContent
                    title="删除备份？"
                    description={`将删除 ${row.filename} 的本地文件和 S3 副本（如有），无法撤销。`}
                    footer={
                      <>
                        <DialogClose asChild>
                          <Button variant="secondary" disabled={pending}>
                            取消
                          </Button>
                        </DialogClose>
                        <Button
                          variant="danger"
                          loading={pending}
                          disabled={pending || !!data?.active_id}
                          onClick={async () => {
                            if (await onDelete(row.id)) setDeleting(null);
                          }}
                        >
                          <Trash2 size={16} aria-hidden="true" />
                          删除备份
                        </Button>
                      </>
                    }
                  />
                </Dialog>
              </div>
            ),
          },
        ]}
      />
    </section>
  );
}

import { Archive, ArchiveRestore, Ban } from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import { ApiError } from '@/api/client';
import {
  type BackupList,
  cancelRestore,
  createBackup,
  deleteBackup,
  downloadBackup,
  listBackups,
  restoreBackup,
} from '@/api/settings';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogClose, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { PasswordField } from '@/components/arc/password-field/password-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import Pagination from '@/components/pagination';
import { RefreshButton } from '@/components/refresh-button';
import { useServerEvent } from '@/hooks/realtime';
import { useLocalPage } from '@/hooks/use-local-page';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { formatBytes } from '@/utils/byte-units';
import BackupPolicyForm from './BackupPolicyForm';
import BackupRecords from './BackupRecords';
import { backupResult } from './backup-status';
import SettingsSection from './SettingsSection';
export default function BackupSettings() {
  const dialogFormId = useId();
  const { toast } = useToastStack();
  const session = useOutletContext<Session>();
  const admin = session.user.role === 'admin';
  const [data, setData] = useState<BackupList | null>(null);
  const [error, setError] = useToastFeedback('error');
  const [, setNotice] = useToastFeedback('success');
  const [pending, setPending] = useState(false);
  const [submitting, setSubmitting] = useState(false);
  const requestKey = useRef('');
  const submittedID = useRef('');
  const backupBusy = submitting || !!data?.active_id;
  const paging = useLocalPage(50);
  const { page, pageSize } = paging;
  const request = useRef<AbortController | null>(null);
  const [refreshing, setRefreshing] = useState(false);
  const busy = useRef(false);
  const [open, setOpen] = useState(false);
  const [selected, setSelected] = useState('');
  const [password, setPassword] = useState('');
  const reload = useCallback(async () => {
    request.current?.abort();
    const controller = new AbortController();
    request.current = controller;
    setRefreshing(true);
    try {
      const result = await listBackups(controller.signal, page, pageSize);
      if (controller.signal.aborted) return;
      setData(result);
      if (submittedID.current && result.active_id !== submittedID.current) {
        const item = result.items.find((row) => row.id === submittedID.current);
        const feedback = item && backupResult(item);
        if (feedback) {
          submittedID.current = '';
          toast({ id: 'backup-create', ...feedback });
        }
      }
    } catch (e) {
      if (!controller.signal.aborted)
        setError(e instanceof Error ? e.message : '无法加载备份，请重试。');
    } finally {
      if (!controller.signal.aborted) setRefreshing(false);
    }
  }, [setError, page, pageSize, toast]);
  useServerEvent(
    (event) => {
      if (
        admin &&
        (event.type === 'ready' ||
          (event.type === 'change' && event.change.kind === 'backup.updated'))
      ) {
        void reload();
      }
    },
    admin ? [{ kind: 'backup.updated', all: true }] : [],
  );
  useEffect(() => {
    if (!admin) return;
    void reload();
    return () => {
      request.current?.abort();
      request.current = null;
    };
  }, [admin, reload]);

  async function submit() {
    if (busy.current || backupBusy || !data) return;
    busy.current = true;
    setSubmitting(true);
    setError('');
    try {
      requestKey.current ||= crypto.randomUUID();
      const record = await createBackup(session, requestKey.current);
      requestKey.current = '';
      submittedID.current = record.id;
      toast({ id: 'backup-create', type: 'info', title: '备份任务已提交' });
      if (!request.current) return;
      if (record.status === 'running' || record.remote_status === 'uploading') {
        setData((previous) => previous && { ...previous, active_id: record.id });
      }
      if (page !== 1) paging.onPageChange(1);
      else void reload();
    } catch (e) {
      // A lost response can hide a committed submission. Reuse its key on retry.
      if (e instanceof ApiError && e.status && e.status < 500) requestKey.current = '';
      setError(e instanceof Error ? e.message : '无法提交备份，请重试。');
      if (request.current) void reload();
    } finally {
      busy.current = false;
      setSubmitting(false);
    }
  }

  async function run(
    action: () => Promise<unknown>,
    message: string,
    options: { refresh?: boolean } = {},
  ) {
    if (busy.current) return false;
    busy.current = true;
    setPending(true);
    setError('');
    setNotice('');
    try {
      await action();
      setNotice(message);
      setPassword('');
      setOpen(false);
      if (options.refresh !== false) await reload();
      return true;
    } catch (e) {
      setError(e instanceof Error ? e.message : '操作未完成，请重试。');
      await reload();
      return false;
    } finally {
      busy.current = false;
      setPending(false);
    }
  }

  return (
    <div className="min-w-0 space-y-4">
      <BackupPolicyForm backupBusy={backupBusy} />
      <SettingsSection
        title="备份与恢复"
        description="保存面板配置与账户信息的加密快照。恢复计划将在下次重启 Panel 时执行。"
      >
        <div className="flex flex-wrap gap-3">
          <RefreshButton
            label="刷新备份"
            loading={refreshing}
            disabled={!admin || pending}
            onClick={reload}
          />
          <Button
            variant="secondary"
            disabled={!admin || !data || pending || backupBusy}
            loading={submitting}
            onClick={submit}
          >
            <Archive size={16} aria-hidden="true" />
            {data?.active_id ? '备份进行中' : '立即备份'}
          </Button>
          <Dialog
            open={open}
            onOpenChange={(value) => {
              if (busy.current) return;
              setOpen(value);
              if (!value) {
                setPassword('');
                setSelected('');
              }
            }}
          >
            <DialogTrigger asChild>
              <Button
                variant="secondary"
                disabled={
                  !admin ||
                  pending ||
                  backupBusy ||
                  !!data?.pending_restore ||
                  !data?.items.some((item) => item.status === 'succeeded')
                }
              >
                <ArchiveRestore size={16} aria-hidden="true" />
                从备份恢复
              </Button>
            </DialogTrigger>
            <DialogContent
              title="从备份恢复？"
              description="恢复会替换当前数据库并使全部会话失效。确认后将在下一次重启 Panel 时执行，恢复前会保留当前数据库快照。"
              footer={
                <>
                  <DialogClose asChild>
                    <Button variant="secondary" disabled={pending} type="button">
                      取消
                    </Button>
                  </DialogClose>
                  <Button
                    type="submit"
                    variant="danger"
                    disabled={
                      !selected ||
                      pending ||
                      backupBusy ||
                      !!data?.pending_restore ||
                      !data?.items.some(
                        (item) => item.id === selected && item.status === 'succeeded',
                      )
                    }
                    loading={pending}
                    form={dialogFormId}
                  >
                    <ArchiveRestore size={16} aria-hidden="true" />
                    确认恢复
                  </Button>
                </>
              }
            >
              <form
                id={dialogFormId}
                className="space-y-4"
                onSubmit={(event) => {
                  event.preventDefault();
                  void run(
                    () => restoreBackup(session, selected, password),
                    '恢复计划已保存。请重启 Panel，随后使用备份中的账号重新登录。',
                  );
                }}
              >
                <div
                  className="max-h-56 space-y-2 overflow-y-auto"
                  role="group"
                  aria-label="选择备份"
                >
                  {data?.items
                    .filter((item) => item.status === 'succeeded')
                    .map((item) => (
                      <Button
                        key={item.id}
                        variant={selected === item.id ? 'primary' : 'secondary'}
                        aria-pressed={selected === item.id}
                        className="w-full"
                        type="button"
                        disabled={pending}
                        onClick={() => setSelected(item.id)}
                      >
                        {new Date(item.created_at).toLocaleString('zh-CN')} (
                        {formatBytes(item.size)})
                      </Button>
                    ))}
                  {data && !data.items.some((item) => item.status === 'succeeded') && (
                    <EmptyStates
                      headingLevel={3}
                      title="当前列表暂无可恢复备份"
                      description="可前往其他页查找备份，或创建新备份。"
                    />
                  )}
                </div>
                <PasswordField
                  disabled={pending}
                  label="当前密码"
                  messages={{ showPassword: '显示密码', hidePassword: '隐藏密码' }}
                  autoComplete="current-password"
                  required
                  value={password}
                  onChange={(event) => setPassword(event.target.value)}
                />
              </form>
            </DialogContent>
          </Dialog>
        </div>
        {data?.pending_restore && (
          <div className="space-y-2">
            <p role="status">有一个恢复计划等待重启。重启前可取消。</p>
            <Button
              variant="secondary"
              disabled={pending || backupBusy}
              onClick={() => run(() => cancelRestore(session), '恢复计划已取消。')}
            >
              <Ban size={16} aria-hidden="true" />
              取消恢复计划
            </Button>
          </div>
        )}
      </SettingsSection>
      {admin && (
        <BackupRecords
          data={data}
          pending={pending || submitting}
          loading={refreshing || (!data && !error)}
          onDownload={async (id) => {
            await run(() => downloadBackup(id), '已请求下载，请在浏览器中查看进度。', {
              refresh: false,
            });
          }}
          onDelete={(id) => run(() => deleteBackup(session, id), '备份已删除。')}
        />
      )}
      {admin && data && (
        <Pagination
          label="备份记录分页"
          {...paging}
          total={data.total}
          busy={pending || submitting || refreshing}
          maxPageSize={100}
        />
      )}
    </div>
  );
}

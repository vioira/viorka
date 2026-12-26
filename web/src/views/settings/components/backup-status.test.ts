import { expect, it } from 'vitest';
import type { Backup } from '@/api/settings';
import { backupResult, localBackupStatus, remoteBackupStatus } from './backup-status';

const record: Backup = {
  id: 'one',
  filename: 'one.backup',
  created_at: '2026-12-26T08:19:46Z',
  status: 'running',
  trigger: 'manual',
  size: 0,
  expires_at: null,
};

it.each([
  ['exporting', '正在导出'],
  ['encrypting', '正在加密'],
  ['verifying', '正在校验'],
  [undefined, '执行中'],
] as const)('keeps %s in progress until a verified local copy exists', (phase, label) => {
  const item = { ...record, phase };
  expect(localBackupStatus(item)).toBe(label);
  expect(remoteBackupStatus(item)).toBe('—');
  expect(backupResult(item)).toBeUndefined();
});

it('shows local failure in the local column even for legacy records', () => {
  const item: Backup = { ...record, status: 'failed', error_detail: '本地快照创建失败' };
  expect(localBackupStatus(item)).toBe(item.error_detail);
  expect(remoteBackupStatus(item)).toBe('—');
  expect(backupResult(item)).toMatchObject({ type: 'error', description: item.error_detail });
});

it('keeps the local copy available while the upload is pending or unconfirmed', () => {
  const local: Backup = { ...record, status: 'succeeded', size: 1024, remote_status: 'uploading' };
  expect(localBackupStatus(local)).toBe('成功');
  expect(remoteBackupStatus(local)).toBe('上传中');
  expect(backupResult(local)).toBeUndefined();
  for (const remote_status of ['unknown', 'failed'] as const) {
    const item = { ...local, remote_status, error_detail: '请检查 S3 副本' };
    expect(localBackupStatus(item)).toBe('成功');
    expect(remoteBackupStatus(item)).toBe(item.error_detail);
    expect(backupResult(item)).toMatchObject({ type: 'warning', description: item.error_detail });
  }
  const completed: Backup = { ...local, remote_status: 'succeeded', phase: 'completed' };
  expect(backupResult(completed)?.type).toBe('success');
  expect(backupResult({ ...completed, cleanup_warning: '旧备份清理未完成' })).toMatchObject({
    type: 'warning',
    description: '旧备份清理未完成',
  });
});

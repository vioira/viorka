import type { Backup } from '@/api/settings';

export function localBackupStatus(item: Backup) {
  if (item.status === 'unreadable') return item.error_detail || '记录无法读取';
  if (item.status === 'failed') return item.error_detail || '备份失败';
  if (item.status === 'succeeded') return '成功';
  switch (item.phase) {
    case 'exporting':
      return '正在导出';
    case 'encrypting':
      return '正在加密';
    case 'verifying':
      return '正在校验';
    default:
      return '执行中';
  }
}

export function remoteBackupStatus(item: Backup) {
  if (item.status === 'unreadable') return '未知';
  switch (item.remote_status) {
    case 'succeeded':
      return '已上传';
    case 'uploading':
      return '上传中';
    case 'failed':
      return item.error_detail || '上传失败';
    case 'unknown':
      return item.error_detail || '待确认';
    default:
      return '—';
  }
}

// Only a terminal record for the submission in this view can finish its toast.
export function backupResult(item: Backup) {
  if (item.status === 'running' || item.remote_status === 'uploading') return;
  if (item.status !== 'succeeded') {
    return { type: 'error', title: '无法完成备份', description: localBackupStatus(item) } as const;
  }
  const problems = [
    item.remote_status === 'failed' || item.remote_status === 'unknown'
      ? remoteBackupStatus(item)
      : undefined,
    item.cleanup_warning,
  ].filter(Boolean);
  if (problems.length) {
    return { type: 'warning', title: '本地备份已保存', description: problems.join('。') } as const;
  }
  return {
    type: 'success',
    title: item.remote_status === 'succeeded' ? '本地备份和 S3 副本已保存' : '本地备份已保存',
  } as const;
}

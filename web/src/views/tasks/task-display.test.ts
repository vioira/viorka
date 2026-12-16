import { expect, it } from 'vitest';
import type { TaskRecord } from '@/api/tasks';
import { inspectedEngineStatus, taskDuration, taskFinished, taskNote } from './task-display';

const task = {
  state: 'queued',
  created_at: '2026-10-31T00:00:00Z',
  updated_at: '2026-10-31T00:01:05Z',
  error_code: '',
} as TaskRecord;
it('does not confuse dispatch or acknowledgement with completion', () => {
  for (const state of ['queued', 'dispatched', 'accepted', 'running']) {
    expect(taskFinished({ ...task, state })).toBe(false);
    expect(taskDuration({ ...task, state })).toBe('尚未结束');
  }
  expect(taskDuration({ ...task, state: 'succeeded' })).toBe('1 分 5 秒');
  expect(taskNote({ ...task, state: 'accepted' })).toContain('等待最终结果');
});
it('reports the observed engine state only for a matching inspection result', () => {
  const result = {
    task_id: 'inspect',
    attempt: 1,
    state: 'succeeded',
    engine: { name: 'xray', status: 'stopped' },
  };
  const detail = {
    ...task,
    id: 'inspect',
    operation: 'engine.inspect',
    state: 'succeeded',
    attempt: 1,
    result,
  };
  expect(inspectedEngineStatus(detail)).toBe('xray，已停止');
  expect(inspectedEngineStatus({ ...detail, attempt: 2 })).toBeUndefined();
  expect(inspectedEngineStatus({ ...detail, operation: 'engine.stop' })).toBeUndefined();
  expect(inspectedEngineStatus({ ...detail, state: 'failed' })).toBeUndefined();
});
it('explains scheduler expiry without inventing an Agent failure', () => {
  expect(taskNote({ ...task, state: 'failed', error_code: 'deadline_exceeded' })).toContain(
    '截止时间',
  );
  expect(taskNote({ ...task, state: 'failed', error_code: 'unknown' })).toContain('查看详情');
  expect(taskFinished({ ...task, state: 'cancelled' })).toBe(true);
});
it.each([
  ['engine_profile_mismatch', '单引擎模式'],
  ['engine_unavailable', '引擎管理能力'],
])('explains %s both while waiting and on expiry', (code, reason) => {
  expect(taskNote({ ...task, blocked_reason: code })).toContain(reason);
  const expired = taskNote({ ...task, state: 'failed', error_code: code });
  expect(expired).toContain(reason);
  expect(expired).toContain('未派发');
});
it('shows the actual phase and failure details', () => {
  expect(
    taskNote({
      state: 'failed',
      error_code: 'engine_download_failed',
      diagnostic: {
        stage: 'download',
        message: '下载服务器返回错误状态',
        interrupted: false,
        http_status: 403,
      },
    }),
  ).toBe('下载安装包：下载服务器返回错误状态（HTTP 403）');
  expect(
    taskNote({
      state: 'failed',
      error_code: 'engine_result_unknown',
      diagnostic: {
        stage: 'extract',
        message: '上次执行异常中断',
        interrupted: true,
      },
    }),
  ).toBe('解压安装包：上次执行异常中断');
});

it('explains an Agent download failure and distinguishes rollback from a download error', () => {
  const diagnostic = { stage: 'download_binary', reason: 'http', http_status: 502 };
  const failure = taskNote({
    state: 'failed',
    error_code: 'update_failed',
    update_diagnostic: diagnostic,
  });
  expect(failure).toContain('下载更新包');
  expect(failure).toContain('HTTP 502');
  expect(failure).not.toContain('恢复旧版');
  expect(
    taskNote({
      state: 'failed',
      error_code: 'update_rolled_back',
      update_diagnostic: { stage: 'activate', reason: 'start' },
    }),
  ).toContain('已恢复旧版 Agent');
});

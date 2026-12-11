import { afterEach, describe, expect, it, vi } from 'vitest';
import { browserOperation } from './browser-operations';
import { installApiTransport } from './client';
import {
  type CleanupPolicy,
  getCleanup,
  previewCleanup,
  saveCleanup,
  validCleanupPolicy,
} from './history-cleanup';

const p: CleanupPolicy = {
  revision: 1,
  enabled: true,
  retention_days: 90,
  keep_count: 0,
  frequency: 'hourly',
  hour_utc: 0,
  kinds: ['node.inspect'],
  states: ['succeeded'],
};
const signal = new AbortController().signal;
let restore = () => {};
afterEach(() => restore());
describe('history cleanup', () => {
  it('sends the unsaved count floor and scope to preview without saving', async () => {
    const response = { cutoff: '2026-09-12T03:00:00Z', expired: 520, eligible: 8 };
    const transport = vi.fn().mockResolvedValue(response);
    restore = installApiTransport(transport);
    const draft = { ...p, keep_count: 512 };
    await expect(previewCleanup('tasks', draft, 'csrf', signal)).resolves.toEqual(response);
    expect(transport.mock.calls).toHaveLength(1);
    expect(transport.mock.calls[0].slice(0, 2)).toEqual([
      'previewCleanupPolicy',
      { id: 'tasks', query: {}, body: draft },
    ]);
    expect(browserOperation('PUT', '/settings/cleanup/audit-logs')).toEqual({
      method: 'saveCleanupPolicy',
      id: 'audit-logs',
    });
  });
  it('checks bounds and scope-specific options before enabling actions', () => {
    expect(validCleanupPolicy('tasks', p)).toBe(true);
    for (const edit of [
      { keep_count: -1 },
      { keep_count: NaN },
      { retention_days: 0 },
      { states: ['running'] },
      { kinds: ['engine.apply'] },
      { hour_utc: 24 },
      { kinds: [] },
    ]) {
      expect(validCleanupPolicy('tasks', { ...p, ...edit })).toBe(false);
    }
    expect(validCleanupPolicy('audit-logs', p)).toBe(false);
    expect(
      validCleanupPolicy('audit-logs', { ...p, kinds: ['system', 'user'], states: undefined }),
    ).toBe(true);
  });
  it('rejects incomplete status and impossible counts', async () => {
    const transport = vi
      .fn()
      .mockResolvedValueOnce({})
      .mockResolvedValueOnce({ policy: p, last_result: 'never', last_deleted: 0 })
      .mockResolvedValueOnce({ cutoff: '2026-09-12T03:00:00Z', expired: 5, eligible: 6 });
    restore = installApiTransport(transport);
    await expect(getCleanup('tasks', signal)).rejects.toThrow('清理策略响应无效');
    await expect(saveCleanup('tasks', p, 'csrf', signal)).rejects.toThrow('清理策略响应无效');
    await expect(previewCleanup('tasks', p, 'csrf', signal)).rejects.toThrow('清理预览响应无效');
  });
});

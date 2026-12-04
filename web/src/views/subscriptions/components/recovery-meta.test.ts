import { describe, expect, it } from 'vitest';
import type { RecoveryService, RecoveryStatus } from '@/api/subscriptions';
import {
  buildRecoverySteps,
  classifyRecoveryLens,
  filterRecoveries,
  findNextPendingEngine,
  recoveryQueueHint,
  recoveryStage,
  sortRecoveryServices,
  summarizeRecoveries,
} from './recovery-meta';

function makeService(overrides: Partial<RecoveryService> = {}): RecoveryService {
  return {
    id: 'svc-1',
    name: 'HK-Vision',
    listen_port: 8443,
    public_host: 'hk.example.net',
    public_port: 443,
    change: 'unchanged',
    credentials_changed: false,
    confirmed: false,
    enabled: true,
    ...overrides,
  };
}

function makeRecovery(overrides: Partial<RecoveryStatus> = {}): RecoveryStatus {
  return {
    changes: [],
    engine_id: 'eng-1',
    engine_name: 'xray',
    node_id: 'node-1',
    node_name: 'HK-Edge-01',
    node_public_host: 'hk.example.net',
    node_state: 'online',
    runtime_status: 'running',
    state: 'matched',
    task_id: '',
    task_state: 'succeeded',
    error_code: '',
    observed_revision: 3,
    draft_needs_review: false,
    services: [makeService({ confirmed: true })],
    ...overrides,
  };
}

describe('recovery-meta helpers', () => {
  it('classifies and summarizes recovery stages accurately', () => {
    const items: RecoveryStatus[] = [
      makeRecovery({ engine_id: 'e-pending', state: 'pending', task_state: '' }),
      makeRecovery({
        engine_id: 'e-mismatch',
        state: 'mismatch',
        changes: [{ resource: '分流', field: '默认出口', before: 'direct', after: 'exit-1' }],
      }),
      makeRecovery({
        engine_id: 'e-confirm',
        state: 'matched',
        services: [makeService({ confirmed: false })],
      }),
      makeRecovery({
        engine_id: 'e-orphan',
        state: 'matched',
        orphan_scan_state: 'ready',
        orphan_count: 2,
      }),
      makeRecovery({ engine_id: 'e-done', state: 'matched' }),
    ];

    expect(classifyRecoveryLens(items[0])).toBe('needs_check');
    expect(classifyRecoveryLens(items[1])).toBe('needs_check');
    expect(classifyRecoveryLens(items[2])).toBe('needs_confirm');
    expect(classifyRecoveryLens(items[3])).toBe('needs_confirm');
    expect(classifyRecoveryLens(items[4])).toBe('completed');

    expect(summarizeRecoveries(items)).toEqual({
      total: 5,
      needsCheck: 2,
      needsConfirm: 2,
      completed: 1,
    });
  });

  it('filters recoveries by lens and node/engine keyword', () => {
    const items = [
      makeRecovery({
        engine_id: 'e1',
        node_name: 'JP-Tokyo-01',
        engine_name: 'sing-box',
        state: 'pending',
        task_state: '',
      }),
      makeRecovery({
        engine_id: 'e2',
        node_name: 'HK-Edge-02',
        engine_name: 'xray',
        state: 'matched',
      }),
    ];

    expect(filterRecoveries(items, 'all', 'tokyo').map((i) => i.engine_id)).toEqual(['e1']);
    expect(filterRecoveries(items, 'all', 'XRAY').map((i) => i.engine_id)).toEqual(['e2']);
    expect(filterRecoveries(items, 'needs_check', '').map((i) => i.engine_id)).toEqual(['e1']);
    expect(filterRecoveries(items, 'completed', '').map((i) => i.engine_id)).toEqual(['e2']);
  });

  it('finds the next pending engine in circular queue order', () => {
    const items = [
      makeRecovery({ engine_id: 'e1', state: 'pending', task_state: '' }),
      makeRecovery({ engine_id: 'e2', state: 'matched' }),
      makeRecovery({
        engine_id: 'e3',
        state: 'matched',
        services: [makeService({ confirmed: false })],
      }),
    ];

    expect(findNextPendingEngine(items, 'e2')?.engine_id).toBe('e3');
    expect(findNextPendingEngine(items, 'e3')?.engine_id).toBe('e1');
    expect(findNextPendingEngine([makeRecovery({ engine_id: 'only' })], 'only')).toBeNull();
  });

  it('sorts confirmable unconfirmed services ahead of confirmed and disabled/removed ones', () => {
    const sorted = sortRecoveryServices([
      makeService({ id: 'removed', change: 'removed', confirmed: false }),
      makeService({ id: 'confirmed', confirmed: true }),
      makeService({ id: 'disabled', enabled: false, confirmed: false }),
      makeService({ id: 'pending', confirmed: false }),
    ]);

    expect(sorted.map((s) => s.id)).toEqual(['pending', 'confirmed', 'removed', 'disabled']);
  });

  it('builds 2 steps without orphan scan and 3 steps when orphan scan is active', () => {
    const twoSteps = buildRecoverySteps(
      makeRecovery({
        state: 'matched',
        services: [
          makeService({ confirmed: false }),
          makeService({ id: 'svc-2', confirmed: true }),
        ],
      }),
    );
    expect(twoSteps.map((s) => `${s.index}:${s.key}:${s.statusLabel}`)).toEqual([
      '1:config:已一致',
      '2:endpoints:1 / 2 待确认',
    ]);

    const threeSteps = buildRecoverySteps(
      makeRecovery({
        state: 'matched',
        orphan_scan_state: 'ready',
        orphan_count: 3,
      }),
    );
    expect(threeSteps.map((s) => `${s.index}:${s.key}:${s.statusLabel}`)).toEqual([
      '1:config:已一致',
      '2:orphans:3 个待处理',
      '3:endpoints:全部 1 项已确认',
    ]);
  });

  it('produces clear stage badges and queue hints for running, failed, and offline states', () => {
    expect(recoveryStage(makeRecovery({ state: 'pending', task_state: 'running' }))).toEqual({
      label: '核对中',
      tone: 'info',
    });
    expect(recoveryStage(makeRecovery({ state: 'pending', task_state: 'failed' }))).toEqual({
      label: '核对失败',
      tone: 'danger',
    });
    expect(
      recoveryQueueHint(makeRecovery({ state: 'pending', task_state: '', node_state: 'offline' })),
    ).toBe('节点离线，上线后可核对');
  });
});

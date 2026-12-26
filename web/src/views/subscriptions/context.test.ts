import { describe, expect, it } from 'vitest';
import type { RecoveryStatus } from '@/api/subscriptions';
import {
  accessResultTone,
  connectivityLabel,
  grantStatusBadge,
  serviceRefKey,
  serviceTitle,
  unavailableReasonLabel,
} from './components/service-meta';
import { isRecoveryPending } from './context';

describe('subscription observations', () => {
  it('distinguishes an unverified endpoint, an offline node and a stale success', () => {
    expect(connectivityLabel({})).toBe('公网连通性未验证');
    expect(connectivityLabel({ node_offline: true, runtime_status: 'running' })).toContain(
      '节点 Agent 离线',
    );
    const stale = connectivityLabel({
      external_connectivity: 'stale',
      verified_at: '2026-12-08T07:08:00Z',
      protocol: 'hysteria2',
      probe_detail: 'timeout',
    });
    expect(stale).toContain('QUIC 响应通过');
    expect(stale).toContain('结果已超过 24 小时');
    expect(stale).toContain('复测未通过');
    expect(connectivityLabel({ external_connectivity: 'passed' })).not.toContain('通过');
    expect(connectivityLabel({ external_connectivity: 'passed', verified_at: 'bad' })).toBe(
      '公网连通性未验证',
    );
  });
  it('explains missing metadata without presenting a bare identifier', () => {
    expect(serviceTitle('', 'a1234567-b234-c345', 'service_removed')).toBe(
      '已移除的服务（a1234567）',
    );
    expect(unavailableReasonLabel('public_failed', 'refused')).toContain('拒绝');
    expect(unavailableReasonLabel('landing_service_disabled')).toBe(
      '落地服务受限，管理员已停用入口',
    );
    expect(unavailableReasonLabel('landing_changed')).toBe('落地连接参数已变化');
    expect(unavailableReasonLabel('relay_exhausted')).toBe('中转额度已用尽');
    expect(unavailableReasonLabel('subscription_exhausted')).toBe('订阅额度已用尽');
    expect(unavailableReasonLabel('public_endpoint_required')).toContain('填写地址和端口');
    expect(unavailableReasonLabel('engine_uninstalling')).toContain('引擎正在卸载');
  });
});

const baseRecovery: RecoveryStatus = {
  changes: [],
  engine_id: 'eng-1',
  engine_name: 'xray',
  node_id: 'node-1',
  node_name: 'HK-Edge-01',
  node_public_host: '',
  node_state: 'online',
  runtime_status: 'running',
  state: 'matched',
  task_id: '',
  task_state: 'succeeded',
  error_code: '',
  observed_revision: 1,
  draft_needs_review: false,
  services: [],
};

describe('subscription recovery pending invariant', () => {
  it('marks pending and mismatch states as pending', () => {
    expect(isRecoveryPending({ ...baseRecovery, state: 'pending' })).toBe(true);
    expect(isRecoveryPending({ ...baseRecovery, state: 'mismatch' })).toBe(true);
  });

  it('requires confirmation only for enabled non-removed services once matched', () => {
    expect(
      isRecoveryPending({
        ...baseRecovery,
        services: [
          {
            id: 'svc-1',
            name: 'HK-Vision',
            listen_port: 8443,
            public_host: 'hk.example.net',
            public_port: 443,
            change: 'unchanged',
            credentials_changed: false,
            confirmed: false,
            enabled: true,
          },
        ],
      }),
    ).toBe(true);

    expect(
      isRecoveryPending({
        ...baseRecovery,
        services: [
          {
            id: 'svc-1',
            name: 'HK-Vision',
            listen_port: 8443,
            public_host: 'hk.example.net',
            public_port: 443,
            change: 'unchanged',
            credentials_changed: false,
            confirmed: true,
            enabled: true,
          },
          {
            id: 'svc-removed',
            name: 'Old',
            listen_port: 9443,
            public_host: '',
            public_port: 0,
            change: 'removed',
            credentials_changed: false,
            confirmed: false,
            enabled: true,
          },
          {
            id: 'svc-disabled',
            name: 'Disabled',
            listen_port: 10443,
            public_host: '',
            public_port: 0,
            change: 'unchanged',
            credentials_changed: false,
            confirmed: false,
            enabled: false,
          },
        ],
      }),
    ).toBe(false);
  });
});

describe('subscription service metadata helpers', () => {
  it('builds stable ref keys and maps result tones and reasons', () => {
    expect(serviceRefKey({ node_id: 'n1', engine_id: 'e1', service_id: 's1' })).toBe('n1:e1:s1');
    expect(accessResultTone('ok')).toBe('success');
    expect(accessResultTone('unrecognized')).toBe('warning');
    expect(accessResultTone('no_services')).toBe('danger');
    expect(accessResultTone('other')).toBe('neutral');
    expect(unavailableReasonLabel('restore_verification_required')).toBe('等待恢复核对');
    expect(unavailableReasonLabel('unknown_reason')).toBe('服务不可用');
  });

  it('distinguishes meter, pause, and node confirmation states', () => {
    expect(grantStatusBadge('pending', 'listener_meter_waiting').label).toBe('等待首次计量');
    expect(grantStatusBadge('unavailable', 'listener_meter_stale').label).toBe('计量已过期');
    expect(unavailableReasonLabel('listener_meter_waiting')).toContain('本次分配');
    expect(unavailableReasonLabel('landing_listener_meter_stale')).toContain('计量已过期');
    expect(grantStatusBadge('pending', 'grant_meter_stale', '可导出').label).toBe('等待计量');
    expect(grantStatusBadge('unavailable', 'grant_suspended', '可导出').label).toBe('已暂停');
    expect(grantStatusBadge('unavailable', 'listener_quota_paused').label).toBe('已暂停');
    expect(grantStatusBadge('pending', 'grant_pending', '可导出').label).toBe('待确认');
  });
});

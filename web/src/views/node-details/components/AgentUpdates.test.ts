import { describe, expect, it } from 'vitest';
import type { AgentUpdateStatus } from '@/api/agent-updates';
import { agentUpdateControls } from './AgentUpdates';

const signed: AgentUpdateStatus = {
  online: true,
  capable: true,
  delivery_capable: true,
  proxy: 'https://mirror.example.com',
  current_version: '0.6.0',
  target: { version: 'v0.6.1', sha256: 'a'.repeat(64) },
  auto_update: false,
  available: true,
};

describe('Agent update controls', () => {
  it('requires a signed installation before considering the saved proxy', () => {
    const probe = { ...signed, capable: false, delivery_capable: false, available: false };
    const controls = agentUpdateControls(probe, true, false, false);
    expect(controls.autoDisabled && controls.manualDisabled).toBe(true);
    expect(controls.autoHint).toContain('不支持面板自动更新');
    expect(controls.manualHint).toContain('官方安装器');
    expect(controls.manualHint).not.toContain('代理');
    expect(controls.manualHint).not.toContain('--github-proxy');
    expect(agentUpdateControls({ ...probe, proxy: '' }, true, false, false)).toEqual(controls);
    expect(
      agentUpdateControls({ ...probe, auto_update: true }, true, false, false).autoDisabled,
    ).toBe(false);
  });

  it('allows automatic updates at the latest version and manual upgrades only when newer', () => {
    expect(agentUpdateControls(signed, true, false, false)).toMatchObject({
      autoDisabled: false,
      manualDisabled: false,
    });
    const current = { ...signed, current_version: '0.6.1', available: false };
    expect(agentUpdateControls(current, true, false, false)).toMatchObject({
      autoDisabled: false,
      manualDisabled: true,
      manualHint: '已运行最新稳定版。',
    });
  });

  it('distinguishes a legacy supervisor from an offline or busy node', () => {
    const old = { ...signed, delivery_capable: false };
    expect(agentUpdateControls(old, true, false, false)).toMatchObject({
      autoDisabled: true,
      manualDisabled: true,
      manualHint: expect.stringContaining('--github-proxy'),
    });
    expect(agentUpdateControls({ ...old, proxy: '' }, true, false, false).manualDisabled).toBe(
      false,
    );
    expect(agentUpdateControls({ ...old, online: false }, true, false, false).manualHint).toContain(
      '离线',
    );
    expect(
      agentUpdateControls({ ...old, active_task: 'updating' }, true, false, false).manualHint,
    ).toContain('已有更新任务');
  });

  it('keeps both controls disabled for unknown status, uncommitted downloads and viewers', () => {
    for (const controls of [
      agentUpdateControls(undefined, true, false, false),
      agentUpdateControls(undefined, true, false, true),
      agentUpdateControls(signed, true, true, false),
      agentUpdateControls(signed, false, false, false),
    ]) {
      expect(controls).toMatchObject({ autoDisabled: true, manualDisabled: true });
    }
    expect(agentUpdateControls(undefined, true, false, true).manualHint).toContain('请刷新');
  });
});

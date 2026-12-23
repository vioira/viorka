import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { RegistrationSecret } from '@/api/registration';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { InstallInstructions } from './InstallInstructions';

const enrollment = {
  id: 'test-node',
  token: 'a'.repeat(64),
  expires_at: '2030-01-02T00:00:00Z',
};
const batch: RegistrationSecret = {
  ...enrollment,
  name: 'Edge',
  kind: 'vps',
  name_prefix: 'edge-',
  max_uses: 30,
  used_count: 17,
  created_by: 'admin',
  created_at: '2030-01-01T00:00:00Z',
};

describe('registration instructions', () => {
  it.each([
    ['single node', <InstallInstructions key="single" enrollment={enrollment} />],
    [
      'replacement',
      <InstallInstructions key="renew" enrollment={enrollment} reenrollNode={enrollment.id} />,
    ],
    ['batch', <InstallInstructions key="batch" registration enrollment={batch} />],
  ])('conceals secrets and shows one command for %s', (scenario, instructions) => {
    const html = renderToStaticMarkup(<ToastStackProvider>{instructions}</ToastStackProvider>);
    expect(html).not.toContain('节点操作系统');
    expect(html).not.toContain(enrollment.token);
    expect(html).not.toContain('复制注册令牌');
    expect(html).not.toContain('GitHub 下载代理');
    expect(html).toContain(enrollment.expires_at);
    expect(html).toContain('查看命令与令牌');
    expect(html).toContain('高级选项');
    expect(html).toContain('自动识别系统和架构');
    expect(html).toContain('PowerShell');
    expect(html).toContain('终端历史');
    expect(html.includes('nf_conntrack')).toBe(scenario !== 'replacement');
    expect(html.match(/aria-label="复制安装命令"/g)).toHaveLength(1);
    expect(html).toMatch(/aria-label="复制安装命令"[^>]*disabled/);
  });

  it.each([17, 30])('shows remaining batch quota after %d registrations', (used_count) => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <InstallInstructions registration enrollment={{ ...batch, used_count }} />
      </ToastStackProvider>,
    );
    expect(html).toContain(`剩余 ${batch.max_uses - used_count} 个名额`);
    expect(html.includes('在每台节点执行同一条命令')).toBe(used_count < batch.max_uses);
    expect(html).not.toContain('一次性令牌');
  });
});

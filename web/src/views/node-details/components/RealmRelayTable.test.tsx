import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { RelaySummary } from '@/api/relays';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import RealmRelayTable from './RealmRelayTable';

const path = {
  name: '香港入口',
  engine_id: 'realm',
  version: 3,
  public: { host: 'relay.example', port: 8443 },
  listen: { host: '0.0.0.0', port: 8443 },
  landing_engine_id: 'sing',
  landing_service_id: 'one',
  landing_name: '落地服务',
  dial: { host: 'landing.example', port: 443 },
};
const published: RelaySummary = {
  id: 'relay',
  entry_node: 'entry',
  entry_name: '入口',
  draft: path,
  published: path,
  serving_revision: 0,
  target_revision: 5,
  observed_revision: 6,
  online: true,
  public_stale: false,
  applied_running: false,
  task_state: 'succeeded',
  stopped_at: '',
  removed_at: '',
  reason: 'relay_unassigned',
  can_manage: true,
  cleanup_only: false,
};
const stopped = { stopped_at: '2026-12-17T06:00:00Z', reason: 'disabled' };

function render(changes: Partial<RelaySummary> = {}, canManage = true) {
  return renderToStaticMarkup(
    <MemoryRouter>
      <ToastStackProvider>
        <RealmRelayTable
          routes={[{ ...published, ...changes }]}
          loaded
          loading={false}
          canManage={canManage}
          disabled={false}
          onCreate={vi.fn()}
          onEdit={vi.fn()}
          onPublish={vi.fn()}
          onInspect={vi.fn()}
          onRemove={vi.fn()}
        />
      </ToastStackProvider>
    </MemoryRouter>,
  );
}

describe('托管中转线路撤除与删除', () => {
  it.each(['available', 'relay_unassigned_pending', 'relay_unassigned'])(
    '%s 仍有已发布规则，只能先撤除',
    (reason) => {
      const html = render({ reason });
      expect(html).toContain('撤除规则');
      expect(html).not.toContain('删除线路');
    },
  );

  it('入口离线或失去落地导出权限时仍能提交撤除', () => {
    expect(render({ online: false })).toContain('撤除规则');
    const restricted = render({ cleanup_only: true, reason: 'permission_lost' });
    expect(restricted).toContain('撤除规则');
    expect(restricted).not.toContain('编辑');
    expect(restricted).not.toContain('删除线路');
  });

  it.each(['queued', 'accepted', 'running', 'succeeded'])(
    '撤除任务 %s 但没有撤除确认时不重复提交，也不允许删除',
    (task_state) => {
      const html = render({ ...stopped, task_state });
      expect(html).toContain('等待撤除');
      expect(html).not.toMatch(/撤除规则|重试撤除|删除线路/);
    },
  );

  it.each(['failed', 'cancelled'])('撤除任务 %s 时可重试', (task_state) => {
    const html = render({ ...stopped, task_state });
    expect(html).toContain('重试撤除');
    expect(html).not.toContain('删除线路');
  });

  it('仅未发布草稿和已确认撤除的线路可删除', () => {
    const draft = render({ reason: 'draft', target_revision: 0, published: undefined });
    expect(draft).toContain('删除线路');
    expect(draft).not.toContain('撤除规则');
    const removed = render({ ...stopped, removed_at: '2026-12-17T06:01:00Z' });
    expect(removed).toContain('已撤除规则');
    expect(removed).toContain('删除线路');
    expect(removed).not.toContain('重试撤除');
  });

  it('只读页面或缺少入口管理权时不显示危险操作', () => {
    for (const changes of [{}, { target_revision: 0, published: undefined }]) {
      for (const html of [render(changes, false), render({ ...changes, can_manage: false })]) {
        expect(html).toContain('诊断');
        expect(html).not.toMatch(/撤除规则|重试撤除|删除线路/);
      }
    }
  });
});

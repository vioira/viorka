import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import type { Session } from '@/api/auth';
import type { MemberDetail, MemberGrantView } from '@/api/members';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import MemberGrantedServicesCard, { reorderList } from './MemberGrantedServicesCard';

const session: Session = {
  user: { id: 'u-admin', username: 'admin', role: 'admin' },
  csrf_token: 'csrf-token',
  expires_at: '2026-12-09T00:00:00Z',
};

function makeGrant(overrides: Partial<MemberGrantView> = {}): MemberGrantView {
  return {
    node_id: 'node-1',
    node_name: 'aws ec2',
    engine_id: 'eng-1',
    engine: 'sing-box',
    service_id: 'svc-1',
    service_name: 'aws ec2-VLESS+REALITY',
    protocol: 'vless',
    public_host: '3.133.155.71',
    public_port: 11443,
    status: 'available',
    reason: '',
    shared_users: true,
    grant_version: 1,
    observed_version: 1,
    used_bytes: 0,
    meter_sampled_at: '2026-12-08T06:59:28Z',
    incompatible_formats: [],
    sing_box_min_version: '',
    ...overrides,
  };
}

function makeMember(overrides: Partial<MemberDetail> = {}): MemberDetail {
  return {
    id: 'm-1',
    username: 'sfa',
    email: '',
    disabled: false,
    created_at: '2026-12-05T00:00:00Z',
    version: 1,
    category: 'healthy',
    relay_quota: {
      limit_bytes: 0,
      used_bytes: 0,
      reset_day: 1,
      expires_at: '',
      status: 'active',
    },
    subscription_quota: {
      limit_bytes: 0,
      used_bytes: 0,
      reset_day: 1,
      expires_at: '',
      status: 'active',
    },
    tags: [],
    relay_route_ids: [],
    relay_routes: [],
    subscription: {
      id: 'sub-1',
      name: 'sfa',
      revoked: false,
      mihomo_port: 7890,
      rule_ids: ['r-1'],
      version: 1,
      created_at: '2026-12-05T00:00:00Z',
      updated_at: '2026-12-08T00:00:00Z',
      services: [
        makeGrant(),
        makeGrant({
          service_id: 'svc-2',
          service_name: 'aws ec2-ss',
          public_port: 12443,
        }),
      ],
    },
    ...overrides,
  };
}

function renderCard(member: MemberDetail, busy = false): string {
  return renderToStaticMarkup(
    <ToastStackProvider>
      <MemberGrantedServicesCard
        member={member}
        session={session}
        busy={busy}
        onActivateSub={() => {}}
        onAddService={() => {}}
        onReorderGrant={() => {}}
        onRotateGrant={() => {}}
        onUnlinkGrant={() => {}}
      />
    </ToastStackProvider>,
  );
}

describe('reorderList', () => {
  it('supports moving items up, down, and directly to first position', () => {
    expect(reorderList(['a', 'b', 'c'], 1, 0)).toEqual(['b', 'a', 'c']);
    expect(reorderList(['a', 'b', 'c'], 0, 1)).toEqual(['b', 'a', 'c']);
    expect(reorderList(['a', 'b', 'c'], 2, 0)).toEqual(['c', 'a', 'b']);
  });

  it('returns a shallow copy without mutating when indices are out of bounds or identical', () => {
    const source = ['a', 'b'];
    const result = reorderList(source, 0, 5);
    expect(result).toEqual(['a', 'b']);
    expect(result).not.toBe(source);
    expect(reorderList(source, 1, 1)).toEqual(['a', 'b']);
  });
});

describe('MemberGrantedServicesCard', () => {
  it('renders onboarding prompt when member has no personal subscription', () => {
    const html = renderCard(makeMember({ subscription: undefined }));
    expect(html).toContain('尚未开通个人订阅');
    expect(html).toContain('立即开通个人订阅');
  });

  it('renders empty state when subscription has zero services', () => {
    const base = makeMember();
    const html = renderCard(
      makeMember({
        subscription: base.subscription ? { ...base.subscription, services: [] } : undefined,
      }),
    );
    expect(html).toContain('尚未关联服务');
    expect(html).toContain('添加服务');
  });

  it('groups primary connection actions separately from reorder and overflow menu without middle dots', () => {
    const html = renderCard(makeMember());
    expect(html).toContain('已关联代理服务');
    expect(html).toContain('aws ec2-VLESS+REALITY');
    expect(html).toContain('aws ec2-ss');
    expect(html).toContain('>默认节点<');
    expect(html).toContain('共享凭据 v1');
    expect(html).toContain('3.133.155.71:11443');
    expect(html).toContain('可导出');
    expect(html).toContain('公网连通性未验证');
    expect(html).toContain('复制链接');
    expect(html).toContain('查看二维码');
    expect(html).toContain('调整 aws ec2-VLESS+REALITY 的导出顺序');
    expect(html).toContain('aws ec2-VLESS+REALITY 的更多操作');
    // Low-frequency & destructive actions are collapsed into the overflow menu rather than inline
    expect(html).not.toContain('>轮换凭据<');
    expect(html).not.toContain('>取消关联<');
    // No middle dot separators in rendered copy
    expect(html).not.toContain('·');
  });

  it('keeps a disabled service identifiable and separates export from engine runtime', () => {
    const member = makeMember();
    if (!member.subscription) throw new Error('missing subscription');
    member.subscription.services = [
      makeGrant({
        shared_users: false,
        service_name: '日本入口',
        public_host: '2001:db8::1',
        public_port: 443,
        status: 'unavailable',
        reason: 'service_disabled',
        external_connectivity: 'unverified',
      }),
    ];
    const disabled = renderCard(member);
    expect(disabled).toContain('日本入口');
    expect(disabled).toContain('[2001:db8::1]:443');
    expect(disabled).toContain('不可导出');
    expect(disabled).toContain('管理员已停用入口');
    expect(disabled).not.toContain('复制链接');
    expect(disabled).not.toContain('>默认节点<');
    member.subscription.services = [
      makeGrant({
        shared_users: false,
        runtime_status: 'stopped',
        external_connectivity: 'unverified',
      }),
    ];
    const stopped = renderCard(member);
    expect(stopped).toContain('可导出');
    expect(stopped).toContain('复制链接');
    expect(stopped).toContain('引擎已停止');
    expect(stopped).toContain('公网连通性未验证');
  });

  it('omits connection actions and reorder controls when single service is unavailable', () => {
    const base = makeMember();
    const html = renderCard(
      makeMember({
        subscription: base.subscription
          ? {
              ...base.subscription,
              services: [
                makeGrant({
                  status: 'pending',
                  reason: 'grant_pending',
                  incompatible_formats: ['surge'],
                }),
              ],
            }
          : undefined,
      }),
    );
    expect(html).toContain('等待节点确认个人凭据');
    expect(html).toContain('不兼容格式：surge');
    expect(html).not.toContain('复制链接');
    expect(html).not.toContain('查看二维码');
    expect(html).not.toContain('调整 aws ec2-VLESS+REALITY 的导出顺序');
    expect(html).toContain('aws ec2-VLESS+REALITY 的更多操作');
  });
});

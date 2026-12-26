import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter } from 'react-router';
import { describe, expect, it } from 'vitest';
import type { Session } from '@/api/auth';
import type { EngineRecord } from '@/api/engines';
import { canOperateEngine, engineRuntimeStatus, engineUpgradeVersions } from '@/api/engines';
import { defaultRouting, newOutbound } from '@/api/outbounds';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { OutboundIPModeOptions } from './EngineOutboundIPMode';
import EngineOutbounds from './EngineOutbounds';
import EnginePipeline from './EnginePipeline';
import EngineRuntime from './EngineRuntime';
import EngineServiceTable from './EngineServiceTable';
import { engineDraftChanges } from './engine-draft-diff';
import Hysteria2Fields from './Hysteria2Fields';
import { formatReviewFields } from './ReviewDiffDialog';
import {
  engineUninstallBlock,
  ServiceGrantLinks,
  serviceGrantsPath,
  serviceRemovalBlock,
} from './ServiceRemoval';
import SingboxMeteringControl, { singboxMeteringBlock } from './SingboxMeteringControl';

const session: Session = {
  user: { id: 'u1', username: 'admin', role: 'admin' },
  csrf_token: 'test',
  expires_at: '',
};

const baseEngine: EngineRecord = {
  published_revision: 5,
  published_draft: { version: 1, services: [], updated_by: 'admin', updated_at: '' },
  sync_state: 'synced',
  id: 'eng-1',
  node_id: 'node-1',
  name: 'sing-box',
  version: '1.10.7',
  ownership: 'managed',
  status: 'running',
  observed_at: '2026-03-30T10:00:00Z',
  run_intent: 'running',
  desired_revision: 5,
  observed_revision: 5,
  external_connectivity: 'reachable',
  draft: {
    version: 8,
    services: [],
    updated_by: 'admin',
    updated_at: '',
  },
};

describe('EnginePipeline', () => {
  it.each([
    ['queued', '排队中'],
    ['dispatched', '已派发'],
    ['accepted', '已接收'],
    ['running', '执行中'],
    ['', '待确认'],
  ])('按真实任务状态 %s 展示引擎进度', (state, label) => {
    const engine = { ...baseEngine, sync_state: 'syncing', active_task_state: state };
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={engine}
          session={session}
          online
          recoveryState="ready"
          dirty={false}
          canEdit
          refresh={async () => {}}
        />
        <EnginePipeline
          engine={engine}
          draftVersion={8}
          session={session}
          online
          canEdit
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain(`任务${label}`);
    expect(html).toContain(`引擎任务${label}`);
    if (state !== 'running') expect(html).not.toContain('任务执行中');
    expect(canOperateEngine(engine)).toBe(false);
  });

  it.each(['admin', 'operator', 'viewer'] as const)(
    'limits the online users drawer for role %s',
    (role) => {
      const html = renderToStaticMarkup(
        <ToastStackProvider>
          <EngineRuntime
            engine={baseEngine}
            session={{ ...session, user: { ...session.user, role } }}
            online
            recoveryState="ready"
            dirty={false}
            canEdit={false}
            refresh={async () => {}}
          />
        </ToastStackProvider>,
      );
      expect(html.includes('查看在线用户')).toBe(role === 'admin');
    },
  );

  it.each([
    ['未安装', { status: 'not_installed' }],
    ['安装后尚未运行', { status: 'installed' }],
    ['已停止', { status: 'stopped' }],
    ['运行状态未知', { status: 'unknown' }],
    ['归属冲突', { last_error: 'engine_external' }],
    ['第三方实例', { ownership: 'external' }],
    ['重注册尚待核对', { reenrollment_check: 'mismatch' }],
    ['尚未发布', { published_draft: null, published_revision: 0 }],
    ['发布修订尚未确认', { published_revision: 6 }],
  ] satisfies [string, Partial<EngineRecord>][])('%s 时隐藏在线用户入口', (_, changes) => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <EngineRuntime
            engine={{ ...baseEngine, ...changes }}
            session={session}
            online
            recoveryState="ready"
            dirty={false}
            canEdit
            refresh={async () => {}}
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).not.toContain('查看在线用户');
  });

  it('renders clean synced pipeline state', () => {
    const syncedEngine: EngineRecord = {
      ...baseEngine,
      desired_revision: 5,
      observed_revision: 5,
      draft: { ...baseEngine.draft, version: 5 },
    };

    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EnginePipeline
          engine={syncedEngine}
          draftVersion={5}
          session={session}
          online={true}
          canEdit={true}
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );

    expect(html).toContain('草稿 v5');
    expect(html).toContain('已发布配置目标');
    expect(html).not.toContain('操作 r5');
    expect(html).toContain('发布配置已确认');
    expect(html).toContain('发布配置已确认');
  });

  it('does not compare draft versions with operation revisions', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EnginePipeline
          engine={baseEngine}
          draftVersion={9}
          session={session}
          online={true}
          canEdit={true}
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );

    expect(html).toContain('草稿 v9');
    expect(html).toContain('发布配置已确认');
    expect(html).not.toContain('待应用');
    expect(html).toContain('审查并发布');
  });

  it('没有待发布草稿变更时（含首次空草稿）禁用审查并发布', () => {
    const emptyInitial: EngineRecord = {
      ...baseEngine,
      status: 'installed',
      sync_state: 'unpublished',
      published_revision: 0,
      published_draft: null,
      observed_revision: 0,
      desired_revision: 0,
      draft: { version: 0, services: [], updated_by: '', updated_at: '' },
    };
    const emptyHtml = renderToStaticMarkup(
      <ToastStackProvider>
        <EnginePipeline
          engine={emptyInitial}
          draftVersion={0}
          session={session}
          online
          canEdit
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    const emptyButton = emptyHtml
      .match(/<button\b[^>]*>.*?<\/button>/gs)
      ?.find((button) => button.includes('审查并发布'));
    expect(emptyButton).toBeDefined();
    expect(emptyButton).toContain('disabled');

    const withDraft: EngineRecord = {
      ...emptyInitial,
      draft: {
        version: 1,
        services: [
          {
            id: 'svc-1',
            name: 'VLESS 8443',
            enabled: true,
            pending_delete: false,
            listen_host: '::',
            listen_port: 8443,
            target_host: 'example.com',
            target_port: 443,
            server_name: 'example.com',
            public_host: '',
            public_port: 0,
          },
        ],
        updated_by: 'admin',
        updated_at: '2026-03-30T10:00:00Z',
      },
    };
    const draftHtml = renderToStaticMarkup(
      <ToastStackProvider>
        <EnginePipeline
          engine={withDraft}
          draftVersion={1}
          session={session}
          online
          canEdit
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    const draftButton = draftHtml
      .match(/<button\b[^>]*>.*?<\/button>/gs)
      ?.find((button) => button.includes('审查并发布'));
    expect(draftButton).toBeDefined();
    expect(draftButton).not.toContain('disabled');
  });

  it('renders error notice and retry button when sync state fails', () => {
    const failedEngine: EngineRecord = {
      ...baseEngine,
      sync_state: 'failed',
      sync_error: 'engine_port_conflict',
      sync_error_message: '端口冲突：0.0.0.0:443 已被占用',
    };

    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EnginePipeline
          engine={failedEngine}
          draftVersion={8}
          session={session}
          online={true}
          canEdit={true}
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );

    expect(html).toContain('同步失败，查看错误详情');
    expect(html).not.toMatch(/<button[^>]*>.*?节点已确认/s);
    expect(html).not.toMatch(/>同步失败</);
    expect(html).not.toContain('端口冲突：0.0.0.0:443 已被占用');
    expect(html).not.toContain('查看任务');
    expect(html).toContain('重试同步');
  });
});

describe('引擎状态与操作边界', () => {
  it('从支持范围内筛选同大版本的更高版本，并按数值比较版本号', () => {
    const entry = {
      name: 'sing-box',
      minimum_version: '1.14.5',
      versions: ['2.0.0', '1.15.0', '1.14.10', '1.14.9', '1.14.5'],
    };
    expect(engineUpgradeVersions('1.14.9', entry)).toEqual(['1.15.0', '1.14.10']);
    expect(engineUpgradeVersions('1.14.4', entry)).toEqual([]);
    expect(engineUpgradeVersions('', entry)).toEqual([]);
  });

  it.each([
    [false, 5, true],
    [true, 5, true],
    [true, 6, false],
  ])('共享计量为 %s 且发布修订为 %s 时，升级可用为 %s', (metering, revision, available) => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={{
            ...baseEngine,
            version: '1.14.5',
            singbox_metering: metering,
            singbox_users_capable: true,
            published_revision: revision,
          }}
          session={session}
          catalog={{
            items: [
              { name: 'sing-box', minimum_version: '1.14.5', versions: ['1.14.6', '1.14.5'] },
            ],
          }}
          online
          recoveryState="ready"
          dirty={false}
          canEdit
          refresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    const button = html
      .match(/<button\b[^>]*>.*?<\/button>/gs)
      ?.find((b) => b.includes('升级引擎'));
    expect(button).toBeDefined();
    expect(button?.includes('disabled')).toBe(!available);
    if (!available) {
      expect(button).toContain('aria-describedby=');
      expect(html).toContain('tabindex="0"');
      expect(html).toContain('sr-only">等节点确认发布配置后再升级。</span>');
    } else {
      expect(button).not.toContain('aria-describedby=');
    }
  });

  it('无可用安装版本时将禁用说明放入 Tooltip 而不是行内文案', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={{ ...baseEngine, status: 'not_installed', version: '' }}
          session={session}
          catalog={{ items: [{ name: 'sing-box', minimum_version: '1.14.5', versions: [] }] }}
          online
          recoveryState="ready"
          dirty={false}
          canEdit
          refresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    const button = html
      .match(/<button\b[^>]*>.*?<\/button>/gs)
      ?.find((b) => b.includes('安装引擎'));
    expect(button).toBeDefined();
    expect(button?.includes('disabled')).toBe(true);
    expect(button).toContain('aria-describedby=');
    expect(html).toContain('sr-only">当前节点暂无可安装版本，请检查更新。</span>');
    expect(html).not.toMatch(/<p\b[^>]*>.*?当前节点暂无可安装版本/s);
  });

  it.each(['sing-box', 'xray', 'realm'])('%s 归属冲突时显示核对、恢复和排查入口', (name) => {
    const engine = {
      ...baseEngine,
      name,
      status: 'unknown',
      version: '',
      observed_at: '',
      observed_revision: 0,
      desired_revision: 2,
      last_error: 'engine_external',
      sync_state: 'unpublished',
      recovery_slot_available: true,
      draft: { ...baseEngine.draft, version: 0 },
      published_revision: 0,
      published_draft: null,
    };
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={engine}
          session={session}
          online
          recoveryState="ready"
          dirty={false}
          canEdit
          refresh={async () => {}}
        />
        <EnginePipeline
          engine={engine}
          draftVersion={0}
          session={session}
          online
          canEdit
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('归属冲突');
    expect(html).toContain('托管归属待确认');
    expect(html).toContain('核对引擎');
    expect(html).toContain('恢复托管引擎');
    expect(html).toContain('排查归属冲突');
    expect(html).toContain('节点尚无发布配置');
    expect(html).toContain('尚未发布配置');
    expect(html).not.toContain('启动引擎');
    expect(html).not.toContain('节点已确认 r0');
    expect(html).not.toContain('已同步');
    expect(html).toMatch(/<button[^>]*disabled[^>]*>.*?审查并发布/s);
  });
  it.each([
    ['admin', 'engine_external', true],
    ['admin', 'engine_result_unknown', false],
    ['operator', 'engine_external', false],
  ] as const)('离线时按角色 %s 和冲突状态 %s 展示本地排查', (role, lastError, visible) => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={{ ...baseEngine, last_error: lastError, status: 'unknown' }}
          session={{ ...session, user: { ...session.user, role } }}
          online={false}
          recoveryState="disconnected"
          dirty={false}
          canEdit
          refresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html.includes('排查归属冲突')).toBe(visible);
  });
  it.each([
    ['面板已有草稿', false, 'ready', 'admin', false],
    ['Agent 缺少恢复能力', true, 'unsupported', 'admin', false],
    ['操作员', true, 'ready', 'operator', false],
    ['可替换记录', true, 'ready', 'admin', true],
    ['管理连接断开', true, 'disconnected', 'admin', true],
  ] as const)('%s 时按资格展示托管恢复入口', (_, slot, recoveryState, role, visible) => {
    const engine = {
      ...baseEngine,
      status: 'not_installed',
      sync_state: 'unpublished',
      version: slot ? '' : '1.14.5',
      observed_revision: 0,
      published_revision: 0,
      published_draft: null,
      draft: { ...baseEngine.draft, version: slot ? 0 : 2 },
      recovery_slot_available: slot,
    };
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={engine}
          session={{ ...session, user: { ...session.user, role } }}
          online
          recoveryState={recoveryState}
          dirty={false}
          canEdit
          refresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('安装引擎');
    expect(html).not.toContain('查看在线用户');
    const recovery = html
      .match(/<button\b[^>]*>.*?<\/button>/gs)
      ?.find((button) => button.includes('恢复托管引擎'));
    expect(Boolean(recovery)).toBe(visible);
    if (visible) expect(recovery?.includes('disabled')).toBe(recoveryState !== 'ready');
  });
  it.each(['unknown', 'degraded', 'not_installed'])('阻止 %s 状态执行变更', (status) => {
    expect(canOperateEngine({ ...baseEngine, status })).toBe(false);
  });
  it('未保存草稿禁止发布，已提交目标显示等待节点应用', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EnginePipeline
          engine={{ ...baseEngine, sync_state: 'pending' }}
          draftVersion={1}
          session={session}
          online
          canEdit
          saving={false}
          dirty
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('未保存');
    expect(html).toContain('目标配置待节点应用');
    expect(html).not.toContain('已保存草稿待发布');
    const buttons = html.match(/<button[^>]*>/g) ?? [];
    expect(buttons.length).toBe(1);
    expect(buttons.every((button) => button.includes('disabled'))).toBe(true);
  });
  it('保留无引擎管理能力节点的历史记录，不提供运行操作', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={baseEngine}
          session={session}
          online={false}
          readOnly
          recoveryState="unsupported"
          dirty={false}
          canEdit={false}
          refresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('历史记录');
    expect(html).toContain('v1.10.7');
    expect(html).not.toContain('节点离线');
    expect(html).not.toContain('查看在线用户');
    expect(html).toMatch(/<button[^>]*disabled[^>]*>.*?停止引擎/s);
  });
  it('离线时不显示当前正在运行', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={baseEngine}
          session={session}
          online={false}
          recoveryState="ready"
          dirty={false}
          canEdit
          refresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('节点离线，状态待确认');
    expect(html).not.toContain('运行中');
    expect(html).toContain('查看在线用户');
  });
});

describe('出站 IP 模式', () => {
  const ipv4 = { ...baseEngine.draft, outbound_ip_mode: 'ipv4_only' as const };
  const dual = { ...baseEngine.draft, outbound_ip_mode: 'dual_stack' as const };
  it.each(['sing-box', 'xray'])('%s 默认收起模式和升级提示', (name) => {
    for (const capable of [true, false]) {
      const html = renderToStaticMarkup(
        <ToastStackProvider>
          <EngineRuntime
            engine={{ ...baseEngine, name, outbound_ip_mode_capable: capable }}
            session={session}
            online
            recoveryState="ready"
            dirty={false}
            canEdit
            onOutboundIPModeChange={() => {}}
            refresh={async () => {}}
          />
        </ToastStackProvider>,
      );
      expect(html).toContain('更多操作');
      expect(html).not.toMatch(/出站 IP 模式|升级 Agent|IPv4 \+ IPv6|仅 IPv4/);
    }
  });
  it('选择草稿中的模式，并单独标识已发布目标，旧配置默认双栈', () => {
    const html = renderToStaticMarkup(
      <OutboundIPModeOptions engine={baseEngine} mode="ipv4_only" onSelect={() => {}} />,
    );
    expect(html).toContain('IPv4 + IPv6（已发布）');
    expect(html).toMatch(/<input(?=[^>]*checked)(?=[^>]*value="ipv4_only")/);
    const initial = renderToStaticMarkup(
      <OutboundIPModeOptions
        engine={{ ...baseEngine, published_draft: null }}
        mode="dual_stack"
        onSelect={() => {}}
      />,
    );
    expect(initial).not.toContain('已发布');
    expect(initial).toMatch(/<input(?=[^>]*checked)(?=[^>]*value="dual_stack")/);
  });
  it('只读时仅展示草稿与已发布目标', () => {
    const html = renderToStaticMarkup(
      <OutboundIPModeOptions engine={baseEngine} mode="ipv4_only" />,
    );
    expect(html).toContain('草稿为 仅 IPv4');
    expect(html).toContain('已发布目标为 IPv4 + IPv6');
    expect(html).not.toContain('<input');
  });
  it('只修改出站模式可单独发布，省略与显式双栈等价', () => {
    expect(engineDraftChanges('e', dual, baseEngine.draft)).toEqual([]);
    expect(engineDraftChanges('e', baseEngine.draft, dual)).toEqual([]);
    expect(engineDraftChanges('e', ipv4, null)[0].kind).toBe('新增');
    expect(engineDraftChanges('e', ipv4, dual)[0].fields).toEqual([
      { key: 'outbound_ip_mode', label: '出站 IP 模式', before: 'IPv4 + IPv6', after: '仅 IPv4' },
    ]);
    expect(engineDraftChanges('e', dual, ipv4)[0].fields[0]).toMatchObject({
      before: '仅 IPv4',
      after: 'IPv4 + IPv6',
    });
  });
  it('仅 IPv4 时标识不兼容的共享出口，域名与 IPv4 地址仍可用', () => {
    const catalog = ['2001:db8::1', '192.0.2.1', 'proxy.example'].map((server) => ({
      id: server,
      config: { ...newOutbound(), name: server, server },
      has_password: false,
      has_uuid: true,
      references: 1,
      version: 1,
    }));
    const render = (ipv4Only: boolean) =>
      renderToStaticMarkup(
        <MemoryRouter>
          <ToastStackProvider>
            <EngineOutbounds
              routing={{ ...defaultRouting(), outbound_ids: catalog.map(({ id }) => id) }}
              ipv4Only={ipv4Only}
              catalog={catalog}
              catalogById={new Map(catalog.map((item) => [item.id, item]))}
              loading={false}
              disabled={false}
              onRefresh={async () => {}}
              onViewRouting={() => {}}
              onChange={() => {}}
            />
          </ToastStackProvider>
        </MemoryRouter>,
      );
    expect(render(false)).not.toContain('仅 IPv4 模式下不可用');
    expect(render(true).match(/仅 IPv4 模式下不可用/g)).toHaveLength(1);
  });
  it.each([true, false])('按节点能力控制仅 IPv4 草稿的发布（%s）', (capable) => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EnginePipeline
          engine={{ ...baseEngine, outbound_ip_mode_capable: capable, draft: ipv4 }}
          draftVersion={ipv4.version}
          session={session}
          online
          canEdit
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('已保存，待发布');
    expect(/<button[^>]*disabled/.test(html)).toBe(!capable);
  });
});

describe('发布差异', () => {
  const service = {
    id: 'svc',
    name: '入口',
    enabled: true,
    pending_delete: false,
    listen_host: '0.0.0.0',
    listen_port: 443,
    target_host: 'example.com',
    target_port: 443,
    server_name: 'example.com',
    public_host: 'entry.example.com',
    public_port: 443,
  };
  const published = { ...baseEngine.draft, services: [service] };
  const meteringEngine = { ...baseEngine, version: '1.14.5', singbox_users_capable: true };

  it('区分配额保护、管理员停机和进程异常，按发布配置显示受影响入口', () => {
    const stopped = { ...baseEngine, published_draft: published, status: 'stopped' };
    const paused = {
      ...stopped,
      quota_paused: true,
      quota_pauses: { svc: 'permission_denied' },
    };
    function runtime(engine: EngineRecord, role: Session['user']['role'] = 'admin') {
      return renderToStaticMarkup(
        <MemoryRouter>
          <ToastStackProvider>
            <EngineRuntime
              engine={engine}
              session={{ ...session, user: { ...session.user, role } }}
              online
              recoveryState="ready"
              dirty={false}
              canEdit
              refresh={async () => {}}
            />
          </ToastStackProvider>
        </MemoryRouter>,
      );
    }
    const live = {
      ...baseEngine,
      status: 'running',
      published_draft: published,
      singbox_admission_capable: true,
      quota_admission_state: 'blocked' as const,
      quota_shared_paused: 2,
    };
    expect(runtime(live)).toContain('运行中，已按用户阻断转发');
    expect(runtime(live)).toContain('个共享授权');
    expect(runtime(live)).toContain('停止引擎');
    expect(runtime({ ...live, quota_admission_state: 'resuming' })).toContain('正在恢复用户转发');
    expect(runtime({ ...live, quota_admission_state: 'cleanup_pending' })).toContain(
      '已阻断，存量连接待清理',
    );
    expect(runtime({ ...live, quota_admission_state: 'meter_pending' })).toContain(
      '已阻断，计量待核对',
    );
    expect(runtime({ ...live, quota_admission_state: 'publication_required' })).toContain(
      '请在维护时段重新发布服务',
    );
    expect(runtime({ ...live, quota_admission_state: 'error' })).toContain('配额保护异常');
    expect(engineRuntimeStatus({ ...live, quota_paused: true })).toBe('运行中，全部入口已暂停');
    expect(engineRuntimeStatus({ ...live, quota_paused: true, status: 'stopped' })).toContain(
      '进程异常停止',
    );
    const html = runtime(paused);
    expect(html).toContain('全部入口因配额暂停');
    expect(html).toContain('保持停止');
    expect(html).not.toContain('启动引擎');
    expect(html).toContain('NET_ADMIN');
    expect(html).toContain('>入口<');
    expect(html).toContain('/nodes/node-1?tab=health#meter-health');
    expect(runtime(paused, 'operator')).not.toContain('查看计量健康');
    const manual = runtime({
      ...paused,
      run_intent: 'stopped',
      quota_pauses: { svc: 'exhausted' },
    });
    expect(manual).toContain('管理员已停止');
    expect(manual).toContain('流量已用尽');
    expect(manual).toContain('请等保护解除并同步后再启动');
    expect(manual).not.toContain('保持停止');
    expect(engineRuntimeStatus(stopped)).toContain('进程异常停止');
    expect(engineRuntimeStatus({ ...baseEngine, status: 'stopped' })).toBe('无启用入口');
    expect(engineRuntimeStatus(paused, false)).toContain('节点离线');
  });

  it('只为已安装 sing-box 的管理员显示计量开关，并反映确认后的状态', () => {
    function runtime(engine: EngineRecord, role: Session['user']['role'], online = true) {
      return renderToStaticMarkup(
        <ToastStackProvider>
          <SingboxMeteringControl
            engine={engine}
            session={{ ...session, user: { ...session.user, role } }}
            online={online}
            dirty={false}
            refresh={async () => {}}
          />
        </ToastStackProvider>,
      );
    }
    const off = runtime(meteringEngine, 'admin');
    expect(off).toMatch(/<button(?=[^>]*role="switch")(?=[^>]*aria-checked="false")/);
    expect(off).toContain('未启用');
    expect(off).not.toContain('sudo apt install nftables');
    const unavailable = { ...meteringEngine, singbox_users_capable: false };
    const blocked = runtime(unavailable, 'admin');
    expect(blocked).toMatch(/<button(?=[^>]*role="switch")(?=[^>]*disabled)/);
    expect(blocked).toContain('sudo apt install nftables');
    expect(blocked).toMatch(/<button[^>]*type="button"[^>]*>(?:(?!<\/button>).)*重新检测环境/s);
    expect(blocked).toContain('查看完整环境要求');
    expect(blocked).toMatch(/<details(?![^>]*\bopen\b)[^>]*>/);
    expect(blocked).toContain('telemetry_v3');
    expect(runtime(unavailable, 'admin', false)).not.toContain('sudo apt install nftables');
    expect(runtime(unavailable, 'operator')).not.toContain('sudo apt install nftables');
    const on = runtime({ ...meteringEngine, singbox_metering: true }, 'admin');
    expect(on).toMatch(
      /<button(?=[^>]*role="switch")(?=[^>]*aria-checked="true")(?=[^>]*disabled)/,
    );
    expect(on).toContain('已启用');
    expect(runtime(meteringEngine, 'operator')).not.toContain('role="switch"');
    const card = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineRuntime
          engine={meteringEngine}
          session={session}
          online
          recoveryState="ready"
          dirty={false}
          canEdit
          refresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(card).toContain('更多操作');
    expect(card).not.toContain('role="switch"');
  });

  it('只在草稿未变且节点已确认配置时允许修改计量设置', () => {
    const ready = {
      ...meteringEngine,
      observed_revision: 6,
      draft: { ...baseEngine.draft, version: 30 },
    };
    expect(singboxMeteringBlock(ready, true, false)).toBe('');
    expect(singboxMeteringBlock(ready, false, false)).toContain('在线');
    expect(singboxMeteringBlock({ ...ready, singbox_users_capable: false }, true, false)).toContain(
      '能力',
    );
    expect(singboxMeteringBlock(ready, true, true)).toContain('草稿');
    expect(singboxMeteringBlock({ ...ready, draft: published }, true, false)).toContain('草稿');
    expect(singboxMeteringBlock({ ...ready, sync_state: 'failed' }, true, false)).toContain('同步');
    expect(
      singboxMeteringBlock(
        {
          ...ready,
          sync_state: 'failed',
          sync_error: 'engine_meter_counters_remaining',
          published_revision: 7,
        },
        true,
        false,
      ),
    ).toContain('计量计数器');
    expect(singboxMeteringBlock({ ...ready, active_task_state: 'queued' }, true, false)).toContain(
      '确认',
    );
  });

  it('在共享授权和尾量结算完成且共享入口停用后才允许关闭计量', () => {
    const sharedService = { ...service, shared_users: true };
    const sharedDraft = { ...published, services: [sharedService] };
    const engine = { ...meteringEngine, singbox_metering: true, singbox_metering_drained: true };
    expect(
      singboxMeteringBlock(
        { ...engine, draft: sharedDraft, published_draft: sharedDraft },
        true,
        false,
      ),
    ).toContain('停用');
    const stoppedDraft = { ...sharedDraft, services: [{ ...sharedService, enabled: false }] };
    const stopped = { ...engine, draft: stoppedDraft, published_draft: stoppedDraft };
    expect(
      singboxMeteringBlock({ ...stopped, singbox_metering_drained: undefined }, true, false),
    ).toContain('尾量');
    expect(
      singboxMeteringBlock({ ...stopped, singbox_metering_drained: false }, true, false),
    ).toContain('尾量');
    expect(singboxMeteringBlock(stopped, true, false)).toBe('');
  });

  it('无服务且尾量已结清时可直接卸载开启计量的 sing-box', () => {
    const empty = {
      ...meteringEngine,
      status: 'stopped',
      singbox_metering: true,
      singbox_metering_drained: true,
    };
    expect(engineUninstallBlock(empty)).toBe('');
    expect(engineUninstallBlock({ ...empty, observed_revision: 4 })).toContain('确认已发布');
    expect(engineUninstallBlock({ ...empty, singbox_users_capable: false })).toContain('重新检测');
    expect(engineUninstallBlock({ ...empty, singbox_metering_drained: false })).toContain('尾量');
    expect(engineUninstallBlock({ ...empty, singbox_metering_drained: undefined })).toContain(
      '尚未确认',
    );
    expect(engineUninstallBlock(baseEngine)).toBe('');
  });

  it.each([
    [{ confirmed: 1, pending: 0 }, '客户授权'],
    [{ confirmed: 0, pending: 1 }, '客户授权'],
    [{ confirmed: 0, pending: 0, meter_pending: 1 }, '客户授权'],
    [{ confirmed: 0, pending: 0, withdraw_pending: 1 }, '结算'],
  ] as const)('仅拦截有未结授权的共享入口及其所在引擎 %o', (grants, reason) => {
    const shared = { ...service, shared_users: true };
    const engine = {
      ...meteringEngine,
      singbox_metering: true,
      singbox_metering_drained: false,
      published_draft: { ...published, services: [shared, { ...shared, id: 'other' }] },
      shared_grants: { svc: grants, other: { confirmed: 0, pending: 0 } },
    };
    expect(engineUninstallBlock(engine)).toContain(reason);
    expect(serviceRemovalBlock(engine, 'svc')).toContain(reason);
    expect(serviceRemovalBlock(engine, 'other')).toBe('');
    expect(serviceRemovalBlock({ ...engine, published_draft: published }, 'svc')).toBe('');
    expect(serviceRemovalBlock({ ...engine, published_draft: null }, 'svc', 'uninstall')).toContain(
      reason,
    );
    expect(serviceRemovalBlock({ ...engine, name: 'xray' }, 'svc')).toBe('');
  });

  it('卸载和发布时只向管理员提供仍有个人授权的服务链接', () => {
    const shared = { ...service, shared_users: true, pending_delete: true };
    const engine = {
      ...meteringEngine,
      id: 'sing',
      shared_grants: {
        svc: { confirmed: 1, pending: 2, meter_pending: 1 },
        draining: { confirmed: 0, pending: 0, withdraw_pending: 1 },
      },
    };
    const render = (admin: boolean) =>
      renderToStaticMarkup(
        <MemoryRouter>
          <ServiceGrantLinks
            engine={engine}
            services={[shared, { ...shared, id: 'draining', name: '结算中' }]}
            admin={admin}
          />
        </MemoryRouter>,
      );
    const admin = render(true);
    expect(admin).toContain('已关联 4 人');
    expect(admin).toContain('待撤销或结算');
    expect(admin).toContain('href="/proxy/services?service=sing%2Fsvc&amp;tab=grants"');
    expect(admin).not.toContain('sing%2Fdraining');
    expect(render(false)).not.toContain('href=');
  });

  it('待删除的共享入口保留客户授权链接和授权状态', () => {
    const html = renderToStaticMarkup(
      <MemoryRouter>
        <ToastStackProvider>
          <EngineServiceTable
            services={[{ ...service, shared_users: true, pending_delete: true }]}
            grantsPath={(id) => serviceGrantsPath('sing', id)}
            meteredShared
            sharedGrants={{
              svc: { confirmed: 4, pending: 3, meter_pending: 2, withdraw_pending: 1 },
            }}
            managedRelay={() => false}
            relayOptions={() => ({
              enabled: false,
              loaded: true,
              relays: [],
              onAdd() {},
              onInspect() {},
            })}
            realm={false}
            disabled
            canReveal={false}
            canRotate={false}
            onPatch={() => {}}
            onEdit={() => {}}
            onReveal={() => {}}
            onRotate={() => {}}
          />
        </ToastStackProvider>
      </MemoryRouter>,
    );
    expect(html).toContain('已生效 4 人，待应用 3 人，待计量 2 人，待撤销 1 人');
    expect(html).toContain('待删除');
    expect(html).toContain('href="/proxy/services?service=sing%2Fsvc&amp;tab=grants"');
  });

  it('发布审查显示真实凭据模式变更', () => {
    const draft = { ...published, services: [{ ...service, shared_users: true }] };
    expect(engineDraftChanges('sb-jp', draft, published)[0].fields).toEqual([
      { key: 'shared_users', label: '凭据模式', before: '服务凭据', after: '个人凭据' },
    ]);
    expect(
      engineDraftChanges(
        'sb-jp',
        { ...published, services: [{ ...service, shared_users: false }] },
        published,
      ),
    ).toEqual([]);
  });

  it('已发布的 Shadowsocks 服务提供添加中转操作', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EngineServiceTable
          services={[{ ...service, protocol: 'shadowsocks' }]}
          managedRelay={() => false}
          relayOptions={() => ({
            enabled: true,
            loaded: true,
            relays: [],
            onAdd() {},
            onInspect() {},
          })}
          realm={false}
          disabled={false}
          canReveal
          canRotate
          onPatch={() => {}}
          onEdit={() => {}}
          onReveal={() => {}}
          onRotate={() => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('添加中转');
    expect(html).not.toContain('发布后可中转');
  });
  it('忽略草稿版本和更新时间，比较真实配置', () => {
    expect(
      engineDraftChanges('sb-jp', { ...published, version: 99, updated_at: 'later' }, published),
    ).toEqual([]);
  });
  it('保留待删除服务，展示端口与公网入口的前后值', () => {
    const changes = engineDraftChanges(
      'sb-jp',
      { ...published, services: [{ ...service, pending_delete: true }] },
      published,
    );
    expect(changes[0]).toMatchObject({ name: '入口', kind: '删除' });
    expect(changes[0].fields).toContainEqual({
      key: 'listen_port',
      label: '监听端口',
      before: '443',
      after: '无',
    });
    const hopping = {
      ...service,
      protocol: 'hysteria2' as const,
      hopping_ports: '20000-30000',
      hop_interval: 30,
    };
    const [change] = engineDraftChanges(
      'sb-jp',
      { ...published, services: [{ ...hopping, hop_interval: 45 }] },
      { ...published, services: [hopping] },
    );
    expect(change.fields).toEqual([
      { key: 'hop_interval', label: '跳跃间隔（秒）', before: '30', after: '45' },
    ]);
    const edited = engineDraftChanges(
      'sb-jp',
      { ...published, services: [{ ...service, public_port: 8443 }] },
      published,
    );
    expect(edited[0].fields).toEqual([
      { key: 'public_port', label: '公网端口', before: '443', after: '8443' },
    ]);
  });
  it('新增服务与规则重排可被审查', () => {
    expect(engineDraftChanges('sb-jp', published, null)[0].kind).toBe('新增');
    const a = { id: 'a', name: '规则 A', enabled: true, outbound: 'direct', match_all: true };
    const b = { ...a, id: 'b', name: '规则 B' };
    const routing = { outbound_ids: [], rules: [a, b], final: 'direct', sniff: true };
    const changes = engineDraftChanges(
      'sb-jp',
      { ...published, routing: { ...routing, rules: [b, a], final: 'reject' } },
      { ...published, routing },
    );
    expect(changes[0].fields).toContainEqual({
      key: 'rules',
      label: '规则顺序',
      before: '规则 A → 规则 B',
      after: '规则 B → 规则 A',
    });
    expect(changes[0].fields).toContainEqual({
      key: 'final',
      label: '默认出口',
      before: 'direct',
      after: 'reject',
    });
  });
  it('审查显示 GeoIP 和 GeoSite 的改动', () => {
    const rule = {
      id: 'geo',
      name: '地理分流',
      enabled: true,
      outbound: 'direct',
      match_all: false,
      geoip: ['cn'],
    };
    const routing = { outbound_ids: [], rules: [rule], final: 'direct', sniff: true };
    const changes = engineDraftChanges(
      'sb-jp',
      {
        ...published,
        routing: { ...routing, rules: [{ ...rule, geoip: ['private'], geosite: ['google'] }] },
      },
      { ...published, routing },
    );
    expect(changes[0].fields).toEqual([
      { key: 'geoip', label: 'GeoIP', before: 'cn', after: 'private' },
      { key: 'geosite', label: 'GeoSite', before: '未设置', after: 'google' },
    ]);
  });
  it('节点已确认时仍显示已保存草稿待发布', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <EnginePipeline
          engine={{
            ...baseEngine,
            published_draft: published,
            draft: { ...published, services: [{ ...service, enabled: false }] },
          }}
          draftVersion={8}
          session={session}
          online
          canEdit
          saving={false}
          onReview={() => {}}
          onRefresh={async () => {}}
        />
      </ToastStackProvider>,
    );
    expect(html).toContain('已保存，待发布');
    expect(html).toContain('发布配置已确认');
    expect(html).not.toMatch(/<button[^>]*disabled/);
  });

  it('审查字段合并地址端口并折叠长哈希标识', () => {
    const presetHash = '60070f354c0d894204b280e1c5fe94627234cca8bc0ff08c4040c3b8aa124830';
    const [added] = engineDraftChanges(
      'sb-jp',
      {
        ...published,
        services: [
          {
            ...service,
            preset_id: presetHash,
            listen_host: '::',
            listen_port: 8443,
            target_host: 'addons.mozilla.org',
            target_port: 443,
            public_host: '39.182.11.168',
            public_port: 8443,
          },
        ],
      },
      null,
    );
    expect(formatReviewFields(added)).toEqual([
      { label: '启用状态', value: '启用', mono: false, fullValue: undefined },
      { label: '协议配置', value: '60070f35…124830', mono: true, fullValue: presetHash },
      { label: '监听入口', value: '[::]:8443', mono: true },
      { label: '目标地址', value: 'addons.mozilla.org:443', mono: true },
      { label: '服务器名称', value: 'example.com', mono: true, fullValue: undefined },
      { label: '公网入口', value: '39.182.11.168:8443', mono: true },
    ]);
  });
});

it('Hysteria2 默认隐藏网站字段，组合模式提示 HTTP/3 限制且不展示密钥', () => {
  const value = {
    id: 'hy',
    name: 'Hysteria2',
    protocol: 'hysteria2' as const,
    enabled: true,
    pending_delete: false,
    listen_host: '0.0.0.0',
    listen_port: 443,
    public_host: 'www.example.com',
    public_port: 443,
    server_name: 'www.example.com',
    target_host: '',
    target_port: 0,
  };
  const render = (service: typeof value, capable = true) =>
    renderToStaticMarkup(
      <Hysteria2Fields
        value={service}
        onChange={() => {}}
        nat={false}
        hoppingCapable
        optionsCapable={capable}
      />,
    );
  const initial = render(value);
  expect(initial).toContain('启用网站伪装');
  expect(initial).toContain('启用流量混淆');
  expect(initial).not.toMatch(/页面标题|反向代理地址|checked=""/);
  expect(render(value, false)).toContain('请升级 Agent');
  const next = {
    ...value,
    masquerade: 'static' as const,
    masquerade_title: '<Demo>',
    obfs: 'salamander' as const,
  };
  const combined = render(next);
  expect(combined).toContain('页面正文');
  expect(combined).toContain('&lt;Demo&gt;');
  expect(combined).toContain('普通浏览器无法通过 HTTP/3');
  expect(combined).not.toMatch(/obfs_password|反向代理地址/);
  const proxy = { ...value, masquerade: 'proxy' as const };
  expect(render(proxy)).toContain('反向代理地址');
  expect(render(proxy)).not.toContain('页面正文');
  const changes = engineDraftChanges(
    baseEngine.id,
    { ...baseEngine.draft, services: [next] },
    { ...baseEngine.draft, services: [value] },
  );
  expect(changes[0]?.fields.map((field) => field.label)).toEqual([
    '网站伪装',
    '页面标题',
    '流量混淆',
  ]);
  expect(changes[0]?.fields.map((field) => field.after)).toEqual([
    '静态页面',
    '<Demo>',
    'Salamander',
  ]);
});

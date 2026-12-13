import { renderToStaticMarkup } from 'react-dom/server';
import { MemoryRouter, Outlet, Route, Routes } from 'react-router';
import { describe, expect, it, vi } from 'vitest';
import type { SettingsResponse } from '@/api/settings';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import TCPProbeFields, { probePortMeta, tcpProbeRows } from '@/components/tcp-probe-fields';
import type { PanelContext } from '@/layouts/PanelContext';
import GeneralSettings, { validateHeartbeatTimeout, validatePublicOrigin } from './GeneralSettings';

const sampleResponse: SettingsResponse = {
  active_origin: 'https://panel.viorka.example',
  settings: {
    revision: 12,
    panel_name: 'Viorka 生产控制面',
    public_origin: 'https://panel.viorka.example',
    heartbeat_timeout_seconds: 60,
    realtime_updates: true,
    offline_alert_minutes: 5,
    auto_backup: true,
    tcp_probe_targets: [
      '202.96.209.133:443',
      'icmp:202.106.0.20',
      '211.136.192.6:443',
      'icmp:1.1.1.1',
    ],
    tcp_probe_names: ['上海电信', '北京联通', '广州移动', 'Cloudflare'],
    tcp_probe_display_targets: null,
  },
};

function renderGeneral(overrides: Partial<PanelContext> = {}) {
  const context: PanelContext = {
    user: { id: 'u1', username: 'admin', role: 'admin' },
    csrf_token: 'csrf-token',
    expires_at: '2030-01-01T00:00:00Z',
    panelSettings: sampleResponse,
    settingsError: '',
    reloadSettings: vi.fn(async () => {}),
    updateSettings: vi.fn(),
    ...overrides,
  };
  return renderToStaticMarkup(
    <ToastStackProvider>
      <MemoryRouter initialEntries={['/settings?tab=general']}>
        <Routes>
          <Route element={<Outlet context={context} />}>
            <Route path="/settings" element={<GeneralSettings />} />
          </Route>
        </Routes>
      </MemoryRouter>
    </ToastStackProvider>,
  );
}

describe('GeneralSettings', () => {
  it('renders loading skeletons before initial settings arrive', () => {
    const html = renderGeneral({ panelSettings: null, settingsError: '' });
    expect(html).toContain('正在加载面板基础设置');
    expect(html).toContain('正在加载同步行为设置');
    expect(html).toContain('正在加载探测并发设置');
    expect(html).toContain('正在加载全局探测目标');
  });

  it('keeps unknown state disabled when settings fail to load', () => {
    const html = renderGeneral({
      panelSettings: null,
      settingsError: '无法读取面板设置，请重试。',
    });
    expect(html).toContain('尚未读取');
    expect(html).toContain('配置状态尚未读取');
    expect(html).toContain('重新读取');
    expect(html).toContain('disabled=""');
    expect(html).toMatch(/name="tcp_probe_concurrency"[^>]*value=""/);
  });

  it('shows default and saved concurrency limits for both target sources', () => {
    const legacy = renderGeneral();
    expect(legacy).toContain('普通模式并发数');
    expect(legacy).toContain('低资源模式并发数');
    expect(legacy).toContain('全局目标和节点独立目标');
    expect(legacy).toContain('保存探测并发');
    expect(legacy).toMatch(/name="tcp_probe_concurrency"[^>]*value="8"/);
    expect(legacy).toMatch(/name="tcp_probe_low_resource_concurrency"[^>]*value="2"/);
    const custom = renderGeneral({
      panelSettings: {
        ...sampleResponse,
        settings: {
          ...sampleResponse.settings,
          tcp_probe_concurrency: 30,
          tcp_probe_low_resource_concurrency: 1,
        },
      },
    });
    expect(custom).toMatch(/name="tcp_probe_concurrency"[^>]*value="30"/);
    expect(custom).toMatch(/name="tcp_probe_low_resource_concurrency"[^>]*value="1"/);
    expect(custom.match(/min="1" max="30" step="1"/g)).toHaveLength(2);
  });

  it('renders sections in priority order with presets, revision, and preview for admin', () => {
    const html = renderGeneral();
    const panelIndex = html.indexOf('面板标识与连接');
    const behaviorIndex = html.indexOf('运行与同步行为');
    const probeIndex = html.indexOf('全局延迟探测目标');
    expect(panelIndex).toBeGreaterThan(-1);
    expect(behaviorIndex).toBeGreaterThan(panelIndex);
    expect(probeIndex).toBeGreaterThan(behaviorIndex);

    expect(html).toContain('离线心跳超时快捷预设');
    expect(html).toContain('60s');
    expect(html).toContain('120s');
    expect(html).toContain('300s');
    expect(html).toContain('600s');
    expect(html).toContain('当前配置版本 Rev 12');
    expect(html).toContain('实时推送');
    expect(html).toContain('节点列表展示规则');
    expect(html).toContain('列表预览');
    expect(html).toContain('上海电信');
    expect(html).toContain('端口 :443');
    expect(html).toContain('默认端口');
    expect(html).not.toContain('>TCP<');
    expect(html).not.toContain('>ICMP<');
  });

  it('renders read-only notice and hides admin write actions for viewer', () => {
    const html = renderGeneral({
      user: { id: 'u2', username: 'viewer', role: 'viewer' },
    });
    expect(html).toContain('当前账号为只读权限，仅管理员可修改系统设置。');
    expect(html).not.toContain('保存面板设置');
    expect(html).not.toContain('保存全局目标');
    expect(html).not.toContain('保存探测并发');
    expect(html).not.toContain('离线心跳超时快捷预设');
  });

  it('shows search filter and custom display shortcuts when 6+ targets and custom mode are active', () => {
    const targets = [
      '202.96.209.133:443',
      'icmp:202.106.0.20',
      '211.136.192.6:443',
      'icmp:1.1.1.1',
      '8.8.8.8:53',
      'icmp:9.9.9.9',
    ];
    const html = renderGeneral({
      panelSettings: {
        ...sampleResponse,
        settings: {
          ...sampleResponse.settings,
          tcp_probe_targets: targets,
          tcp_probe_names: ['电信', '联通', '移动', 'CF', 'Google', 'Quad9'],
          tcp_probe_display_targets: ['202.96.209.133:443', 'icmp:202.106.0.20'],
        },
      },
    });
    expect(html).toContain('筛选探测目标');
    expect(html).toContain('选前 3 个');
    expect(html).toContain('清空勾选');
    expect(html).toContain('在节点列表展示此线路');
  });

  it('renders mobile move buttons and empty state in TCPProbeFields', () => {
    const emptyHtml = renderToStaticMarkup(
      <TCPProbeFields rows={[]} disabled={false} onChange={() => {}} />,
    );
    expect(emptyHtml).toContain('尚未配置延迟探测目标');

    const rows = tcpProbeRows(['202.96.209.133:443', 'icmp:1.1.1.1'], ['电信', 'CF']);
    const listHtml = renderToStaticMarkup(
      <TCPProbeFields rows={rows} disabled={false} onChange={() => {}} />,
    );
    expect(listHtml).toContain('上移电信');
    expect(listHtml).toContain('下移电信');
    expect(listHtml).toContain('端口 :443');
    expect(listHtml).toContain('默认端口');
    // Arc Button/Badge use unlayered CSS module display: inline-flex, so responsive hiding must use !important.
    expect(listHtml).toContain('sm:hidden!');
    expect(listHtml).toContain('max-sm:hidden!');
    expect(listHtml).not.toMatch(/class="[^"]*_(?:button|badge)_[^"]*\b(?:sm:hidden|hidden)(?!!)/);
  });
});

describe('GeneralSettings validation helpers', () => {
  it('validates public origins and HTTPS downgrade protection', () => {
    expect(validatePublicOrigin('https://panel.example.com', 'https://old.example.com')).toBe('');
    expect(validatePublicOrigin('http://localhost:8080', 'http://localhost:8080')).toBe('');
    expect(validatePublicOrigin('http://127.0.0.1:8080', '')).toBe('');
    expect(validatePublicOrigin('http://panel.example.com', '')).toContain('HTTPS');
    expect(validatePublicOrigin('http://localhost:8080', 'https://panel.example.com')).toContain(
      'HTTPS',
    );
    expect(validatePublicOrigin('https://panel.example.com/sub', '')).toContain('路径');
    expect(validatePublicOrigin('https://panel.example.com/', '')).toContain('末尾斜杠');
    expect(validatePublicOrigin('https://user:pass@panel.example.com', '')).toContain('认证信息');
  });

  it('validates heartbeat timeout seconds range', () => {
    expect(validateHeartbeatTimeout('60')).toBe('');
    expect(validateHeartbeatTimeout('3600')).toBe('');
    expect(validateHeartbeatTimeout('59')).toContain('60 至 3600');
    expect(validateHeartbeatTimeout('3601')).toContain('60 至 3600');
    expect(validateHeartbeatTimeout('90.5')).toContain('整数');
    expect(validateHeartbeatTimeout('')).toContain('请填写');
  });

  it('parses probe target port metadata without misleading protocol labels', () => {
    expect(probePortMeta('')).toEqual({ kind: 'empty', label: '待填写' });
    expect(probePortMeta('1.1.1.1')).toEqual({ kind: 'default', label: '默认端口' });
    expect(probePortMeta('2606:4700::1111')).toEqual({ kind: 'default', label: '默认端口' });
    expect(probePortMeta('202.96.209.133:443')).toEqual({ kind: 'port', label: '端口 :443' });
    expect(probePortMeta('[2606:4700::1111]:443')).toEqual({ kind: 'port', label: '端口 :443' });
    expect(probePortMeta('1.1.1.1:70000')).toEqual({ kind: 'invalid', label: '端口无效' });
    expect(probePortMeta('1.1.1.1:abc')).toEqual({ kind: 'invalid', label: '端口无效' });
    expect(probePortMeta('1.1.1.1:')).toEqual({ kind: 'invalid', label: '端口无效' });
  });
});

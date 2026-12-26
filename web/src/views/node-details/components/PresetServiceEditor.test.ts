import { describe, expect, it } from 'vitest';
import type { EngineService } from '@/api/engines';
import type { ProtocolPreset } from '@/api/protocol-presets';
import { hysteria2Issue } from './Hysteria2Fields';
import { hoppingIssue, parseHoppingPorts } from './hopping';
import { presetIssue } from './PresetPicker';
import { referenceService, sharedEntryNotice, sharedPresetSupported } from './PresetServiceEditor';

const preset: ProtocolPreset = {
  id: 'shared',
  created_at: '',
  referenceable: true,
  reference_issues: { 'sing-box': '', xray: '', realm: '仅支持转发' },
  config: {
    name: 'VLESS 443',
    protocol: 'vless',
    port: 443,
    transport: 'tcp',
    security: 'reality',
    site: 'external',
    target: '[2001:db8::1]:8443',
    server_name: 'example.com',
    short_ids: ['aabb'],
    fingerprint: 'chrome',
    certificate: '',
    cdn_host: '',
    path: '',
  },
};
const service: EngineService = {
  id: 'service',
  name: '',
  enabled: false,
  pending_delete: false,
  listen_host: '127.0.0.1',
  listen_port: 9443,
  target_host: '',
  target_port: 0,
  server_name: '',
  public_host: 'node.example.com',
  public_port: 10443,
};

describe('protocol reference', () => {
  it('按节点地区和所选协议配置的完整名称命名，切换配置时保留原始节点名', () => {
    const selected = { ...preset, config: { ...preset.config, name: 'VLESS+REALITY+8443' } };
    const first = referenceService(service, selected, '甲骨文AMD', 'sing-box', 'JP');
    expect(first.name).toBe('🇯🇵甲骨文AMD-VLESS+REALITY+8443');
    const next = referenceService(first, preset, '甲骨文AMD', 'sing-box', 'JP');
    expect(next.name).toBe('🇯🇵甲骨文AMD-VLESS 443');
  });

  it('inherits shared configuration while preserving node address, mapping and state', () => {
    expect(referenceService(service, preset, '香港节点')).toEqual({
      ...service,
      preset_id: 'shared',
      name: '香港节点-VLESS 443',
      listen_port: 443,
      target_host: '2001:db8::1',
      target_port: 8443,
      server_name: 'example.com',
    });
    expect(service.listen_port).toBe(9443);
  });
  it('uses per-engine server decisions and refuses unconfirmed capability', () => {
    expect(presetIssue(preset, 'sing-box')).toBe('');
    expect(presetIssue(preset, 'realm')).toBe('仅支持转发');
    expect(presetIssue(preset, 'unknown')).not.toBe('');
    expect(
      presetIssue(
        { ...preset, reference_issues: { xray: '尚未接入 XHTTP', 'sing-box': '不支持 XHTTP' } },
        'xray',
      ),
    ).toBe('尚未接入 XHTTP');
  });
});

describe('sing-box 个人凭据', () => {
  it.each(['vless', 'hysteria2', 'tuic', 'socks5', 'http'] as const)(
    '允许 %s 共享入口',
    (protocol) => {
      expect(sharedPresetSupported('sing-box', { ...preset.config, protocol })).toBe(true);
    },
  );

  it.each([
    ['aes-128-gcm', true],
    ['aes-256-gcm', true],
    ['chacha20-ietf-poly1305', true],
    ['2022-blake3-aes-128-gcm', true],
    ['2022-blake3-aes-256-gcm', true],
    ['2022-blake3-chacha20-poly1305', false],
    ['none', false],
  ] as const)('按实际支持范围处理 Shadowsocks %s', (method, supported) => {
    const config = { ...preset.config, protocol: 'shadowsocks', method } as const;
    expect(sharedPresetSupported('sing-box', config)).toBe(supported);
    expect(sharedPresetSupported('xray', config)).toBe(false);
    const selection = referenceService(
      { ...service, shared_users: true },
      { ...preset, config },
      'node',
      'sing-box',
    );
    expect(selection.shared_users === true).toBe(supported);
  });

  it('未检测到共享开户能力时将禁用说明放入 Tooltip 而非行内描述', () => {
    expect(
      sharedEntryNotice({
        editing: false,
        engine: 'sing-box',
        capabilities: { singbox_users_capable: false, singbox_metering: false },
        mayCreateShared: false,
        sharedUsers: false,
      }),
    ).toEqual({
      disabled: true,
      tooltip:
        '当前节点未检测到共享开户能力。请在「更多操作」的「共享开户与按用户计量」中查看环境要求。',
    });

    expect(
      sharedEntryNotice({
        editing: false,
        engine: 'sing-box',
        capabilities: { singbox_users_capable: true, singbox_metering: true },
        mayCreateShared: true,
        sharedUsers: true,
      }),
    ).toEqual({
      disabled: false,
      description: '分别统计每位用户的用量。授权批次生效时会重启当前实例，并中断该实例的现有连接。',
    });
  });
});

it('switching a preset resets explicit overrides, including values equal to its defaults', () => {
  const overridden = { ...service, port_override: 443, sni_override: 'example.com' };
  const next = referenceService(overridden, preset, '香港节点');
  expect(next.port_override).toBeUndefined();
  expect(next.sni_override).toBeUndefined();
  expect(next.listen_port).toBe(preset.config.port);
  expect(next.server_name).toBe(preset.config.server_name);
  expect(overridden.port_override).toBe(443);
});

it('references an SS preset without retaining a VLESS handshake target or SNI', () => {
  const next = referenceService(
    { ...service, target_host: 'old.example', target_port: 443, server_name: 'old.example' },
    {
      ...preset,
      config: {
        ...preset.config,
        protocol: 'shadowsocks',
        method: 'aes-256-gcm',
        port: 8388,
        target: '',
        server_name: '',
      },
    },
    'node',
  );
  expect(next).toMatchObject({
    preset_id: preset.id,
    protocol: 'shadowsocks',
    method: 'aes-256-gcm',
    listen_port: 8388,
    target_host: '',
    target_port: 0,
    server_name: '',
  });
});

it('requires the matching node capability before referencing TUIC', () => {
  const tuic: ProtocolPreset = {
    ...preset,
    config: { ...preset.config, protocol: 'tuic', transport: 'quic', security: 'tls' },
    reference_issues: { 'sing-box': '', xray: 'TUIC v5 仅支持 sing-box 引擎' },
  };
  expect(presetIssue(tuic, 'sing-box', { hysteria2_capable: true })).toContain('UDP');
  expect(presetIssue(tuic, 'sing-box', { tuic_capable: true })).toContain('面板证书');
  expect(presetIssue(tuic, 'sing-box', { tuic_capable: true, certificate_capable: true })).toBe('');
  expect(presetIssue(tuic, 'xray', { tuic_capable: true })).toContain('sing-box');
});

it.each(['hysteria2', 'tuic'] as const)(
  'keeps the service SNI for the same certificate in %s',
  (protocol) => {
    const chosen: ProtocolPreset = {
      ...preset,
      config: {
        ...preset.config,
        protocol,
        transport: 'quic',
        security: 'tls',
        target: '',
        server_name: '',
      },
    };
    const previous: EngineService = {
      ...service,
      protocol: 'tuic',
      certificate_id: 'cert_tokyo',
      certificate_source: 'panel',
      server_name: 'jp.example',
    };
    const next = referenceService(previous, chosen, 'node', 'sing-box');
    expect(next).toMatchObject({
      protocol,
      certificate_id: 'cert_tokyo',
      certificate_source: 'panel',
      server_name: 'jp.example',
      sni_override: undefined,
    });
    const bound = {
      ...chosen,
      config: { ...chosen.config, certificate_id: 'cert_edge', certificate_domains: ['*.example'] },
    };
    const switched = referenceService(next, bound, 'node', 'sing-box');
    expect(switched).toMatchObject({
      protocol,
      certificate_source: 'panel',
      certificate_id: 'cert_edge',
      server_name: '',
      sni_override: undefined,
    });
    const fromReality = referenceService(
      { ...service, sni_override: 'sni.example' },
      bound,
      'node',
      'sing-box',
    );
    expect(fromReality.sni_override).toBeUndefined();
    expect(fromReality.server_name).toBe('');
    expect(referenceService(next, preset, 'node').certificate_id).toBeUndefined();
  },
);

it.each(['socks5', 'http'] as const)(
  'checks the %s capability and clears incompatible protocol fields',
  (protocol) => {
    const selected: ProtocolPreset = {
      ...preset,
      config: { ...preset.config, protocol, port: 1080, security: '', target: '', server_name: '' },
    };
    expect(presetIssue(selected, 'sing-box', { tuic_capable: true })).toContain('入站能力');
    expect(presetIssue(selected, 'xray', { [`${protocol}_capable`]: true })).toBe('');
    const fromQuic: EngineService = {
      ...service,
      protocol: 'tuic',
      certificate_source: 'panel',
      certificate_id: 'old',
    };
    expect(referenceService(fromQuic, selected, 'node')).toMatchObject({
      protocol,
      listen_port: 1080,
      certificate_id: undefined,
      certificate_source: undefined,
      server_name: '',
      target_host: '',
      target_port: 0,
    });
  },
);

describe('Hysteria2 端口跳跃', () => {
  const hy2 = {
    ...service,
    protocol: 'hysteria2' as const,
    listen_host: '0.0.0.0',
    hopping_ports: '20000-30000,40000',
    hop_interval: 30,
  };

  it('只在 Hysteria2 配置间保留服务自己的范围和间隔', () => {
    const ref = { ...preset, config: { ...preset.config, protocol: 'hysteria2' as const } };
    expect(referenceService(hy2, ref, 'node')).toMatchObject({
      hopping_ports: hy2.hopping_ports,
      hop_interval: 30,
    });
    expect(referenceService(hy2, preset, 'node')).toMatchObject({
      hopping_ports: undefined,
      hop_interval: undefined,
    });
    expect(referenceService(service, ref, 'node').hopping_ports).toBeUndefined();
  });

  it('检查能力、公网地址、区间和间隔的上下限', () => {
    expect(hoppingIssue(service, false)).toBeUndefined();
    expect(hoppingIssue(hy2)).toContain('Agent');
    expect(hoppingIssue({ ...hy2, public_host: '' }, true)).toContain('公网');
    for (const seconds of [0, 4, 5.5, 86401]) {
      expect(hoppingIssue({ ...hy2, hop_interval: seconds }, true)).toContain('间隔');
    }
    for (const seconds of [5, 30, 86400]) {
      expect(hoppingIssue({ ...hy2, hop_interval: seconds }, true)).toBeUndefined();
    }
    expect(parseHoppingPorts(hy2.hopping_ports)?.count).toBe(10002);
    expect(parseHoppingPorts('1-65535')?.ranges).toHaveLength(1);
    for (const raw of [
      '',
      '1',
      '0,1',
      '01,2',
      '2-1',
      '3-4,4',
      '5,6,',
      '9-65536',
      Array.from({ length: 17 }, (_, i) => i + 1).join(','),
    ]) {
      expect(hoppingIssue({ ...hy2, hopping_ports: raw }, true)).toContain('端口');
    }
  });
});

describe('Hysteria2 网站伪装与流量混淆', () => {
  const ref = { ...preset, config: { ...preset.config, protocol: 'hysteria2' as const } };
  const hy2 = referenceService(service, ref, 'node');

  it('默认关闭，切换为其他协议时删除全部相关参数', () => {
    expect(hy2.masquerade).toBeUndefined();
    expect(hy2.obfs).toBeUndefined();
    expect(hysteria2Issue(hy2)).toBeUndefined();
    const configured = {
      ...hy2,
      masquerade: 'static' as const,
      masquerade_title: 'Welcome',
      masquerade_body: 'Hello\nWorld',
      obfs: 'salamander' as const,
    };
    expect(referenceService(configured, ref, 'node')).toMatchObject({
      masquerade: 'static',
      masquerade_title: 'Welcome',
      masquerade_body: 'Hello\nWorld',
      obfs: 'salamander',
    });
    const other = referenceService(configured, preset, 'node');
    expect(JSON.stringify(other)).not.toMatch(/masquerade|obfs/);
    expect(hysteria2Issue(configured, false, false)?.description).toContain('Agent');
    expect(hysteria2Issue(configured, false, true)).toBeUndefined();
    expect(
      hysteria2Issue({ ...configured, masquerade_body: 'unsafe\ttext' }, false, true),
    ).toBeDefined();
    expect(hysteria2Issue({ ...hy2, obfs: 'salamander' }, false, true)).toBeUndefined();
  });

  it('反向代理只接受公网 HTTPS 域名和默认端口', () => {
    const check = (url: string) =>
      hysteria2Issue({ ...hy2, masquerade: 'proxy', masquerade_url: url }, false, true);
    expect(check('https://www.example.com')).toBeUndefined();
    expect(check('https://www.example.com:443/')).toBeUndefined();
    for (const url of [
      '',
      'https://localhost',
      'https://127.0.0.1',
      'https://0x7f.1',
      'https://example.internal',
      'https://[::1]',
      'http://www.example.com',
      'https://user:token@www.example.com',
      'https://www.example.com/?a=1',
      'https://www.example.com/#fragment',
      'https://www.example.com:8443',
      'https://www.example.com/path',
      'https://www.example.com/..',
      'https://bad-.tld',
    ])
      expect(check(url)?.title).toContain('反向代理');
  });
});

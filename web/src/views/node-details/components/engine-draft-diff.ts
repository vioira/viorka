import { type EngineDraft, type EngineService, outboundIPModeLabels } from '@/api/engines';
import type { RouteRule } from '@/api/outbounds';

export interface DraftChange {
  id: string;
  engineId: string;
  resource: 'service' | 'rule' | 'routing' | 'egress';
  resourceId: string;
  protocol?: string;
  name: string;
  kind: '新增' | '删除' | '修改';
  fields: { key: string; label: string; before: string; after: string }[];
}

const serviceFields: [keyof EngineService, string][] = [
  ['name', '名称'],
  ['enabled', '启用状态'],
  ['preset_id', '协议配置'],
  ['protocol', '入站协议'],
  ['method', '加密方式'],
  ['certificate_source', '证书来源'],
  ['certificate_id', '证书标识'],
  ['listen_host', '监听地址'],
  ['listen_port', '监听端口'],
  ['port_override', '覆盖端口'],
  ['target_override', '覆盖握手目标'],
  ['sni_override', '覆盖服务器名称'],
  ['target_host', '目标地址'],
  ['target_port', '目标端口'],
  ['server_name', '服务器名称'],
  ['public_host', '公网地址'],
  ['public_port', '公网端口'],
  ['masquerade', '网站伪装'],
  ['masquerade_title', '页面标题'],
  ['masquerade_body', '页面正文'],
  ['masquerade_url', '反向代理地址'],
  ['obfs', '流量混淆'],
  ['hopping_ports', '跳跃端口范围'],
  ['hop_interval', '跳跃间隔（秒）'],
];
const ruleFields: [keyof RouteRule, string][] = [
  ['name', '名称'],
  ['enabled', '启用状态'],
  ['inbound', '入站服务'],
  ['domain', '域名'],
  ['domain_suffix', '域名后缀'],
  ['ip_cidr', 'IP 网段'],
  ['geoip', 'GeoIP'],
  ['geosite', 'GeoSite'],
  ['port', '端口'],
  ['port_range', '端口范围'],
  ['network', '传输协议'],
  ['outbound', '出口'],
  ['match_all', '匹配全部'],
];
function display(value: unknown, key: PropertyKey): string {
  if (key === 'masquerade' && value === 'static') return '静态页面';
  if (key === 'masquerade' && value === 'proxy') return 'HTTPS 反向代理';
  if (key === 'obfs' && value === 'salamander') return 'Salamander';
  if (value === undefined || value === null || value === '' || value === 0) return '未设置';
  if (typeof value === 'boolean') return value ? '启用' : '停用';
  if (Array.isArray(value)) return value.length ? value.join('、') : '未设置';
  return String(value);
}
function fields<T>(before: T | undefined, after: T | undefined, labels: [keyof T, string][]) {
  return labels.flatMap(([key, label]) => {
    const oldValue = before ? display(before[key], key) : '无';
    const newValue = after ? display(after[key], key) : '无';
    return oldValue === newValue
      ? []
      : [{ key: String(key), label, before: oldValue, after: newValue }];
  });
}

// Compare public configuration only. Draft counters and audit metadata are not changes.
export function engineDraftChanges(
  engineId: string,
  draft: EngineDraft,
  published: EngineDraft | null,
): DraftChange[] {
  const changes: DraftChange[] = [];
  const oldMode = published?.outbound_ip_mode ?? 'dual_stack';
  const nextMode = draft.outbound_ip_mode ?? 'dual_stack';
  if (oldMode !== nextMode) {
    changes.push({
      id: 'egress',
      engineId,
      resource: 'egress',
      resourceId: 'egress',
      name: '引擎出站',
      kind: published ? '修改' : '新增',
      fields: [
        {
          key: 'outbound_ip_mode',
          label: '出站 IP 模式',
          before: published ? outboundIPModeLabels[oldMode] : '无',
          after: outboundIPModeLabels[nextMode],
        },
      ],
    });
  }
  const oldServices = published?.services ?? [];
  const nextServices = draft.services.filter((service) => !service.pending_delete);
  for (const [id, service] of new Map(
    [...oldServices, ...nextServices].map((service) => [service.id, service]),
  )) {
    const before = oldServices.find((service) => service.id === id);
    const after = nextServices.find((service) => service.id === id);
    const changed = fields(before, after, serviceFields);
    if (Boolean(before?.shared_users) !== Boolean(after?.shared_users)) {
      changed.push({
        key: 'shared_users',
        label: '凭据模式',
        before: before ? (before.shared_users ? '个人凭据' : '服务凭据') : '无',
        after: after ? (after.shared_users ? '个人凭据' : '服务凭据') : '无',
      });
    }
    if (changed.length)
      changes.push({
        id: `service-${id}`,
        engineId,
        resource: 'service',
        resourceId: id,
        protocol: service.protocol,
        name: service.name,
        kind: !before ? '新增' : !after ? '删除' : '修改',
        fields: changed,
      });
  }
  const oldRouting = published?.routing;
  const nextRouting = draft.routing;
  const routingFields = fields(oldRouting, nextRouting, [
    ['outbound_ids', '引用出口'],
    ['final', '默认出口'],
    ['sniff', '协议嗅探'],
  ]);
  const oldRules = oldRouting?.rules ?? [];
  const nextRules = nextRouting?.rules ?? [];
  if (oldRules.map((rule) => rule.id).join(',') !== nextRules.map((rule) => rule.id).join(',')) {
    routingFields.push({
      key: 'rules',
      label: '规则顺序',
      before: oldRules.map((r) => r.name).join(' → ') || '无',
      after: nextRules.map((r) => r.name).join(' → ') || '无',
    });
  }
  if (routingFields.length)
    changes.push({
      id: 'routing',
      engineId,
      resource: 'routing',
      resourceId: 'routing',
      name: '分流配置',
      kind: !oldRouting ? '新增' : !nextRouting ? '删除' : '修改',
      fields: routingFields,
    });
  for (const [id, rule] of new Map([...oldRules, ...nextRules].map((rule) => [rule.id, rule]))) {
    const before = oldRules.find((rule) => rule.id === id);
    const after = nextRules.find((rule) => rule.id === id);
    const changed = fields(before, after, ruleFields);
    if (changed.length)
      changes.push({
        id: `rule-${id}`,
        engineId,
        resource: 'rule',
        resourceId: id,
        name: `分流规则：${rule.name}`,
        kind: !before ? '新增' : !after ? '删除' : '修改',
        fields: changed,
      });
  }
  return changes;
}

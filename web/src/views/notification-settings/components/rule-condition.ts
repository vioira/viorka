import { type AlertRule, metricLabels } from '@/api/alerts';
import { formatByteRate, formatBytes, GB, MB } from '@/utils/byte-units';

export type Scope = 'all' | 'some' | 'category';

export function scopeOf(rule: AlertRule): Scope {
  if (rule.categories?.length) return 'category';
  return rule.nodes.length ? 'some' : 'all';
}

// Keep inactive choices in the editor only. Saving an empty positive selection
// would silently turn a restricted rule into an all-server rule.
export function scopedRule(rule: AlertRule, scope: Scope): AlertRule | null {
  const { nodes, categories, exclude_nodes, exclude_categories, ...rest } = rule;
  if (scope === 'some' && !nodes.length) return null;
  if (scope === 'category' && !categories?.length) return null;
  return {
    ...rest,
    nodes: scope === 'some' ? nodes : [],
    categories: scope === 'category' ? categories : undefined,
    exclude_nodes: scope !== 'some' && exclude_nodes?.length ? exclude_nodes : undefined,
    exclude_categories:
      scope !== 'some' && exclude_categories?.length ? exclude_categories : undefined,
  };
}

export function trafficThreshold(rule: Pick<AlertRule, 'metric' | 'mode' | 'threshold_base'>) {
  if (rule.metric === 'upload' || rule.metric === 'download') {
    return { unit: 'MB/s', scale: rule.threshold_base === 1024 ? 1 : 1e6 / MB };
  }
  if (rule.metric === 'monthly' && rule.mode === 'gb') {
    return { unit: 'GB', scale: rule.threshold_base === 1024 ? 1 : 1e9 / GB };
  }
  return undefined;
}

export function ruleCondition(rule: AlertRule, includeMetric = false) {
  if (rule.metric === 'offline') return `持续离线 ${rule.window_minutes} 分钟`;
  const traffic = trafficThreshold(rule);
  const threshold = !traffic
    ? `${rule.threshold} ${rule.metric === 'probe_latency' ? 'ms' : '%'}`
    : traffic.unit === 'GB'
      ? formatBytes(rule.threshold * traffic.scale * GB)
      : formatByteRate(rule.threshold * traffic.scale * MB);
  if (rule.metric === 'monthly') {
    return `${includeMetric ? '月流量用量' : '用量'} ≥ ${threshold}`;
  }
  const metric = includeMetric ? metricLabels[rule.metric] : '';
  const samples = rule.mode === 'all' ? '所有样本' : '平均值';
  return `${rule.window_minutes} 分钟内${metric}${samples} > ${threshold}`;
}

export function ruleScope(rule: AlertRule) {
  if (rule.nodes.length) return `${rule.nodes.length} 台指定服务器`;
  const scope = rule.categories?.length
    ? `匹配 ${rule.categories.length} 个分组或标签`
    : '全部服务器（含后续新增）';
  const excluded = [];
  if (rule.exclude_nodes?.length) excluded.push(`${rule.exclude_nodes.length} 台服务器`);
  if (rule.exclude_categories?.length)
    excluded.push(`${rule.exclude_categories.length} 个分组或标签`);
  return excluded.length ? `${scope}，排除 ${excluded.join('、')}` : scope;
}

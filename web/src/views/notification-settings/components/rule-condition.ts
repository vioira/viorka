import { type AlertRule, metricLabels } from '@/api/alerts';
import { formatByteRate, formatBytes, GB, MB } from '@/utils/byte-units';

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
  if (rule.categories?.length) return `匹配 ${rule.categories.length} 个分组或标签`;
  return rule.nodes.length ? `${rule.nodes.length} 台指定服务器` : '全部节点（含后续新增）';
}

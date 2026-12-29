const trafficQualityLabels: Record<string, string> = {
  baseline: '刚建立基线',
  partial: '采样不完整',
  counter_reset: '计数器已重置',
  identity_changed: '节点重启或网卡身份变化',
  period_gap: '存在采集间隔',
  boundary_estimated: '周期边界存在未计入流量',
  mixed_filter: '网卡过滤规则已变化',
  persist_failed: '本地保存失败',
  unknown: '未知',
};

export function isTrafficQualityFlag(flag: unknown): flag is string {
  return typeof flag === 'string' && Object.hasOwn(trafficQualityLabels, flag);
}

export function trafficQualityText(flags?: string[]) {
  return flags?.map((flag) => trafficQualityLabels[flag] ?? flag).join('，') ?? '';
}

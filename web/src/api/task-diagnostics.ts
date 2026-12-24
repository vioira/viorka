import { ApiError } from './client';

export type TaskRelayProbe = {
  source: 'manual' | 'auto' | 'legacy' | 'legacy_auto';
  listen?: string;
  dial?: string;
};

export function validTaskProbe(operation: string, probe?: TaskRelayProbe) {
  return (
    probe === undefined ||
    (operation === 'engine.inspect' &&
      !!probe &&
      ['manual', 'auto', 'legacy', 'legacy_auto'].includes(probe.source) &&
      (probe.listen === undefined || typeof probe.listen === 'string') &&
      (probe.dial === undefined || typeof probe.dial === 'string'))
  );
}

export function relayProbeIssue(state: string, probe?: TaskRelayProbe) {
  if (state !== 'succeeded' || !probe) return;
  if (!probe.listen || !probe.dial) return '结果未知';
  if (probe.listen !== 'passed' || probe.dial !== 'passed') return '探测异常';
}

export const engineStages: Record<string, string> = {
  prepare: '准备执行',
  verify_binary: '验证引擎程序',
  install_dependencies: '安装系统依赖',
  download: '下载安装包',
  checksum: '校验安装包',
  extract: '解压安装包',
  install_binary: '安装二进制',
  install_service: '安装系统服务',
  backup: '备份旧版本',
  validate: '校验配置',
  preflight: '部署预检',
  apply_config: '写入配置',
  start: '启动引擎',
  stop: '停止引擎',
  enable: '启用开机自启',
  disable: '关闭开机自启',
  inspect: '检查引擎',
  health: '健康检查',
  rollback: '恢复旧版本',
  persist_state: '保存引擎状态',
  persist_result: '保存任务结果',
};
export type EngineDiagnostic = {
  stage: string;
  message: string;
  interrupted: boolean;
  http_status?: number;
  exit_code?: number;
};

export function parseEngineDiagnostic(result: unknown): EngineDiagnostic | undefined {
  if (!result || typeof result !== 'object' || !('engine' in result)) return undefined;
  const engine = result.engine;
  if (!engine || typeof engine !== 'object' || !('diagnostic' in engine)) return undefined;
  const diagnostic = engine.diagnostic as EngineDiagnostic | null;
  if (
    !diagnostic ||
    typeof diagnostic.stage !== 'string' ||
    !Object.hasOwn(engineStages, diagnostic.stage) ||
    typeof diagnostic.message !== 'string' ||
    [...diagnostic.message].length < 1 ||
    [...diagnostic.message].length > 512 ||
    /\p{Cc}/u.test(diagnostic.message) ||
    typeof diagnostic.interrupted !== 'boolean' ||
    (diagnostic.http_status !== undefined &&
      (!Number.isInteger(diagnostic.http_status) ||
        diagnostic.http_status < 100 ||
        diagnostic.http_status > 599)) ||
    (diagnostic.exit_code !== undefined &&
      (!Number.isInteger(diagnostic.exit_code) ||
        diagnostic.exit_code < 0 ||
        diagnostic.exit_code > 255))
  ) {
    throw new ApiError('任务诊断格式无效，请刷新重试。', 'invalid-response');
  }
  return diagnostic;
}

const updateStages: Record<string, string> = {
  prepare: '准备更新',
  download_signature: '下载签名',
  download_binary: '下载更新包',
  verify_signature: '验证发布签名',
  verify_digest: '校验更新包摘要',
  check_version: '检查候选版本',
  check_config: '检查节点配置',
  activate: '切换新版 Agent',
  rollback: '恢复旧版 Agent',
};
const updateReasons: Record<string, string> = {
  network: '网络连接失败，请检查下载线路',
  dns: '域名解析失败，请检查节点 DNS',
  tls: '证书验证失败，请检查下载源的 HTTPS 证书',
  timeout: '等待超时，请检查节点连接',
  http: '下载源返回 HTTP 错误',
  too_large: '文件超过大小限制，请核对下载源',
  redirect: '下载源重定向到了未获准的地址，请更换下载源',
  address: '下载代理必须解析到公网地址，请检查代理配置',
  invalid: '校验未通过，请核对发布文件或节点配置',
  io: '文件读写失败，请检查磁盘和权限',
  locked: '安装器正在使用更新目录，请稍后重试',
  service: '管理服务配置与安装记录不符，请检查服务',
  version: '当前运行版本与更新条件不符，请刷新节点状态',
  start: '启动或健康检查失败，请检查 Agent 服务',
  interrupted: '切换期间进程中断，请核对节点版本',
};
export type UpdateDiagnostic = { stage: string; reason: string; http_status?: number };
export function parseUpdateDiagnostic(raw: unknown): UpdateDiagnostic | undefined {
  if (raw === undefined) return undefined;
  const d = raw as UpdateDiagnostic | null;
  if (
    !d ||
    typeof d.stage !== 'string' ||
    typeof d.reason !== 'string' ||
    !Object.hasOwn(updateStages, d.stage) ||
    !Object.hasOwn(updateReasons, d.reason) ||
    (d.reason === 'http'
      ? !Number.isInteger(d.http_status) || (d.http_status ?? 0) < 100 || (d.http_status ?? 0) > 599
      : d.http_status !== undefined)
  ) {
    throw new ApiError('Agent 更新诊断格式无效，请刷新重试。', 'invalid-response');
  }
  return d;
}
export function updateDiagnosticFromResult(result: unknown) {
  return result && typeof result === 'object' && 'update_diagnostic' in result
    ? parseUpdateDiagnostic(result.update_diagnostic)
    : undefined;
}
export function updateFailureNote(d: UpdateDiagnostic, code: string) {
  const reason = d.http_status
    ? `下载源返回 HTTP ${d.http_status}，请检查下载代理或发布文件`
    : updateReasons[d.reason];
  const recovery =
    code === 'update_rolled_back'
      ? '。已恢复旧版 Agent'
      : code === 'update_rollback_failed'
        ? '。回滚失败，请登录节点检查服务'
        : '';
  return `${updateStages[d.stage]}失败，${reason}${recovery}。`;
}

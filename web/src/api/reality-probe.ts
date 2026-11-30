import { apiRequest } from './client';

export interface RealityCandidate {
  domain: string;
  category: string;
}
export interface ProbeOptions {
  catalog: RealityCandidate[];
  nodes: Record<string, string>;
}
export interface ProbeResult {
  successes: number;
  average_ms: number;
  names: string[];
  failure: string;
}
export const probeOptions = (signal: AbortSignal) =>
  apiRequest<ProbeOptions>('/reality-probe/options', { signal });
export function probeTarget(
  target: string,
  serverName: string,
  catalog: boolean,
  nodeId: string,
  csrfToken: string,
  signal: AbortSignal,
) {
  return apiRequest<ProbeResult>('/reality-probe', {
    method: 'POST',
    csrfToken,
    signal,
    json: { node_id: nodeId, probe: { target, server_name: serverName, catalog } },
  });
}
export const probeReason = (code: string) =>
  ({
    dns: '域名解析失败',
    address: '目标地址不可用于公网检测',
    connect: '连接失败',
    timeout: '连接超时',
    tls: 'TLS 1.3 握手失败',
    certificate: '证书验证失败',
    h2: '未协商 HTTP/2',
    names: '证书没有可用域名',
    busy: '节点检测繁忙',
  })[code] ?? '检测失败';

import { isPlainProxy } from '@/api/protocol-presets';
import type { ServiceItem } from '@/api/proxy-services';
import type { serviceCards } from '@/hooks/snapshot-models';
import { validHost } from '@/utils/endpoint-host';

export const endpoint = (host: string, port: number) =>
  host && port ? `${host.includes(':') ? `[${host}]` : host}:${port}` : '未配置';

const runtimeLabels = {
  unknown: '未知',
  running: '运行中',
  degraded: '异常',
  stopped: '已停止',
  unpublished: '未发布',
};
const configLabels = {
  pending_delete: '待删除',
  draft: '草稿未发布',
  failed: '应用失败',
  pending: '待同步',
  synced: '已同步',
  unpublished: '未发布',
};

type Card = ReturnType<typeof serviceCards>['items'][number];
export function serviceRow<T extends ServiceItem | Card>(item: T) {
  const { runtime, configuration, ...rest } = item;
  const { service } = rest;
  const directEndpoint =
    !service.public_host && isPlainProxy(service.protocol) && validHost(service.listen_host)
      ? endpoint(service.listen_host, service.listen_port)
      : endpoint(service.public_host, service.public_port);
  return {
    ...rest,
    name: service.name,
    endpoint: item.published_endpoint?.host
      ? endpoint(item.published_endpoint.host, item.published_endpoint.port)
      : directEndpoint,
    runtime: runtimeLabels[runtime],
    configuration: configLabels[configuration],
  };
}
export type ServiceRow = ReturnType<typeof serviceRow<ServiceItem>>;

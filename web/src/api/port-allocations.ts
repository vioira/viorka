import { apiRequest } from './client';

export interface PortMapping {
  public_host: string;
  public_port: number;
  private_host: string;
  private_port: number;
  transport: 'tcp' | 'udp';
  owner: 'provider' | 'node' | 'manual';
  state: 'assigned' | 'active' | 'inactive';
  provider_name?: string;
  note?: string;
}
export interface PortAllocation extends PortMapping {
  id: string;
}
export interface PortAllocationPage {
  items: PortAllocation[];
  next_cursor: string;
}
const collection = (node: string) => `/nodes/${encodeURIComponent(node)}/port-allocations`;
export const listPorts = (node: string, available: boolean, after: string, signal: AbortSignal) =>
  apiRequest<PortAllocationPage>(
    available ? `/nodes/${encodeURIComponent(node)}/available-ports` : collection(node),
    { signal, query: { after, limit: 100 } },
  );
export function savePorts(
  node: string,
  id: string,
  value: PortMapping,
  count: number,
  csrfToken: string,
) {
  if (count > 1)
    return apiRequest<PortAllocationPage>(`${collection(node)}/import`, {
      method: 'POST',
      json: { ...value, count },
      csrfToken,
    });
  return apiRequest<PortAllocation>(collection(node) + (id ? `/${encodeURIComponent(id)}` : ''), {
    method: id ? 'PUT' : 'POST',
    json: value,
    csrfToken,
  });
}
export const deletePort = (node: string, id: string, csrfToken: string) =>
  apiRequest(`${collection(node)}/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    csrfToken,
    responseType: 'void',
  });

export function portEndpoint(host: string, port: number) {
  return `${host.includes(':') ? `[${host}]` : host}:${port}`;
}

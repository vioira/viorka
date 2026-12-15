import type { Session } from './auth';
import { apiRequest } from './client';
import { readAllPages } from './pagination';
export interface OutboundConfig {
  id: string;
  name: string;
  type: 'vless' | 'socks' | 'http' | 'shadowsocks';
  server: string;
  server_port: number;
  method?: string;
  username?: string;
  password?: string;
  uuid?: string;
  tls?: boolean;
  server_name?: string;
  public_key?: string;
  short_id?: string;
  flow?: string;
  fingerprint?: string;
}
export interface Outbound {
  id: string;
  version: number;
  config: OutboundConfig;
  has_password: boolean;
  has_uuid: boolean;
  references: number;
}
export interface OutboundImpact {
  node_id: string;
  node_name: string;
  engine_id: string;
  state: string;
  draft_only: boolean;
  requires_agent_upgrade?: boolean;
}
export interface OutboundPreview {
  impacts: OutboundImpact[];
  confirmation: string;
}
export interface RouteRule {
  id: string;
  name: string;
  enabled: boolean;
  inbound?: string[];
  domain?: string[];
  domain_suffix?: string[];
  ip_cidr?: string[];
  geoip?: string[];
  geosite?: string[];
  port?: number[];
  port_range?: string[];
  network?: string[];
  outbound: string;
  match_all: boolean;
}
export type GeoKind = 'geosite' | 'geoip';
export interface GeoCatalogSource {
  revision: string;
  codes: string[];
  built_in: string[];
}
export type RoutingGeoCatalog = Record<GeoKind, GeoCatalogSource>;
export const getRoutingGeoCatalog = (signal: AbortSignal) =>
  apiRequest<RoutingGeoCatalog>('/routing/geo-catalog', { signal });

export interface EngineRouting {
  outbound_ids: string[];
  rules: RouteRule[];
  final: string;
  sniff: boolean;
}
export const defaultRouting = (): EngineRouting => ({
  outbound_ids: [],
  rules: [],
  final: 'direct',
  sniff: true,
});
export const newOutbound = (): OutboundConfig => ({
  id: '',
  name: '',
  type: 'vless',
  server: '',
  server_port: 443,
  tls: true,
  uuid: '',
  server_name: '',
  public_key: '',
  short_id: '',
  flow: 'xtls-rprx-vision',
  fingerprint: 'chrome',
});
export const listOutbounds = (
  pageIndex = 1,
  signal?: AbortSignal,
  pageSize = 100,
  filters: { q?: string; protocol?: OutboundConfig['type'] } = {},
) =>
  apiRequest<{ items: Outbound[]; total: number }>('/outbounds', {
    query: { pageIndex, pageSize, ...filters },
    signal,
  });
export async function allOutbounds(signal?: AbortSignal) {
  return readAllPages(
    100,
    (index, size) => listOutbounds(index, signal, size),
    (outbound) => outbound.id,
    5000,
  );
}
export const parseOutbound = (link: string, session: Session) =>
  apiRequest<OutboundConfig>('/outbounds/parse', {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { link },
  });
export const previewOutbound = (o: Outbound, config: OutboundConfig, session: Session) =>
  apiRequest<OutboundPreview>(`/outbounds/${o.id}/preview`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { config, version: o.version, confirmation: '' },
  });
export const saveOutbound = (
  o: Outbound | null,
  config: OutboundConfig,
  confirmation: string,
  session: Session,
) =>
  apiRequest<Outbound>(o ? `/outbounds/${o.id}` : '/outbounds', {
    method: o ? 'PUT' : 'POST',
    csrfToken: session.csrf_token,
    json: { config, version: o?.version ?? 0, confirmation },
  });
export const deleteOutbound = (o: Outbound, session: Session) =>
  apiRequest(`/outbounds/${o.id}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    json: { version: o.version },
    responseType: 'void',
  });

export const copyOutbound = (o: Outbound, name: string, session: Session) =>
  apiRequest<Outbound>(`/outbounds/${o.id}/copy`, {
    method: 'POST',
    csrfToken: session.csrf_token,
    json: { name },
  });

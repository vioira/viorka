import type { Session } from './auth';
import { apiRequest } from './client';

export interface PresetConfig {
  name: string;
  protocol: 'vless' | 'socks5' | 'http' | 'shadowsocks' | 'hysteria2' | 'tuic';
  method?: string;
  port: number;
  transport: 'xhttp' | 'tcp' | 'ws' | 'quic';
  security: 'reality' | 'tls' | '';
  site: 'local' | 'external' | '';
  target: string;
  short_ids: string[];
  fingerprint: string;
  certificate: 'letsencrypt' | 'self_signed' | '';
  certificate_id?: string;
  certificate_domains?: string[];
  server_name: string;
  cdn_host: string;
  path: string;
}
export interface ProtocolPreset {
  id: string;
  config: PresetConfig;
  created_at: string;
  referenceable: boolean;
  reference_issues: Record<string, string>;
}
export const listProtocolPresets = (
  pageIndex = 1,
  signal?: AbortSignal,
  pageSize = 50,
  filters: { q?: string; compat?: 'referenceable' | 'archived' } = {},
) =>
  apiRequest<{ items: ProtocolPreset[]; total: number }>('/protocol-presets', {
    query: { pageIndex, pageSize, ...filters },
    signal,
  });
export const createProtocolPreset = (config: PresetConfig, session: Session) =>
  apiRequest<ProtocolPreset>('/protocol-presets', {
    method: 'POST',
    json: config,
    csrfToken: session.csrf_token,
  });
export const isPlainProxy = (protocol?: string): protocol is 'socks5' | 'http' =>
  protocol === 'socks5' || protocol === 'http';
export const isQuicProtocol = (protocol?: string) =>
  protocol === 'hysteria2' || protocol === 'tuic';
export const protocolLabel = (protocol: PresetConfig['protocol'] | 'udp') =>
  ({
    vless: 'VLESS',
    socks5: 'SOCKS5',
    http: 'HTTP 代理',
    shadowsocks: 'Shadowsocks (SS)',
    hysteria2: 'Hysteria2',
    tuic: 'TUIC v5',
    udp: 'UDP 转发',
  })[protocol];
export const transportLabel = ({
  protocol,
  transport,
}: Pick<PresetConfig, 'protocol' | 'transport'>) =>
  protocol === 'shadowsocks' || isPlainProxy(protocol)
    ? 'TCP'
    : ({ quic: 'QUIC (UDP)', tcp: 'TCP (RAW + Vision)', xhttp: 'XHTTP', ws: 'WebSocket' }[
        transport
      ] ?? transport);

export interface PresetDetail extends ProtocolPreset {
  digest: string;
}
export interface PresetEdit {
  config: PresetConfig;
  base_digest: string;
  confirmation: string;
}
export interface PresetImpact {
  engine_id: string;
  node_id: string;
  node_name: string;
  node_state: string;
  engine: string;
  run_intent: string;
  blocks_save: boolean;
  changed: boolean;
  draft_only: boolean;
  issue: string;
  shared_services: string[];
  services: {
    id: string;
    name: string;
    port_overridden: boolean;
    sni_overridden: boolean;
    target_overridden: boolean;
    before_target: string;
    after_target: string;
    before_port: number;
    after_port: number;
    before_sni: string;
    after_sni: string;
  }[];
}
export interface PresetImpactPreview {
  before: PresetConfig;
  config: PresetConfig;
  confirmation: string;
  impacts: PresetImpact[];
}
export const getProtocolPreset = (id: string, signal?: AbortSignal) =>
  apiRequest<PresetDetail>(`/protocol-presets/${id}`, { signal });
export const previewProtocolPreset = (id: string, edit: PresetEdit, session: Session) =>
  apiRequest<PresetImpactPreview>(`/protocol-presets/${id}/preview`, {
    method: 'POST',
    json: edit,
    csrfToken: session.csrf_token,
  });
export const updateProtocolPreset = (id: string, edit: PresetEdit, session: Session) =>
  apiRequest<PresetDetail>(`/protocol-presets/${id}`, {
    method: 'PUT',
    json: edit,
    csrfToken: session.csrf_token,
  });

export const copyProtocolPreset = (id: string, name: string, session: Session) =>
  apiRequest<ProtocolPreset>(`/protocol-presets/${encodeURIComponent(id)}/copy`, {
    method: 'POST',
    json: { name },
    csrfToken: session.csrf_token,
  });
export const deleteProtocolPreset = (id: string, session: Session) =>
  apiRequest(`/protocol-presets/${encodeURIComponent(id)}`, {
    method: 'DELETE',
    csrfToken: session.csrf_token,
    responseType: 'void',
  });

import type { SubscriptionFormat } from '@/api/subscriptions';

export type PortalFormatKey = 'auto' | SubscriptionFormat;

export interface ClientFormatMeta {
  hint: string;
  buildDeepLink?: (url: string, name: string) => string;
}

function toBase64Utf8(input: string): string {
  const bytes = new TextEncoder().encode(input);
  let binary = '';
  for (const byte of bytes) {
    binary += String.fromCharCode(byte);
  }
  return btoa(binary);
}

export const clientFormatMeta: Record<PortalFormatKey, ClientFormatMeta> = {
  auto: {
    hint: '根据客户端请求标识自动匹配配置格式',
  },
  mihomo: {
    hint: 'Clash Verge、FlClash、Mihomo Party 等内核客户端',
    buildDeepLink: (url, name) =>
      `clash://install-config?url=${encodeURIComponent(url)}&name=${encodeURIComponent(name)}`,
  },
  'sing-box': {
    hint: 'sing-box 官方客户端与图形内核',
    buildDeepLink: (url, name) =>
      `sing-box://import-remote-profile?url=${encodeURIComponent(url)}#${encodeURIComponent(name)}`,
  },
  shadowrocket: {
    hint: 'iOS Shadowrocket 客户端',
    buildDeepLink: (url, name) =>
      `shadowrocket://add/sub://${toBase64Utf8(url)}?remark=${encodeURIComponent(name)}`,
  },
  loon: {
    hint: 'iOS / macOS Loon 客户端',
    buildDeepLink: (url) => `loon://import?sub=${encodeURIComponent(url)}`,
  },
  surge: {
    hint: 'iOS / macOS Surge 客户端',
    buildDeepLink: (url) => `surge:///install-config?url=${encodeURIComponent(url)}`,
  },
  stash: {
    hint: 'iOS / macOS Stash 客户端',
    buildDeepLink: (url, name) =>
      `stash://install-config?url=${encodeURIComponent(url)}&name=${encodeURIComponent(name)}`,
  },
  'quantumult-x': {
    hint: 'iOS Quantumult X 客户端',
    buildDeepLink: (url) =>
      `quantumult-x:///add-resource?remote-resource=${encodeURIComponent(
        JSON.stringify({ server_remote: [url] }),
      )}`,
  },
  generic: {
    hint: '通用 Base64 节点列表，适配 v2rayN 等客户端',
  },
};

const protocolDisplayNames: Record<string, string> = {
  vless: 'VLESS REALITY',
  shadowsocks: 'Shadowsocks',
  hysteria2: 'Hysteria2',
  tuic: 'TUIC v5',
  socks5: 'SOCKS5',
  http: 'HTTP',
  realm: 'Realm',
};

export function protocolLabel(protocol?: string): string {
  if (!protocol) return '';
  return protocolDisplayNames[protocol.toLowerCase()] ?? protocol;
}

export function maskSubscriptionUrl(url: string): string {
  if (!url) return '';
  const marker = '/subscription-links/';
  const index = url.indexOf(marker);
  if (index === -1) return url;
  const prefix = url.slice(0, index + marker.length);
  const rest = url.slice(index + marker.length);
  const queryIndex = rest.indexOf('?');
  const tokenPart = queryIndex === -1 ? rest : rest.slice(0, queryIndex);
  const queryPart = queryIndex === -1 ? '' : rest.slice(queryIndex);
  if (tokenPart.length <= 14) return url;
  return `${prefix}${tokenPart.slice(0, 8)}••••••••${tokenPart.slice(-6)}${queryPart}`;
}

export function formatPortalTime(iso?: string): string {
  if (!iso) return '';
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) return iso;
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getMonth() + 1}/${date.getDate()} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

function parseReferenceDate(serverTime?: string): Date {
  if (serverTime) {
    const parsed = new Date(serverTime);
    if (!Number.isNaN(parsed.getTime())) return parsed;
  }
  return new Date();
}

export function computeNextReset(
  resetDay: number,
  serverTime?: string,
): { dateText: string; diffDays: number } {
  const now = parseReferenceDate(serverTime);
  const year = now.getUTCFullYear();
  const month = now.getUTCMonth();
  const clampedDay = Math.min(31, Math.max(1, resetDay || 1));
  const daysInMonth = (y: number, m: number) => new Date(Date.UTC(y, m + 1, 0)).getUTCDate();

  let target = new Date(Date.UTC(year, month, Math.min(clampedDay, daysInMonth(year, month))));
  if (target.getTime() <= now.getTime()) {
    const nextYear = month === 11 ? year + 1 : year;
    const nextMonth = (month + 1) % 12;
    target = new Date(
      Date.UTC(nextYear, nextMonth, Math.min(clampedDay, daysInMonth(nextYear, nextMonth))),
    );
  }
  const diffMs = target.getTime() - now.getTime();
  const diffDays = Math.max(1, Math.ceil(diffMs / (1000 * 60 * 60 * 24)));
  const pad = (n: number) => String(n).padStart(2, '0');
  const dateText = `${target.getUTCFullYear()}/${pad(target.getUTCMonth() + 1)}/${pad(target.getUTCDate())}`;
  return { dateText, diffDays };
}

export function computeExpiryDays(expiresAt: string, serverTime?: string): number | null {
  if (!expiresAt) return null;
  const end = new Date(`${expiresAt}T23:59:59Z`);
  if (Number.isNaN(end.getTime())) return null;
  const now = parseReferenceDate(serverTime);
  return Math.ceil((end.getTime() - now.getTime()) / (1000 * 60 * 60 * 24));
}

export function formatAccessFormatLabel(format: string, formatLabels: Map<string, string>): string {
  if (!format) return '';
  if (format === 'link') return '单节点导出';
  return formatLabels.get(format) ?? format;
}

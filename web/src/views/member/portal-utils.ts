import type { MemberPortal } from '@/api/members';
import { type SubscriptionFormat, subscriptionFormats } from '@/api/subscriptions';
import type { BadgeTone } from '@/components/arc/badge/badge';
import type { PortalFormatKey } from '@/utils/subscription-import';

export const MEMBER_FORMAT_STORAGE_KEY = 'viorka.member.format';
const VALID_PORTAL_FORMATS = new Set<PortalFormatKey>([
  'auto',
  ...subscriptionFormats.map((item) => item.value),
]);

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

export function readStoredMemberFormat(): PortalFormatKey | null {
  if (typeof window === 'undefined') return null;
  try {
    const raw = window.localStorage.getItem(MEMBER_FORMAT_STORAGE_KEY);
    if (!raw || !VALID_PORTAL_FORMATS.has(raw as PortalFormatKey)) return null;
    return raw as PortalFormatKey;
  } catch {
    return null;
  }
}

export function writeStoredMemberFormat(format: PortalFormatKey): void {
  if (typeof window === 'undefined') return;
  try {
    window.localStorage.setItem(MEMBER_FORMAT_STORAGE_KEY, format);
  } catch {
    // Ignore storage quota or private-mode restrictions.
  }
}

const uaClientPriorities: Record<
  'ios' | 'macos' | 'android' | 'windows' | 'linux',
  SubscriptionFormat[]
> = {
  ios: ['shadowrocket', 'loon', 'stash', 'surge', 'quantumult-x', 'sing-box', 'mihomo'],
  macos: ['mihomo', 'surge', 'stash', 'sing-box', 'loon'],
  android: ['mihomo', 'sing-box', 'generic'],
  windows: ['mihomo', 'sing-box', 'generic'],
  linux: ['mihomo', 'sing-box', 'generic'],
};

/** Recommends the best-fit subscription format based on device User-Agent and enabled formats. */
export function detectPreferredClientFormat(
  userAgent: string,
  availableFormats?: readonly SubscriptionFormat[],
): SubscriptionFormat | null {
  const ua = userAgent.trim().toLowerCase();
  if (!ua) return null;
  let platform: keyof typeof uaClientPriorities | null = null;
  if (/(iphone|ipad|ipod|cpu iphone os|cpu os)/.test(ua)) {
    platform = 'ios';
  } else if (/android/.test(ua)) {
    platform = 'android';
  } else if (/(macintosh|mac os x)/.test(ua)) {
    platform = 'macos';
  } else if (/(windows nt|win64|win32)/.test(ua)) {
    platform = 'windows';
  } else if (/linux/.test(ua)) {
    platform = 'linux';
  }
  if (!platform) return null;
  const candidates = uaClientPriorities[platform];
  if (!availableFormats) return candidates[0] ?? null;
  const available = new Set(availableFormats);
  return candidates.find((fmt) => available.has(fmt)) ?? null;
}

export function subscriptionAvailability(
  data: MemberPortal,
  format: PortalFormatKey,
  loading = false,
  failed = false,
) {
  const sub = data.subscription;
  const activeUrl =
    sub?.url && !sub.revoked
      ? format === 'auto'
        ? sub.url
        : (sub.format_urls?.[format] ?? '')
      : '';
  const ready = [
    ...(sub?.services ?? []),
    ...(data.relay_quota.status === 'active' ? data.relay_routes : []),
  ].filter((service) => service.status === 'available');
  const compatible =
    format === 'auto'
      ? ready
      : ready.filter((service) => !service.incompatible_formats?.includes(format));
  const skipped = ready.length - compatible.length;
  const quota = data.subscription_quota.status;
  let blocked: { label: string; tone: BadgeTone } | undefined;
  if (!sub) blocked = { label: '待开通', tone: 'neutral' };
  else if (sub.revoked) blocked = { label: '已吊销', tone: 'danger' };
  else if (!activeUrl) blocked = { label: '链接不可用', tone: 'warning' };
  else if (loading) blocked = { label: '正在核对状态', tone: 'neutral' };
  else if (failed) blocked = { label: '状态未知，请刷新', tone: 'warning' };
  else if (quota === 'expired') blocked = { label: '订阅已到期', tone: 'danger' };
  else if (quota === 'exhausted') blocked = { label: '订阅额度已用尽', tone: 'danger' };
  else if (quota !== 'active') blocked = { label: '额度未知，请刷新', tone: 'warning' };
  else if (!ready.length) blocked = { label: '暂无可导出服务', tone: 'warning' };
  else if (!compatible.length) blocked = { label: '所选格式无兼容服务', tone: 'warning' };

  return {
    activeUrl,
    format,
    blocked,
    skipped,
    availableCount: ready.length,
    singBoxMinVersion:
      format === 'sing-box'
        ? compatible.find((entry) => entry.sing_box_min_version)?.sing_box_min_version
        : undefined,
  };
}

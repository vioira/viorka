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
    hint: '将链接粘贴到客户端的订阅栏，客户端会自动匹配格式。',
  },
  mihomo: {
    hint: '在已安装的 Clash Verge、FlClash 等 Mihomo 客户端中确认导入。',
    buildDeepLink: (url, name) =>
      `clash://install-config?url=${encodeURIComponent(url)}&name=${encodeURIComponent(name)}`,
  },
  'sing-box': {
    hint: '在 sing-box 客户端中确认添加远程配置。',
    buildDeepLink: (url, name) =>
      `sing-box://import-remote-profile?url=${encodeURIComponent(url)}#${encodeURIComponent(name)}`,
  },
  shadowrocket: {
    hint: '在 Shadowrocket 中确认添加订阅。',
    buildDeepLink: (url, name) =>
      `shadowrocket://add/sub://${toBase64Utf8(url)}?remark=${encodeURIComponent(name)}`,
  },
  loon: {
    hint: '在 Loon 中确认导入远程配置。',
    buildDeepLink: (url) => `loon://import?sub=${encodeURIComponent(url)}`,
  },
  surge: {
    hint: '在 Surge 中确认安装订阅配置。',
    buildDeepLink: (url) => {
      const profile = new URL(url);
      profile.searchParams.set('viorka-profile', '1');
      return `surge:///install-config?url=${encodeURIComponent(profile.href)}`;
    },
  },
  stash: {
    hint: '在 Stash 中确认安装订阅配置。',
    buildDeepLink: (url, name) =>
      `stash://install-config?url=${encodeURIComponent(url)}&name=${encodeURIComponent(name)}`,
  },
  'quantumult-x': {
    hint: '在 Quantumult X 中确认添加远程节点资源。',
    buildDeepLink: (url) =>
      `quantumult-x:///add-resource?remote-resource=${encodeURIComponent(
        JSON.stringify({ server_remote: [url] }),
      )}`,
  },
  generic: {
    hint: '将链接粘贴到 v2rayN 等支持 Base64 订阅的客户端。',
  },
};

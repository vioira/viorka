import { describe, expect, it } from 'vitest';
import { clientFormatMeta } from '@/utils/subscription-import';
import {
  computeExpiryDays,
  computeNextReset,
  detectPreferredClientFormat,
  MEMBER_FORMAT_STORAGE_KEY,
  maskSubscriptionUrl,
  protocolLabel,
  readStoredMemberFormat,
  writeStoredMemberFormat,
} from './portal-utils';

describe('member portal utils', () => {
  it('masks subscription token while preserving query parameters', () => {
    const raw =
      'https://panel.example/api/v1/subscription-links/22ff3443ebb9a10c849f710d66aa8e21b7c3e4d5f60192837465abcd1234ef56?format=mihomo';
    expect(maskSubscriptionUrl(raw)).toBe(
      'https://panel.example/api/v1/subscription-links/22ff3443••••••••34ef56?format=mihomo',
    );
  });

  it('builds valid client deep links including UTF-8 safe shadowrocket base64', () => {
    const url = 'https://panel.example/api/v1/subscription-links/abcdef0123456789?format=mihomo';
    const mihomo = clientFormatMeta.mihomo.buildDeepLink?.(url, '主力订阅');
    expect(mihomo).toContain('clash://install-config?url=');
    expect(mihomo).toContain(encodeURIComponent('主力订阅'));

    const sr = clientFormatMeta.shadowrocket.buildDeepLink?.(url, '主力订阅');
    expect(sr).toMatch(/^shadowrocket:\/\/add\/sub:\/\/[A-Za-z0-9+/=]+\?remark=/);
  });

  it('preserves the subscription URL for each selected client import', () => {
    const url = 'https://panel.example/api/v1/subscription-links/test?format=surge&name=%E4%B8%AD';
    const name = '工作订阅 / A';
    for (const format of ['mihomo', 'sing-box', 'stash'] as const) {
      const link = new URL(clientFormatMeta[format].buildDeepLink?.(url, name) ?? '');
      expect(link.searchParams.get('url')).toBe(url);
    }
    const loon = new URL(clientFormatMeta.loon.buildDeepLink?.(url, name) ?? '');
    expect(loon.searchParams.get('sub')).toBe(url);
    const surge = new URL(clientFormatMeta.surge.buildDeepLink?.(url, name) ?? '');
    const profile = new URL(surge.searchParams.get('url') ?? '');
    expect(profile.searchParams.get('viorka-profile')).toBe('1');
    profile.searchParams.delete('viorka-profile');
    expect(profile.href).toBe(url);
    const qx = new URL(clientFormatMeta['quantumult-x'].buildDeepLink?.(url, name) ?? '');
    expect(JSON.parse(qx.searchParams.get('remote-resource') ?? '')).toEqual({
      server_remote: [url],
    });
    expect(clientFormatMeta.auto.buildDeepLink).toBeUndefined();
    expect(clientFormatMeta.generic.buildDeepLink).toBeUndefined();
  });

  it('computes next reset date across month boundaries and short months', () => {
    expect(computeNextReset(1, '2026-12-08T07:10:00Z')).toEqual({
      dateText: '2027/01/01',
      diffDays: 24,
    });
    expect(computeNextReset(31, '2026-02-01T01:00:00Z')).toEqual({
      dateText: '2026/02/28',
      diffDays: 27,
    });
  });

  it('computes expiry days accurately against server time', () => {
    expect(computeExpiryDays('', '2026-12-08T07:10:00Z')).toBeNull();
    expect(computeExpiryDays('2026-12-13', '2026-12-08T07:10:00Z')).toBe(6);
  });

  it('maps protocol keys to readable labels', () => {
    expect(protocolLabel('vless')).toBe('VLESS REALITY');
    expect(protocolLabel('hysteria2')).toBe('Hysteria2');
    expect(protocolLabel('tuic')).toBe('TUIC v5');
    expect(protocolLabel('shadowsocks')).toBe('Shadowsocks');
  });

  it('detects best client format from user-agent across OS platforms', () => {
    const enabled = ['mihomo', 'sing-box', 'shadowrocket', 'surge', 'loon', 'generic'] as const;
    expect(
      detectPreferredClientFormat(
        'Mozilla/5.0 (iPhone; CPU iPhone OS 18_0 like Mac OS X) AppleWebKit/605.1.15',
        enabled,
      ),
    ).toBe('shadowrocket');
    expect(
      detectPreferredClientFormat(
        'Mozilla/5.0 (Macintosh; Intel Mac OS X 10_15_7) AppleWebKit/605.1.15',
        enabled,
      ),
    ).toBe('mihomo');
    expect(
      detectPreferredClientFormat('Mozilla/5.0 (Linux; Android 14; Pixel 8) AppleWebKit/537.36', [
        'sing-box',
        'shadowrocket',
      ]),
    ).toBe('sing-box');
    expect(detectPreferredClientFormat('Mozilla/5.0 (Windows NT 10.0; Win64; x64)', enabled)).toBe(
      'mihomo',
    );
    expect(detectPreferredClientFormat('', enabled)).toBeNull();
  });

  it('persists and reads member format safely', () => {
    expect(MEMBER_FORMAT_STORAGE_KEY).toBe('viorka.member.format');
    expect(() => writeStoredMemberFormat('mihomo')).not.toThrow();
    expect(readStoredMemberFormat()).toBeNull();
  });
});

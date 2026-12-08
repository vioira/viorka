import { describe, expect, it } from 'vitest';
import {
  clientFormatMeta,
  computeExpiryDays,
  computeNextReset,
  maskSubscriptionUrl,
  protocolLabel,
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
});

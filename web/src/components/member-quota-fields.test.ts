import { describe, expect, it } from 'vitest';
import { quotaDraft, quotaPolicy } from './member-quota-fields';

describe('member quota editor', () => {
  it.each([0, 1, 1000, 500000001, Number.MAX_SAFE_INTEGER - 1, Number.MAX_SAFE_INTEGER])(
    'preserves the exact byte limit %d when editing another field',
    (limit_bytes) => {
      const policy = { limit_bytes, reset_day: 31, expires_at: '2030-03-02' };
      expect(quotaPolicy(quotaDraft(policy))).toEqual(policy);
    },
  );
  it('rejects fractional bytes and overflow', () => {
    for (const gigabytes of ['0.0000000001', '9007199.254740992', '-1', '.']) {
      expect(() => quotaPolicy({ ...quotaDraft(), gigabytes })).toThrow();
    }
  });
});

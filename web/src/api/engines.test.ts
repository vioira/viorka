import { expect, it } from 'vitest';
import { installApiTransport } from './client';
import { saveDraft } from './engines';

it.each(['ipv4_only', 'dual_stack'] as const)(
  '保存引擎草稿完整传递 %s 和原分流配置',
  async (mode) => {
    expect.assertions(3);
    const draft = {
      version: 7,
      services: [],
      routing: { outbound_ids: [], final: 'direct', sniff: true, rules: [] },
      outbound_ip_mode: mode,
    };
    const uninstall = installApiTransport(async (method, params) => {
      expect(method).toBe('saveEngineDraft');
      expect(params.id).toBe('engine');
      expect(params.body).toEqual(draft);
      return { ...draft, version: 8 };
    });
    try {
      await saveDraft(
        'engine',
        { ...draft, updated_by: 'admin', updated_at: '' },
        {
          user: { id: 'u1', username: 'admin', role: 'admin' },
          csrf_token: 'test',
          expires_at: '',
        },
      );
    } finally {
      uninstall();
    }
  },
);

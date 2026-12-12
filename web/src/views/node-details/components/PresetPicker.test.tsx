import { renderToStaticMarkup } from 'react-dom/server';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ApiError, installApiTransport } from '@/api/client';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import PresetPicker, { filterPresetGroups, loadPresetOptions } from './PresetPicker';

describe('协议配置滚动加载', () => {
  const signal = new AbortController().signal;
  const presets = Array.from({ length: 51 }, (_, i) => ({
    id: String(i),
    config: {
      name: `节点配置 ${i}`,
      protocol: i % 2 ? 'http' : 'vless',
      port: 9000 + i,
      transport: 'tcp',
      security: i % 2 ? '' : 'reality',
    },
  }));
  const firstPage = { items: presets.slice(0, 50), total: 51 };
  let restore: () => void;
  afterEach(() => restore());

  it('每次只请求一批，追加时去重且不移动已有分组，读完停止', async () => {
    const rpc = vi
      .fn()
      .mockResolvedValueOnce(firstPage)
      .mockResolvedValueOnce({
        items: presets.slice(49),
        total: 52,
      });
    restore = installApiTransport(rpc);
    const first = await loadPresetOptions(null, '', signal);
    expect(rpc).toHaveBeenCalledTimes(1);
    expect(first.nextPage).toBe(2);
    expect(first.items).toHaveLength(50);
    expect(filterPresetGroups(first.items, '9050')).toEqual([]);

    const all = await loadPresetOptions(first, '', signal);
    expect(all.items).toEqual([...first.items, presets[50]]);
    expect(all.nextPage).toBeNull();
    expect(filterPresetGroups(all.items, '9050')).toEqual([
      { protocol: 'VLESS', presets: [presets[50]] },
    ]);
    expect(filterPresetGroups(all.items, 'vless')[0].presets).toHaveLength(26);
    expect(await loadPresetOptions(all, '', signal)).toBe(all);
    expect(rpc.mock.calls.map(([, params]) => params.query)).toEqual([
      { pageIndex: '1', pageSize: '50' },
      { pageIndex: '2', pageSize: '50' },
    ]);
  });

  it('编辑时按 ID 回显首批以外的配置，无需依次读取后续批次', async () => {
    const rpc = vi.fn().mockResolvedValueOnce(firstPage).mockResolvedValueOnce(presets[50]);
    restore = installApiTransport(rpc);
    const result = await loadPresetOptions(null, '50', signal);
    expect(result.reference).toEqual(presets[50]);
    expect(rpc.mock.calls.map(([method, params]) => [method, params.id])).toEqual([
      ['listProtocolPresets', undefined],
      ['getProtocolPreset', '50'],
    ]);
  });

  it('拒绝整批重复的数据，保留上一批供重试', async () => {
    const rpc = vi.fn().mockResolvedValue(firstPage);
    restore = installApiTransport(rpc);
    const first = await loadPresetOptions(null, '1', signal);
    await expect(loadPresetOptions(first, '1', signal)).rejects.toMatchObject({
      kind: 'invalid-response',
    });
    rpc.mockResolvedValueOnce({ items: [], total: 50 });
    const result = await loadPresetOptions(first, '1', signal);
    expect(result.items).toEqual(first.items);
    expect(result.nextPage).toBeNull();
    expect(rpc.mock.calls.map(([, params]) => params.query.pageIndex)).toEqual(['1', '2', '2']);
  });

  it('区分引用已删除与请求失败', async () => {
    const rpc = vi.fn().mockResolvedValue(firstPage);
    restore = installApiTransport(rpc);
    rpc.mockResolvedValueOnce(firstPage).mockRejectedValueOnce(new ApiError('已删除', 'http', 404));
    expect((await loadPresetOptions(null, 'missing', signal)).reference).toBeUndefined();
    rpc.mockResolvedValueOnce(firstPage).mockRejectedValueOnce(new ApiError('连接中断', 'network'));
    await expect(loadPresetOptions(null, 'missing', signal)).rejects.toMatchObject({
      kind: 'network',
    });
  });
});

describe('PresetPicker', () => {
  it('使用占满宽度的原生触发按钮并将下拉箭头右对齐', () => {
    const html = renderToStaticMarkup(
      <ToastStackProvider>
        <PresetPicker
          engine="sing-box"
          capabilities={{}}
          value=""
          onSelect={() => {}}
          onResolve={() => {}}
        />
      </ToastStackProvider>,
    );
    const trigger = html
      .match(/<button\b[^>]*>.*?<\/button>/gs)
      ?.find((button) => button.includes('aria-label="协议配置，'));
    expect(trigger).toBeDefined();
    expect(trigger).toContain('w-full');
    expect(trigger).toContain('justify-between');
    expect(trigger).toContain('flex-1 truncate');
    expect(trigger).not.toContain('labelSlot');
  });
});

describe('Checkbox disabled state', () => {
  it('禁用时标记容器 data-disabled 并保留外部 aria-describedby', () => {
    const html = renderToStaticMarkup(
      <Checkbox label="使用个人凭据共享入口" disabled aria-describedby="shared-reason" />,
    );
    expect(html).toContain('data-disabled=""');
    expect(html).toContain('disabled=""');
    expect(html).toContain('aria-describedby="shared-reason"');
  });

  it('启用时不标记 data-disabled 且合并内外部 aria-describedby', () => {
    const html = renderToStaticMarkup(
      <Checkbox
        id="shared-entry"
        label="使用个人凭据共享入口"
        description="分别统计用量"
        aria-describedby="extra-hint"
      />,
    );
    expect(html).not.toContain('data-disabled');
    expect(html).toContain('aria-describedby="extra-hint shared-entry-description"');
  });
});

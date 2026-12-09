import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import PresetPicker from './PresetPicker';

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

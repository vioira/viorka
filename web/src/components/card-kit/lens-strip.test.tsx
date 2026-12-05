import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import { LensStrip } from './index';

const items = [
  { key: 'all', label: '全部', count: 983_456_789_012_345 },
  { key: 'offline', label: '离线', count: 0, dotClass: 'bg-danger' },
] as const;

function renderLensStrip(loaded: boolean) {
  return renderToStaticMarkup(
    <LensStrip
      activeKey="offline"
      items={[...items]}
      label="节点状态筛选"
      loaded={loaded}
      onChange={vi.fn()}
    />,
  );
}

describe('LensStrip', () => {
  it('preserves pressed buttons and distinguishes missing counts from zero', () => {
    const loaded = renderLensStrip(true);
    expect(loaded.match(/type="button"/g)).toHaveLength(4);
    expect(loaded.match(/aria-pressed="true"/g)).toHaveLength(2);
    expect(loaded).not.toContain('已选');
    expect(loaded).toContain('>0<');

    const pending = renderLensStrip(false);
    expect(pending.match(/>-</g)).toHaveLength(4);
    expect(pending).not.toContain('>0<');
  });

  it('keeps large counts readable within a desktop grid cell', () => {
    const loaded = renderLensStrip(true);
    expect(loaded).toMatch(/<p class="[^"]*\bwrap-anywhere\b[^"]*">983456789012345<\/p>/);
  });
});

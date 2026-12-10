import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it } from 'vitest';
import { UsageBar } from './UsageBar';

describe('UsageBar', () => {
  it.each([undefined, Number.NaN, Number.POSITIVE_INFINITY, -1])(
    'shows unknown for %s',
    (value) => {
      const html = renderToStaticMarkup(<UsageBar value={value} label="CPU" />);
      expect(html).toContain('aria-label="CPU"');
      expect(html).toContain('aria-valuetext="未知"');
      expect(html).not.toContain('scaleX(');
    },
  );
  it.each([
    [0, 'transform:scaleX(0)'],
    [23.5, 'transform:scaleX(0.235)'],
    [100, 'transform:none'],
  ])('renders the measured percentage %s', (value, expectedTransform) => {
    const html = renderToStaticMarkup(<UsageBar value={value} label="CPU" />);
    expect(html).toContain(`aria-valuenow="${value}"`);
    expect(html).toContain(expectedTransform);
  });
  it('bounds the bar while announcing the actual above-range measurement', () => {
    const html = renderToStaticMarkup(<UsageBar value={125} label="CPU" />);
    expect(html).toContain('aria-valuenow="100"');
    expect(html).toContain('aria-valuetext="125.0%"');
    expect(html).toContain('transform:none');
    expect(html).not.toContain('scaleX(1.25)');
  });
});

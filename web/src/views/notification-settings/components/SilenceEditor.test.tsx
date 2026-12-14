import { renderToStaticMarkup } from 'react-dom/server';
import { describe, expect, it, vi } from 'vitest';
import SilenceEditor, { silenceInterval } from './SilenceEditor';

describe('silence window in UTC', () => {
  const start = { date: '2032-02-29', time: '23:57' };
  const end = { date: '2032-03-01', time: '00:00' };

  it('shows offset timestamps as UTC dates and times across midnight', () => {
    const html = renderToStaticMarkup(
      <SilenceEditor
        initial={{
          id: 'maintenance',
          name: '例行维护',
          recurrence: 'once',
          starts_at: '2032-03-01T07:57:00+08:00',
          ends_at: '2032-03-01T08:00:00+08:00',
        }}
        rules={[]}
        pending={false}
        save={vi.fn()}
        cancel={vi.fn()}
      />,
    );
    expect(html).not.toContain('datetime-local');
    expect(html).toContain('2032年2月29日');
    expect(html).toContain('23:57');
    expect(html).toContain('2032年3月1日');
    expect(html).toContain('00:00');
    const submit = html.match(/<button[^>]*type="submit"[^>]*>/)?.[0];
    expect(submit).toBeDefined();
    expect(submit).not.toContain('disabled');
  });

  it('keeps minute precision without applying the browser time zone', () => {
    expect(silenceInterval(start, end, 'daily')).toEqual({
      starts_at: '2032-02-29T23:57:00.000Z',
      ends_at: '2032-03-01T00:00:00.000Z',
    });
  });

  it('rejects missing dates or times and nonpositive windows', () => {
    for (const key of ['date', 'time']) {
      expect(silenceInterval({ ...start, [key]: '' }, end, 'once')).toBeNull();
      expect(silenceInterval(start, { ...end, [key]: '' }, 'once')).toBeNull();
    }
    expect(silenceInterval(end, end, 'once')).toBeNull();
    expect(silenceInterval(end, start, 'once')).toBeNull();
  });

  it.each([
    ['daily', '2032-03-01'],
    ['weekly', '2032-03-07'],
  ] as const)('accepts exactly one %s cycle and rejects an extra minute', (recurrence, date) => {
    expect(silenceInterval(start, { date, time: start.time }, recurrence)).not.toBeNull();
    expect(silenceInterval(start, { date, time: '23:58' }, recurrence)).toBeNull();
  });
});

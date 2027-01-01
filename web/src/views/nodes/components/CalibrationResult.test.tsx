import { renderToStaticMarkup } from 'react-dom/server';
import { expect, it } from 'vitest';
import type { TaskRecord } from '@/api/tasks';
import { CalibrationResult } from './CalibrationResult';

const period_start = '2026-12-01T00:00:00Z';
const result = {
  task_id: 't',
  resource_id: 'node',
  attempt: 1,
  state: 'succeeded',
  traffic_before: { period_start, rx_bytes: '9007199254740993', tx_bytes: '100' },
  traffic_calibration: { period_start, rx_bytes: '9007199254740992', tx_bytes: '200' },
};
const task = {
  id: 't',
  node_id: 'node',
  attempt: 1,
  operation: 'traffic.calibrate',
  state: 'succeeded',
  result,
} as TaskRecord;
it('shows verified billing period and signed byte deltas without losing precision', () => {
  const html = renderToStaticMarkup(<CalibrationResult task={task} />);
  expect(html).toContain(period_start);
  expect(html).toContain('上传');
  expect(html).toContain('+100 B');
  expect(html).toContain('下载');
  expect(html).toContain('−1 B');
});

it('displays the same receipt instant in the billing zone during calibration', () => {
  const html = renderToStaticMarkup(<CalibrationResult task={task} timeZone="Asia/Shanghai" />);
  expect(html).toContain(period_start);
  expect(html).toContain('2026/12/1 08:00:00（Asia/Shanghai）');
});

it('never presents a mismatched response as a calibration', () => {
  const html = renderToStaticMarkup(<CalibrationResult task={{ ...task, attempt: 2 }} />);
  expect(html).toContain('回执待核对');
  expect(html).not.toContain(period_start);
});

it.each([
  ['traffic_calibration_limit', '64 次'],
  ['traffic_cycle_changed', '计费周期'],
  ['traffic_ledger_unavailable', '账本异常'],
])('distinguishes rejected calibrations (%s)', (code, description) => {
  const html = renderToStaticMarkup(
    <CalibrationResult task={{ ...task, state: 'failed', error_code: code, result: null }} />,
  );
  expect(html).toContain(description);
  expect(html).not.toContain(period_start);
});

import { expect, it } from 'vitest';
import type { TaskRecord } from '@/api/tasks';
import { calibrationReceipt } from '@/views/tasks/task-display';
import { acceptsCalibrationUpdate, calibrationRequest } from './calibration-request';

const period = '2026-12-01T00:00:00Z';
const inputs = ['node-1', period, '10', '20'] as const;
function task(key: string, state: string, attempt = 0): TaskRecord {
  return {
    id: 'task-1',
    node_id: inputs[0],
    node_name: 'node',
    operation: 'traffic.calibrate',
    operation_name: '校准节点流量',
    idempotency_key: key,
    state,
    attempt,
    max_attempts: 3,
    created_at: period,
    updated_at: period,
    deadline_at: '2026-12-01T00:05:00Z',
    error_code: '',
    result: null,
  };
}

it('reuses the key for an uncertain request and separates nodes, periods and values', () => {
  const request = calibrationRequest(undefined, ...inputs);
  expect(calibrationRequest(request, ...inputs).key).toBe(request.key);
  expect(calibrationRequest(request, 'node-2', period, '10', '20').key).not.toBe(request.key);
  expect(calibrationRequest(request, 'node-1', '2027-01-01T00:00:00Z', '10', '20').key).not.toBe(
    request.key,
  );
  expect(calibrationRequest(request, 'node-1', period, '10', '21').key).not.toBe(request.key);
});

it.each(['cancelled', 'succeeded', 'failed', 'rolled_back'])(
  'rotates after confirmed %s and ignores a late reply from the previous request',
  (state) => {
    const request = calibrationRequest(undefined, ...inputs);
    request.task = task(request.key, 'queued');
    expect(calibrationRequest(request, ...inputs).key).toBe(request.key);
    const finished = task(request.key, state);
    expect(acceptsCalibrationUpdate(request, finished)).toBe(true);
    request.task = finished;
    expect(acceptsCalibrationUpdate(request, task(request.key, 'queued'))).toBe(false);
    const next = calibrationRequest(request, ...inputs);
    expect(next.key).not.toBe(request.key);
    expect(acceptsCalibrationUpdate(next, finished)).toBe(false);
    expect(acceptsCalibrationUpdate(next, task(next.key, 'cancelled'))).toBe(true);
  },
);

it('does not regress to a stale refresh, attempt or another task', () => {
  const request = calibrationRequest(undefined, ...inputs);
  request.task = task(request.key, 'running', 2);
  expect(acceptsCalibrationUpdate(request, task(request.key, 'accepted', 2))).toBe(false);
  expect(acceptsCalibrationUpdate(request, task(request.key, 'failed', 1))).toBe(false);
  expect(acceptsCalibrationUpdate(request, { ...request.task, id: 'other' })).toBe(false);
  expect(acceptsCalibrationUpdate(request, task(request.key, 'dispatched', 3))).toBe(true);
});

it('only renders matching receipts and preserves exact byte counters', () => {
  const succeeded = task('key', 'succeeded', 1);
  const before = { period_start: period, rx_bytes: '9223372036854775807', tx_bytes: '0' };
  const after = { period_start: period, rx_bytes: '10', tx_bytes: '20' };
  const result = {
    task_id: succeeded.id,
    resource_id: succeeded.node_id,
    state: 'succeeded',
    attempt: 1,
    traffic_before: before,
    traffic_calibration: after,
  };
  expect(calibrationReceipt({ ...succeeded, result })).toEqual({ before, after });
  expect(calibrationReceipt({ ...succeeded, result, state: 'cancelled' })).toBeUndefined();
  for (const patch of [
    { attempt: 2 },
    { task_id: 'other' },
    { resource_id: 'other' },
    { traffic_before: undefined },
    { traffic_before: { ...before, period_start: '2026-11-01T00:00:00Z' } },
    { traffic_calibration: { ...after, tx_bytes: 'NaN' } },
  ]) {
    expect(calibrationReceipt({ ...succeeded, result: { ...result, ...patch } })).toBeUndefined();
  }
});

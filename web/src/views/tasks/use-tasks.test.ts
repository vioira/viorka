import { expect, it } from 'vitest';
import { isTaskID, taskFilterError } from './use-tasks';

it('checks UTF-8 byte length and control characters before subscribing', () => {
  expect(taskFilterError({ q: `${'节'.repeat(42)}ab` })).toBe('');
  expect(taskFilterError({ q: '节'.repeat(43) })).toBeTruthy();
  expect(taskFilterError({ q: 'node\u0085name' })).toBeTruthy();
});

it('accepts only valid node IDs from task links', () => {
  expect(taskFilterError({ node_id: 'node_2' })).toBe('');
  expect(taskFilterError({ node_id: 'node/2' })).toBeTruthy();
});

it('keeps exact task IDs separate from free text and reserved routes', () => {
  expect(isTaskID('task_Ab-01')).toBe(true);
  expect(isTaskID('a'.repeat(128))).toBe(true);
  for (const value of ['', 'summary', 'task/2', 'a'.repeat(129), 'node name', '任务']) {
    expect(isTaskID(value)).toBe(false);
  }
  expect(taskFilterError({ q: 'node name/任务' })).toBe('');
});

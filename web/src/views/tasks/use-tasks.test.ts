import { expect, it } from 'vitest';
import { taskFilterError } from './use-tasks';

it('checks UTF-8 byte length and control characters before subscribing', () => {
  expect(taskFilterError('', { q: `${'节'.repeat(42)}ab` })).toBe('');
  expect(taskFilterError('', { q: '节'.repeat(43) })).toBeTruthy();
  expect(taskFilterError('', { q: 'node\u0085name' })).toBeTruthy();
});

it('accepts only valid node IDs and page cursors from task links', () => {
  expect(taskFilterError('cursor-1', { node_id: 'node_2' })).toBe('');
  expect(taskFilterError('invalid cursor', {})).toBeTruthy();
  expect(taskFilterError('', { node_id: 'node/2' })).toBeTruthy();
});

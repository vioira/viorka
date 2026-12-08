import { afterEach, expect, it, vi } from 'vitest';
import { getMember, type MemberDetail } from '@/api/members';
import { memberDetailReads } from './MemberDetailPage';

vi.mock('@/api/members', async (importOriginal) => ({
  ...(await importOriginal<typeof import('@/api/members')>()),
  getMember: vi.fn(),
}));
function pendingMember() {
  let resolve!: (value: MemberDetail) => void;
  let reject!: (error: Error) => void;
  const promise = new Promise<MemberDetail>((yes, no) => {
    resolve = yes;
    reject = no;
  });
  return { promise, resolve, reject };
}
const get = vi.mocked(getMember);
const grantedOnNewNode = {
  type: 'change',
  change: { kind: 'engines', node_id: 'previously-unknown' },
} as const;
const member = { id: 'member' } as MemberDetail;
afterEach(() => {
  vi.useRealTimers();
  get.mockReset();
});

it('renders the first snapshot and folds concurrent invalidations into one trailing read', async () => {
  const first = pendingMember();
  const second = pendingMember();
  get.mockReturnValueOnce(first.promise).mockReturnValueOnce(second.promise);
  const apply = vi.fn();
  const loader = memberDetailReads(member.id, apply, vi.fn());
  const done = loader.refresh();
  for (let i = 0; i < 200; i++) loader.changed(grantedOnNewNode);
  expect(get).toHaveBeenCalledTimes(1);
  expect(get.mock.calls[0][1]?.aborted).toBe(false);
  first.resolve(member);
  await Promise.resolve();
  expect(apply).toHaveBeenCalledWith(member);
  expect(get).toHaveBeenCalledTimes(2);
  const latest = { ...member, version: 2 };
  second.resolve(latest);
  await done;
  expect(apply).toHaveBeenLastCalledWith(latest);
  loader.dispose();
});

it('does not overwrite a local save with an older pending response', async () => {
  const first = pendingMember();
  get.mockReturnValueOnce(first.promise).mockResolvedValueOnce({ ...member, version: 3 });
  const apply = vi.fn();
  const loader = memberDetailReads(member.id, apply, vi.fn());
  const done = loader.refresh();
  loader.appliedLocally();
  first.resolve({ ...member, version: 1 });
  await done;
  expect(apply).toHaveBeenCalledTimes(1);
  expect(apply).toHaveBeenCalledWith({ ...member, version: 3 });
  loader.dispose();
});

it('keeps the first invalidation timer and discards late replies after changing members', async () => {
  vi.useFakeTimers();
  const first = pendingMember();
  get.mockReturnValueOnce(first.promise);
  const apply = vi.fn(),
    fail = vi.fn();
  const loader = memberDetailReads(member.id, apply, fail);
  loader.changed(grantedOnNewNode);
  for (let i = 0; i < 4; i++) {
    await vi.advanceTimersByTimeAsync(100);
    loader.changed(grantedOnNewNode);
  }
  await vi.advanceTimersByTimeAsync(100);
  expect(get).toHaveBeenCalledTimes(1);
  loader.changed(grantedOnNewNode);
  loader.dispose();
  first.reject(new Error('late failure'));
  await Promise.resolve();
  expect(apply).not.toHaveBeenCalled();
  expect(fail).not.toHaveBeenCalled();
  expect(get).toHaveBeenCalledTimes(1);
});

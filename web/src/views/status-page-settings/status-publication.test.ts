import { describe, expect, it } from 'vitest';
import type { NodeRecord } from '@/api/nodes';
import type { Category, Publication } from '@/api/public-status';
import {
  collectPoolGroups,
  countInvalidDraftNodes,
  formatChangeSummary,
  fromPublicationNodes,
  isPublicationDirty,
  MAX_ALIAS_LENGTH,
  matchesDraftSearch,
  matchesPoolFilter,
  moveDraftNode,
  sortDraftNodesByAlias,
  sortDraftNodesByGroup,
  sortDraftNodesOnlineFirst,
  splitNodeCategories,
  summarizeDraftChanges,
  toPublicationNodes,
  validateAlias,
} from './status-publication';

function makeNode(overrides: Partial<NodeRecord> = {}): NodeRecord {
  return {
    id: 'node-1',
    name: '东京-01',
    kind: 'vps',
    state: 'online',
    last_seen_at: '2026-11-25T00:00:00Z',
    os: 'debian',
    arch: 'amd64',
    agent_version: '0.4.2',
    ...overrides,
  };
}

describe('status-publication helpers', () => {
  it('finds the same region in the node pool and published list', () => {
    const node = makeNode({
      name: 'edge',
      location: { country_code: 'MO', subdivision: '', city: 'Macau' },
    });
    for (const query of ['中国澳门', '澳门', 'MO', 'cnmo']) {
      expect(matchesPoolFilter(node, query, 'all', new Set())).toBe(true);
      expect(matchesDraftSearch({ id: node.id, alias: '边缘' }, node, query)).toBe(true);
    }
  });

  it('validates aliases matching backend statusName rules', () => {
    expect(validateAlias('Tokyo Edge')).toBe('');
    expect(validateAlias('')).toBe('请输入公开别名');
    expect(validateAlias('   ')).toBe('请输入公开别名');
    expect(validateAlias(' Tokyo')).toBe('首尾不能包含空格');
    expect(validateAlias('Tokyo ')).toBe('首尾不能包含空格');
    expect(validateAlias('Tokyo\nEdge')).toBe('不能包含换行或控制字符');
    expect(validateAlias('节'.repeat(MAX_ALIAS_LENGTH))).toBe('');
    expect(validateAlias('节'.repeat(MAX_ALIAS_LENGTH + 1))).toContain(`${MAX_ALIAS_LENGTH}`);
  });

  it('tracks dirty state and summarizes added, removed, renamed and reordered diffs', () => {
    const saved: Publication = {
      revision: 3,
      enabled: true,
      nodes: [
        { id: 'n1', alias: '节点一' },
        { id: 'n2', alias: '节点二' },
      ],
    };
    const drafts = fromPublicationNodes(saved.nodes);
    expect(isPublicationDirty(saved, drafts)).toBe(false);
    expect(toPublicationNodes(drafts)).toEqual(drafts);
    expect(summarizeDraftChanges(saved, drafts)).toEqual({
      dirty: false,
      added: 0,
      removed: 0,
      renamed: 0,
      reordered: false,
    });

    const renamedAndAdded = summarizeDraftChanges(saved, [
      { id: 'n2', alias: '节点二' },
      { id: 'n1', alias: '节点一改' },
      { id: 'n3', alias: '节点三' },
    ]);
    expect(renamedAndAdded).toEqual({
      dirty: true,
      added: 1,
      removed: 0,
      renamed: 1,
      reordered: true,
    });
    expect(formatChangeSummary(renamedAndAdded)).toBe('新增 1 台，修改 1 个别名，调整顺序');

    const removedOnly = summarizeDraftChanges(saved, [{ id: 'n2', alias: '节点二' }]);
    expect(removedOnly).toEqual({
      dirty: true,
      added: 0,
      removed: 1,
      renamed: 0,
      reordered: false,
    });
    expect(formatChangeSummary(removedOnly)).toBe('移除 1 台');
  });

  it('counts invalid draft entries accurately', () => {
    expect(
      countInvalidDraftNodes([
        { id: 'n1', alias: 'OK' },
        { id: 'n2', alias: '' },
        { id: 'n3', alias: ' ' },
      ]),
    ).toBe(2);
  });

  it('reorders and sorts draft nodes by alias, state, and group', () => {
    const items = [
      { id: 'c', alias: '新加坡' },
      { id: 'a', alias: '东京' },
      { id: 'b', alias: '大阪' },
    ];
    expect(moveDraftNode(items, 2, 0).map((n) => n.id)).toEqual(['b', 'c', 'a']);
    expect(moveDraftNode(items, -1, 0)).toBe(items);
    expect(sortDraftNodesByAlias(items).map((n) => n.id)).toEqual(['b', 'a', 'c']);

    const nodeMap = new Map<string, NodeRecord>([
      [
        'a',
        makeNode({
          id: 'a',
          state: 'offline',
          categories: [{ id: 'g-priv', kind: 'group', name: '内部分组', shared: false }],
        }),
      ],
      [
        'b',
        makeNode({
          id: 'b',
          state: 'online',
          categories: [{ id: 'g-pub', kind: 'group', name: '亚太节点', shared: true }],
        }),
      ],
      ['c', makeNode({ id: 'c', state: 'pending', categories: [] })],
    ]);
    expect(sortDraftNodesOnlineFirst(items, nodeMap).map((n) => n.id)).toEqual(['b', 'a', 'c']);
    expect(sortDraftNodesByGroup(items, nodeMap).map((n) => n.id)).toEqual(['b', 'a', 'c']);
  });

  it('collects pool groups and filters pool and draft nodes', () => {
    const categories: Category[] = [
      { id: 'g1', kind: 'group', name: '生产线路', shared: true },
      { id: 't1', kind: 'tag', name: 'CN2', shared: true },
      { id: 't2', kind: 'tag', name: '内部测试', shared: false },
    ];
    const split = splitNodeCategories(categories);
    expect(split.publicGroup?.name).toBe('生产线路');
    expect(split.privateGroup).toBeUndefined();
    expect(split.publicTags.map((t) => t.name)).toEqual(['CN2']);

    const nodeJP = makeNode({
      id: 'n-jp',
      name: 'JP-Tokyo',
      state: 'online',
      location: { country_code: 'JP', subdivision: '', city: 'Tokyo' },
      categories,
    });
    const nodeUngrouped = makeNode({
      id: 'n-us',
      name: 'US-LA',
      state: 'offline',
      categories: [],
    });

    const summary = collectPoolGroups([nodeJP, nodeUngrouped]);
    expect(summary.groups).toEqual([{ id: 'g1', name: '生产线路', shared: true, count: 1 }]);
    expect(summary.ungroupedCount).toBe(1);

    const selected = new Set(['n-jp']);
    expect(matchesPoolFilter(nodeJP, '', 'all', selected, 'all')).toBe(true);
    expect(matchesPoolFilter(nodeJP, '', 'unselected', selected, 'all')).toBe(false);
    expect(matchesPoolFilter(nodeJP, '生产', 'online', new Set(), 'g1')).toBe(true);
    expect(matchesPoolFilter(nodeJP, '', 'all', new Set(), 'ungrouped')).toBe(false);
    expect(matchesPoolFilter(nodeUngrouped, '', 'all', new Set(), 'ungrouped')).toBe(true);

    expect(matchesDraftSearch({ id: 'n-jp', alias: '东京主力' }, nodeJP, '主力')).toBe(true);
    expect(matchesDraftSearch({ id: 'n-jp', alias: '东京主力' }, nodeJP, 'JP-Tokyo')).toBe(true);
    expect(matchesDraftSearch({ id: 'n-jp', alias: '东京主力' }, nodeJP, '美国')).toBe(false);
  });
});

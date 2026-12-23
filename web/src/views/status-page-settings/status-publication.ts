import { type NodeRecord, nodeRegion } from '@/api/nodes';
import type { Category, Publication, PublishedNode } from '@/api/public-status';
import { formatRegionCode } from '@/utils/ip-region';

export const MAX_PUBLISHED_NODES = 128;
export const MAX_ALIAS_LENGTH = 96;

export type PoolFilter = 'all' | 'unselected' | 'online';

export type DraftNode = {
  id: string;
  alias: string;
};

export type PoolGroupOption = {
  id: string;
  name: string;
  shared: boolean;
  count: number;
};

export type DraftChangeSummary = {
  dirty: boolean;
  added: number;
  removed: number;
  renamed: number;
  reordered: boolean;
};

export function validateAlias(alias: string): string {
  if (!alias.trim()) return '请输入公开别名';
  if (alias !== alias.trim()) return '首尾不能包含空格';
  if (/[\r\n\t\0]/.test(alias)) return '不能包含换行或控制字符';
  if (Array.from(alias).length > MAX_ALIAS_LENGTH) {
    return `公开别名最多 ${MAX_ALIAS_LENGTH} 个字符`;
  }
  return '';
}

export function isDraftNodeValid(node: DraftNode): boolean {
  return !validateAlias(node.alias);
}

export function countInvalidDraftNodes(nodes: DraftNode[]): number {
  let invalid = 0;
  for (const node of nodes) {
    if (!isDraftNodeValid(node)) invalid += 1;
  }
  return invalid;
}

export function fromPublicationNodes(nodes: PublishedNode[]): DraftNode[] {
  return nodes.map((node) => ({
    id: node.id,
    alias: node.alias,
  }));
}

export function toPublicationNodes(nodes: DraftNode[]): PublishedNode[] {
  return nodes.map(({ id, alias }) => ({ id, alias }));
}

export function isPublicationDirty(saved: Publication, draftNodes: DraftNode[]): boolean {
  if (saved.nodes.length !== draftNodes.length) return true;
  for (let i = 0; i < saved.nodes.length; i += 1) {
    const base = saved.nodes[i];
    const current = draftNodes[i];
    if (!current || base.id !== current.id || base.alias !== current.alias) return true;
  }
  return false;
}

export function summarizeDraftChanges(
  saved: Publication,
  draftNodes: DraftNode[],
): DraftChangeSummary {
  const savedMap = new Map(saved.nodes.map((node, index) => [node.id, { node, index }]));
  const draftMap = new Map(draftNodes.map((node, index) => [node.id, { node, index }]));

  let added = 0;
  let removed = 0;
  let renamed = 0;

  const retainedSavedOrder: string[] = [];
  const retainedDraftOrder: string[] = [];

  for (const node of saved.nodes) {
    if (!draftMap.has(node.id)) {
      removed += 1;
    } else {
      retainedSavedOrder.push(node.id);
    }
  }

  for (const node of draftNodes) {
    const prev = savedMap.get(node.id);
    if (!prev) {
      added += 1;
    } else {
      retainedDraftOrder.push(node.id);
      if (prev.node.alias !== node.alias) renamed += 1;
    }
  }

  let reordered = false;
  for (let i = 0; i < retainedSavedOrder.length; i += 1) {
    if (retainedSavedOrder[i] !== retainedDraftOrder[i]) {
      reordered = true;
      break;
    }
  }

  return {
    dirty: added > 0 || removed > 0 || renamed > 0 || reordered,
    added,
    removed,
    renamed,
    reordered,
  };
}

export function formatChangeSummary(summary: DraftChangeSummary): string {
  const parts: string[] = [];
  if (summary.added > 0) parts.push(`新增 ${summary.added} 台`);
  if (summary.removed > 0) parts.push(`移除 ${summary.removed} 台`);
  if (summary.renamed > 0) parts.push(`修改 ${summary.renamed} 个别名`);
  if (summary.reordered) parts.push('调整顺序');
  return parts.join('，');
}

export function moveDraftNode(nodes: DraftNode[], fromIndex: number, toIndex: number): DraftNode[] {
  if (
    fromIndex < 0 ||
    toIndex < 0 ||
    fromIndex >= nodes.length ||
    toIndex >= nodes.length ||
    fromIndex === toIndex
  ) {
    return nodes;
  }
  const next = [...nodes];
  const [moved] = next.splice(fromIndex, 1);
  if (!moved) return nodes;
  next.splice(toIndex, 0, moved);
  return next;
}

export function sortDraftNodesByAlias(nodes: DraftNode[]): DraftNode[] {
  return [...nodes].sort((a, b) => a.alias.localeCompare(b.alias, 'zh-CN'));
}

export function sortDraftNodesOnlineFirst(
  nodes: DraftNode[],
  nodeMap: ReadonlyMap<string, NodeRecord>,
): DraftNode[] {
  const rank = (id: string) => {
    const state = nodeMap.get(id)?.state;
    if (state === 'online') return 0;
    if (state === 'offline') return 1;
    return 2;
  };
  return [...nodes].sort((a, b) => rank(a.id) - rank(b.id));
}

export function sortDraftNodesByGroup(
  nodes: DraftNode[],
  nodeMap: ReadonlyMap<string, NodeRecord>,
): DraftNode[] {
  const groupKey = (id: string) => {
    const { publicGroup, privateGroup } = splitNodeCategories(nodeMap.get(id)?.categories);
    if (publicGroup) return { rank: 0, name: publicGroup.name };
    if (privateGroup) return { rank: 1, name: privateGroup.name };
    return { rank: 2, name: '' };
  };
  return [...nodes].sort((a, b) => {
    const ga = groupKey(a.id);
    const gb = groupKey(b.id);
    if (ga.rank !== gb.rank) return ga.rank - gb.rank;
    const byGroup = ga.name.localeCompare(gb.name, 'zh-CN');
    if (byGroup !== 0) return byGroup;
    return a.alias.localeCompare(b.alias, 'zh-CN');
  });
}

export function splitNodeCategories(categories?: Category[]): {
  publicGroup?: Category;
  privateGroup?: Category;
  publicTags: Category[];
} {
  let publicGroup: Category | undefined;
  let privateGroup: Category | undefined;
  const publicTags: Category[] = [];
  for (const cat of categories ?? []) {
    if (cat.kind === 'group') {
      if (cat.shared) publicGroup = cat;
      else privateGroup = cat;
    } else if (cat.kind === 'tag' && cat.shared) {
      publicTags.push(cat);
    }
  }
  return { publicGroup, privateGroup, publicTags };
}

export function collectPoolGroups(nodes: NodeRecord[]): {
  groups: PoolGroupOption[];
  ungroupedCount: number;
} {
  const map = new Map<string, PoolGroupOption>();
  let ungroupedCount = 0;
  for (const node of nodes) {
    const group = (node.categories ?? []).find((cat) => cat.kind === 'group');
    if (!group) {
      ungroupedCount += 1;
      continue;
    }
    const existing = map.get(group.id);
    if (existing) {
      existing.count += 1;
    } else {
      map.set(group.id, {
        id: group.id,
        name: group.name,
        shared: group.shared,
        count: 1,
      });
    }
  }
  const groups = Array.from(map.values()).sort((a, b) => {
    if (a.shared !== b.shared) return a.shared ? -1 : 1;
    return a.name.localeCompare(b.name, 'zh-CN');
  });
  return { groups, ungroupedCount };
}

export function matchesPoolFilter(
  node: NodeRecord,
  query: string,
  filter: PoolFilter,
  selectedIds: ReadonlySet<string>,
  groupFilter = 'all',
): boolean {
  if (filter === 'unselected' && selectedIds.has(node.id)) return false;
  if (filter === 'online' && node.state !== 'online') return false;
  if (groupFilter !== 'all') {
    const group = (node.categories ?? []).find((cat) => cat.kind === 'group');
    if (groupFilter === 'ungrouped') {
      if (group) return false;
    } else if (group?.id !== groupFilter) {
      return false;
    }
  }
  const q = query.trim().toLocaleLowerCase();
  if (!q) return true;
  const fields = [
    node.name,
    node.id,
    nodeRegion(node.location),
    formatRegionCode(node.location?.country_code),
    ...(node.categories ?? []).map((c) => c.name),
  ];
  return fields.some((value) => value.toLocaleLowerCase().includes(q));
}

export function matchesDraftSearch(
  entry: DraftNode,
  node: NodeRecord | undefined,
  query: string,
): boolean {
  const q = query.trim().toLocaleLowerCase();
  if (!q) return true;
  const fields = [
    entry.alias,
    entry.id,
    node?.name ?? '',
    nodeRegion(node?.location),
    formatRegionCode(node?.location?.country_code),
    ...(node?.categories ?? []).map((c) => c.name),
  ];
  return fields.some((value) => value.toLocaleLowerCase().includes(q));
}

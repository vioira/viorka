import { ApiError } from './client';

export type Page<T> = { items: T[]; total: number };

export async function readAllPages<T>(
  size: number,
  fetchPage: (index: number, size: number) => Promise<Page<T>>,
  key: (item: T) => string,
  maximum = Infinity,
): Promise<T[]> {
  const items = new Map<string, T>();
  let last = 1;
  for (let index = 1; index <= last; index++) {
    const page = await fetchPage(index, size);
    if (index === 1) last = Math.ceil(page.total / size);
    if (page.total > maximum) throw new ApiError('列表数量超过选择器上限。', 'invalid-response');
    const previous = items.size;
    for (const item of page.items) items.set(key(item), item);
    if (page.items.length && items.size === previous)
      throw new ApiError('分页数据重复，请刷新重试。', 'invalid-response');
    if (page.items.length < size || index * size >= page.total) break;
  }
  return [...items.values()];
}

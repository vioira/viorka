import { useCallback, useState } from 'react';
import { listNodeOptions, type NodeOption } from '@/api/nodes';
import ScrollPicker from '@/components/scroll-picker';
import { optionId, useScrollList } from '@/hooks/use-scroll-list';

export default function TaskNodeFilter({
  hideLabel,
  value,
  name,
  onValueChange,
}: {
  hideLabel: boolean;
  value: string;
  name?: string;
  onValueChange: (id: string) => void;
}) {
  const [picked, setPicked] = useState<NodeOption>();
  const [query, setQuery] = useState<string | null>(null);
  const search = query?.trim() ?? '';
  const fetchPage = useCallback(
    (index: number, signal: AbortSignal, size: number) =>
      listNodeOptions(index, search, signal, size),
    [search],
  );
  const list = useScrollList({
    fetchPage,
    keyOf: optionId,
    enabled: query !== null,
    debounceMs: search ? 180 : 0,
    errorTitle: '未能读取节点筛选项',
  });
  const items = list.items ?? [];
  const selected = items.find((item) => item.id === value);
  const selectedName = selected?.name || name || (picked?.id === value && picked.name);
  const label = value ? selectedName || `节点 ${value}` : '全部节点';
  const options = items.map((item) => ({ value: item.id, label: item.name, detail: item.id }));
  if (!search) {
    // Keep deep links and the reset action usable even when the first request fails.
    if (value && !selected) options.unshift({ value, label, detail: selectedName ? value : '' });
    options.unshift({ value: '', label: '全部节点', detail: '' });
  }
  return (
    <ScrollPicker
      label="按节点筛选"
      hideLabel={hideLabel}
      searchLabel="搜索节点名称或 ID"
      placeholder={label}
      remoteSearch={{ query, onChange: setQuery }}
      list={list}
      value={value}
      options={options}
      onValueChange={(id) => {
        if (id !== value) setPicked(items.find((item) => item.id === id));
        onValueChange(id);
      }}
    />
  );
}

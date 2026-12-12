import { useCallback } from 'react';
import { listPorts, type PortAllocation, portEndpoint } from '@/api/port-allocations';
import ScrollListEnd from '@/components/scroll-list-end';
import ScrollPicker from '@/components/scroll-picker';
import { optionId, useScrollList } from '@/hooks/use-scroll-list';

export default function PortPicker({
  node,
  transport,
  onPick,
}: {
  node: string;
  transport: 'tcp' | 'udp';
  onPick: (item: PortAllocation) => void;
}) {
  const fetchPage = useCallback(
    (index: number, signal: AbortSignal, size: number) =>
      listPorts(node, true, index, signal, size),
    [node],
  );
  const list = useScrollList({
    fetchPage,
    keyOf: optionId,
    pageSize: 100,
    errorTitle: '未能读取可用端口',
  });
  const items = list.items?.filter((item) => item.transport === transport) ?? [];
  return (
    <div className="min-w-0 space-y-2">
      <ScrollPicker
        key={`${node}-${transport}`}
        label="从端口池填入映射"
        searchLabel="搜索 IP 或端口"
        list={list}
        placeholder={
          !list.items
            ? list.loading
              ? '正在读取端口池…'
              : '端口池尚未读取'
            : items.length || list.hasMore
              ? '选择公网与监听端口'
              : `没有可用的 ${transport.toUpperCase()} 映射`
        }
        options={items.map((item) => ({
          value: item.id,
          label: `${portEndpoint(item.public_host, item.public_port)} → ${portEndpoint(item.private_host, item.private_port)}`,
        }))}
        onValueChange={(id) => {
          const item = items.find((v) => v.id === id);
          if (item) onPick(item);
        }}
      />
      {!list.items && list.failed && <ScrollListEnd list={list} />}
    </div>
  );
}

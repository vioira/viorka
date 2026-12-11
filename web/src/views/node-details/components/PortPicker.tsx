import { type PortAllocation, portEndpoint } from '@/api/port-allocations';
import { Button } from '@/components/arc/button/button';
import { Select } from '@/components/arc/select/select';
import Pagination from '@/components/pagination';
import { usePortAllocations } from './use-port-allocations';

export default function PortPicker({
  node,
  transport,
  onPick,
}: {
  node: string;
  transport: 'tcp' | 'udp';
  onPick: (item: PortAllocation) => void;
}) {
  const { page, load, loading, paging } = usePortAllocations(node, true);
  const items = page?.items.filter((item) => item.transport === transport) ?? [];
  return (
    <div className="space-y-2">
      <Select
        label="从端口池填入映射"
        value=""
        disabled={!items.length}
        placeholder={
          loading
            ? '正在读取端口池'
            : !page
              ? '端口池尚未读取'
              : items.length
                ? '选择公网与监听端口'
                : '此页没有可用映射'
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
      {!page && !loading && (
        <Button variant="secondary" onClick={() => void load()}>
          重新读取端口
        </Button>
      )}
      {page && (
        <Pagination
          label="可用端口分页"
          {...paging}
          total={page.total}
          busy={loading}
          maxPageSize={100}
        />
      )}
    </div>
  );
}

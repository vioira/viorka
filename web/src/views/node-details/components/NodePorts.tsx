import { useId, useState } from 'react';
import {
  deletePort,
  type PortAllocation,
  type PortMapping,
  portEndpoint,
  savePorts,
} from '@/api/port-allocations';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import EmptyStates from '@/components/empty-states';
import Pagination from '@/components/pagination';
import { RefreshButton } from '@/components/refresh-button';
import { usePortAllocations } from './use-port-allocations';

const initial: PortMapping = {
  public_host: '',
  public_port: 0,
  private_host: '',
  private_port: 0,
  transport: 'tcp',
  owner: 'provider',
  state: 'assigned',
};
const states = { assigned: '已分配', active: '使用中', inactive: '已停用' };
const owners = { provider: '服务商', node: '节点', manual: '手动' };
export default function NodePorts({ node, csrfToken }: { node: string; csrfToken: string }) {
  const { page, load, loading, paging } = usePortAllocations(node, false);
  const [editing, setEditing] = useState<string | null>(null);
  const [value, setValue] = useState(initial);
  const [count, setCount] = useState(1);
  const [removing, setRemoving] = useState<PortAllocation | null>(null);
  const [busy, setBusy] = useState(false);
  const { toast } = useToastStack();
  const form = useId();
  function edit(item?: PortAllocation) {
    if (item) {
      const { id, ...mapping } = item;
      setEditing(id);
      setValue(mapping);
    } else {
      setEditing('');
      setValue(initial);
    }
    setCount(1);
  }
  async function apply(remove: boolean) {
    if (busy) return;
    setBusy(true);
    try {
      if (remove && removing) {
        await deletePort(node, removing.id, csrfToken);
        setRemoving(null);
      } else if (!remove && editing !== null) {
        await savePorts(node, editing, value, count, csrfToken);
        setEditing(null);
      }
      toast({
        id: 'port-mapping-saved',
        type: 'success',
        title: remove ? '已删除端口映射' : '已保存端口映射',
      });
      await load();
    } catch (error) {
      toast({
        id: 'port-mapping-failed',
        type: 'error',
        title: '端口映射未更新',
        description: error instanceof Error ? error.message : '请刷新后重试。',
      });
    } finally {
      setBusy(false);
    }
  }
  return (
    <section className="v-card space-y-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <h2 className="v-card-title">端口池</h2>
        <div className="flex gap-2">
          <RefreshButton
            label="刷新端口"
            variant="ghost"
            loading={loading}
            disabled={loading}
            onClick={() => load()}
          />
          <Button variant="secondary" disabled={!page || loading} onClick={() => edit()}>
            登记端口
          </Button>
        </div>
      </div>
      {page?.items.length ? (
        <ul className="divide-y divide-border">
          {page.items.map((item) => (
            <li key={item.id} className="flex flex-wrap items-center justify-between gap-3 py-3">
              <div className="min-w-0 space-y-1">
                <p className="font-mono text-(length:--text-sm) tabular-nums wrap-anywhere">
                  {portEndpoint(item.public_host, item.public_port)} →{' '}
                  {portEndpoint(item.private_host, item.private_port)}
                </p>
                <p className="text-(length:--text-xs) text-text-secondary">
                  {item.transport.toUpperCase()} / {owners[item.owner]} / {states[item.state]}
                </p>
              </div>
              <div className="flex gap-2">
                <Button size="sm" variant="secondary" onClick={() => edit(item)}>
                  编辑映射
                </Button>
                <Button size="sm" variant="ghost" onClick={() => setRemoving(item)}>
                  删除映射
                </Button>
              </div>
            </li>
          ))}
        </ul>
      ) : (
        <EmptyStates
          compact
          headingLevel={3}
          variant={page ? 'empty' : 'unknown'}
          title={page ? '尚未登记端口' : loading ? '正在读取端口池' : '端口池尚未读取'}
        />
      )}
      {page && (
        <Pagination
          label="端口池分页"
          {...paging}
          total={page.total}
          busy={loading}
          maxPageSize={100}
        />
      )}
      <Drawer
        open={editing !== null}
        onOpenChange={(open) => {
          if (!open && !busy) setEditing(null);
        }}
      >
        <DrawerContent
          title={editing ? '编辑端口映射' : '登记端口映射'}
          description="请填写服务商已配置的映射。登记记录用于核对监听端口与公网探测授权。"
          footer={
            <>
              <Button variant="ghost" disabled={busy} onClick={() => setEditing(null)}>
                取消
              </Button>
              <Button variant="secondary" type="submit" form={form} loading={busy} disabled={busy}>
                保存映射
              </Button>
            </>
          }
        >
          <form
            id={form}
            onSubmit={(e) => {
              e.preventDefault();
              void apply(false);
            }}
            className="grid gap-4 sm:grid-cols-2 [&_label]:text-text-secondary! [&_[id$=-description]]:text-text-secondary! [&_input:focus]:border-(--accent-strong)!"
          >
            <Input
              required
              label="公网 IP 或域名"
              maxLength={253}
              value={value.public_host}
              onChange={(e) => setValue({ ...value, public_host: e.target.value })}
            />
            <Input
              required
              label="公网起始端口"
              type="number"
              min={1}
              max={65536 - count}
              value={value.public_port || ''}
              onChange={(e) => setValue({ ...value, public_port: Number(e.target.value) })}
            />
            <Input
              required
              label="节点接口 IP"
              maxLength={45}
              value={value.private_host}
              onChange={(e) => setValue({ ...value, private_host: e.target.value })}
            />
            <Input
              required
              label="节点起始端口"
              type="number"
              min={1}
              max={65536 - count}
              value={value.private_port || ''}
              onChange={(e) => setValue({ ...value, private_port: Number(e.target.value) })}
            />
            {!editing && (
              <Input
                required
                label="连续端口数量"
                type="number"
                min={1}
                max={256}
                value={count || ''}
                description="单次最多 256 个，公网和节点端口依次递增。"
                onChange={(e) => setCount(Number(e.target.value))}
              />
            )}
            <Select
              label="传输协议"
              value={value.transport}
              options={[
                { value: 'tcp', label: 'TCP' },
                { value: 'udp', label: 'UDP' },
              ]}
              onValueChange={(v) =>
                setValue({ ...value, transport: v as PortMapping['transport'] })
              }
            />
            <Select
              label="归属"
              value={value.owner}
              options={Object.entries(owners).map(([v, label]) => ({ value: v, label }))}
              onValueChange={(v) => setValue({ ...value, owner: v as PortMapping['owner'] })}
            />
            <Select
              label="状态"
              value={value.state}
              options={Object.entries(states).map(([v, label]) => ({ value: v, label }))}
              onValueChange={(v) => setValue({ ...value, state: v as PortMapping['state'] })}
            />
            <Input
              label="服务商名称"
              maxLength={128}
              value={value.provider_name ?? ''}
              onChange={(e) => setValue({ ...value, provider_name: e.target.value })}
            />
            <Input
              label="备注"
              maxLength={512}
              value={value.note ?? ''}
              onChange={(e) => setValue({ ...value, note: e.target.value })}
            />
          </form>
        </DrawerContent>
      </Drawer>
      <Dialog
        open={!!removing}
        onOpenChange={(open) => {
          if (!open && !busy) setRemoving(null);
        }}
      >
        <DialogContent
          title="删除端口映射"
          description={
            removing
              ? `删除 ${portEndpoint(removing.public_host, removing.public_port)} 后，依赖该映射的中转线路可能无法继续探测或导出。`
              : undefined
          }
          footer={
            <>
              <Button variant="secondary" disabled={busy} onClick={() => setRemoving(null)}>
                取消
              </Button>
              <Button variant="danger" disabled={busy} loading={busy} onClick={() => apply(true)}>
                删除映射
              </Button>
            </>
          }
        />
      </Dialog>
    </section>
  );
}

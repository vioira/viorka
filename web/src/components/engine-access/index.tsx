import { useCallback, useEffect, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import {
  activeTeamAccounts,
  type EngineGrant,
  listEngineAccess,
  removeEngineAccess,
  saveEngineAccess,
} from '@/api/engine-access';
import { listAllNodes } from '@/api/nodes';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogClose, DialogContent } from '@/components/arc/dialog/dialog';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { RefreshButton } from '@/components/refresh-button';

type Props = {
  session: Session;
  id: string;
  scope: 'nodes' | 'users';
  role?: Session['user']['role'];
};
type Choice = { value: string; label: string; role?: Session['user']['role'] };
export default function EngineAccess({ session, id, scope, role }: Props) {
  const { toast } = useToastStack();
  const [rows, setRows] = useState<EngineGrant[] | null>(null);
  const [options, setOptions] = useState<Choice[]>([]);
  const [pick, setPick] = useState('');
  const [manage, setManage] = useState(false);
  const [allowExport, setAllowExport] = useState(false);
  const [pending, setPending] = useState(false);
  const [ready, setReady] = useState(false);
  const [remove, setRemove] = useState<EngineGrant | null>(null);
  const request = useRef<AbortController | null>(null);
  const byNode = scope === 'nodes';
  const load = useCallback(async () => {
    request.current?.abort();
    const ctrl = new AbortController();
    request.current = ctrl;
    setReady(false);
    try {
      const [grants, choices] = await Promise.all([
        listEngineAccess(scope, id, ctrl.signal),
        byNode
          ? activeTeamAccounts(ctrl.signal).then((a) =>
              a
                .filter((u) => u.role !== 'admin')
                .map((u) => ({ value: u.id, label: u.username, role: u.role })),
            )
          : listAllNodes(ctrl.signal, false).then((nodes) =>
              nodes.map((n) => ({ value: n.id, label: n.name || n.id })),
            ),
      ]);
      if (ctrl.signal.aborted) return;
      setRows(grants.items);
      setOptions(choices);
      setReady(true);
    } catch (e) {
      if (!ctrl.signal.aborted)
        toast({
          id: `access-read-${scope}-${id}`,
          type: 'error',
          title: '读取节点授权失败',
          description: e instanceof Error ? e.message : '请刷新后重试。',
        });
    }
  }, [byNode, id, scope, toast]);
  useEffect(() => {
    void load();
    return () => request.current?.abort();
  }, [load]);
  function choose(value: string) {
    setPick(value);
    const row = rows?.find((r) => (byNode ? r.user_id : r.node_id) === value);
    setManage(row?.can_manage ?? false);
    setAllowExport(row?.can_export ?? false);
  }
  const writable = (byNode ? options.find((o) => o.value === pick)?.role : role) === 'operator';
  async function apply(deleteRow: EngineGrant | null) {
    if (pending || !ready || (!deleteRow && !pick)) return;
    setPending(true);
    try {
      if (deleteRow) await removeEngineAccess(session, deleteRow.node_id, deleteRow.user_id);
      else
        await saveEngineAccess(
          session,
          byNode ? id : pick,
          byNode ? pick : id,
          writable && manage,
          allowExport,
        );
      setRemove(null);
      choose('');
      if (!request.current?.signal.aborted) void load();
      toast({
        id: `access-saved-${scope}-${id}`,
        type: 'success',
        title: deleteRow ? '已收回节点授权' : '已保存节点授权',
      });
    } catch (e) {
      toast({
        id: `access-save-${scope}-${id}`,
        type: 'error',
        title: '节点授权未更新',
        description: e instanceof Error ? e.message : '请刷新后重试。',
      });
    } finally {
      setPending(false);
    }
  }
  return (
    <section className="space-y-4 border-t border-border pt-5" aria-label="节点引擎授权">
      <div className="flex items-center justify-between gap-2">
        <h3 className="font-medium">节点引擎授权</h3>
        <RefreshButton
          label="刷新授权"
          variant="ghost"
          disabled={pending}
          onClick={() => void load()}
        />
      </div>
      {rows?.length ? (
        <ul className="divide-y divide-border">
          {rows.map((row) => (
            <li
              key={`${row.user_id}-${row.node_id}`}
              className="flex items-center justify-between gap-3 py-2"
            >
              <div className="min-w-0">
                <p className="wrap-anywhere">{byNode ? row.username : row.node_name}</p>
                <p className="text-(length:--text-xs) text-text-secondary">
                  {['查看引擎', row.can_manage ? '管理引擎' : '', row.can_export ? '导出凭据' : '']
                    .filter(Boolean)
                    .join('、')}
                </p>
              </div>
              <Button variant="ghost" disabled={!ready || pending} onClick={() => setRemove(row)}>
                收回授权
              </Button>
            </li>
          ))}
        </ul>
      ) : (
        <p className="text-text-secondary">{rows ? '暂无节点授权' : '授权尚未读取'}</p>
      )}
      <Select
        label={byNode ? '团队成员' : '授权节点'}
        placeholder={byNode ? '选择成员' : '选择节点'}
        value={pick}
        onValueChange={choose}
        disabled={!ready || pending}
        options={options}
      />
      <div className="flex flex-wrap gap-4">
        <Checkbox
          label="管理引擎"
          checked={writable && manage}
          disabled={!ready || pending || !pick || !writable}
          onCheckedChange={(v) => setManage(v === true)}
        />
        <Checkbox
          label="导出凭据"
          checked={allowExport}
          disabled={!ready || pending || !pick}
          onCheckedChange={(v) => setAllowExport(v === true)}
        />
      </div>
      <Button variant="secondary" disabled={!ready || pending || !pick} onClick={() => apply(null)}>
        保存节点授权
      </Button>
      <Dialog
        open={!!remove}
        onOpenChange={(v) => {
          if (!v && !pending) setRemove(null);
        }}
      >
        <DialogContent
          title="收回节点授权？"
          description={
            remove
              ? `${remove.username} 将失去 ${remove.node_name} 的引擎查看、管理和凭据导出授权。`
              : undefined
          }
          footer={
            <>
              <DialogClose asChild>
                <Button variant="secondary" disabled={pending}>
                  返回
                </Button>
              </DialogClose>
              <Button variant="danger" loading={pending} onClick={() => apply(remove)}>
                收回授权
              </Button>
            </>
          }
        />
      </Dialog>
    </section>
  );
}

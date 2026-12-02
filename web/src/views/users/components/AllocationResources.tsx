import { listRelays } from '@/api/relays';
import { listSubscriptions } from '@/api/subscriptions';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import InitialSkeleton from '@/components/initial-skeleton';
import { useSubscriptionPages } from '@/views/subscriptions/components/useSubscriptionPages';

type Option = { id: string; name: string };

async function relayOptions(after: string, signal: AbortSignal) {
  const page = await listRelays(undefined, undefined, after, signal);
  return {
    items: page.items.map((r) => ({ id: r.id, name: r.draft.name })),
    next_cursor: page.next_cursor ?? '',
  };
}

async function subscriptionOptions(after: string, signal: AbortSignal) {
  const page = await listSubscriptions(after, '', 'all', signal);
  return {
    items: page.items
      .filter((s) => !s.revoked)
      .map((s) => ({
        id: s.id,
        name: s.related_relay_names?.length
          ? `${s.name}（关联中转：${s.related_relay_names.join('、')}）`
          : s.name,
      })),
    next_cursor: page.next_cursor,
  };
}

export default function AllocationResources({
  kind,
  selected,
  initial,
  onChange,
}: {
  kind: 'relay' | 'subscription';
  selected: string[];
  initial: Option[];
  onChange: (value: string[]) => void;
}) {
  const label = kind === 'relay' ? '中转隧道' : '关联订阅';
  const { items, cursor, load, loading } = useSubscriptionPages<Option>(
    kind,
    kind === 'relay' ? relayOptions : subscriptionOptions,
    `allocation-${kind}`,
    `无法读取${label}`,
  );
  const options = new Map<string, string>();
  for (const id of selected) options.set(id, id);
  for (const item of [...initial, ...(items ?? [])]) options.set(item.id, item.name || item.id);
  return (
    <fieldset className="min-w-0 space-y-3">
      <legend className="font-medium">
        {label}（已选 {selected.length}）
      </legend>
      <p className="text-sm text-text-secondary">
        {kind === 'relay'
          ? '此处单独分配中转。随订阅归属的线路无需重复勾选。'
          : '选中订阅后，其落地服务的关联中转自动归属该用户。'}
      </p>
      {options.size > 0 && (
        <ul className="max-h-56 space-y-2 overflow-y-auto p-1 [overflow-wrap:anywhere]">
          {Array.from(options, ([id, name]) => (
            <li key={id}>
              <Checkbox
                label={name}
                checked={selected.includes(id)}
                disabled={!selected.includes(id) && selected.length >= 100}
                onCheckedChange={(value) =>
                  onChange(value === true ? [...selected, id] : selected.filter((v) => v !== id))
                }
              />
            </li>
          ))}
        </ul>
      )}
      {!items && loading && <InitialSkeleton label={`正在读取${label}`} lines={2} />}
      {items && !options.size && <p className="text-sm text-text-secondary">暂无可选{label}</p>}
      {(!items || cursor) && !loading && (
        <Button type="button" size="sm" variant="secondary" onClick={() => void load(cursor || '')}>
          {items ? '加载更多' : '重新读取'}
          {label}
        </Button>
      )}
    </fieldset>
  );
}

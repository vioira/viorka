import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { type EngineRecord, getRelayImpacts, type RelayReview } from '@/api/engines';
import { landingLabels } from '@/api/relays';
import { Button } from '@/components/arc/button/button';
import { relayRoutePath } from '@/components/proxy/relay-meta';

export type ReviewTarget = { engine: EngineRecord; rotate?: string; restore?: boolean };
const reasons: Record<string, string> = {
  deleted: '删除服务',
  disabled: '停用服务',
  enabled: '启用服务',
  listen: '监听变化',
  dial: '公网拨号变化',
  protocol: '协议变化',
  handshake: '握手变化',
  credentials: '凭据变化',
};

export function useRelayReview(target: ReviewTarget | undefined, open: boolean) {
  const id = target?.engine.id;
  const version = target?.engine.draft.version;
  const published = target?.engine.published_revision;
  const rotate = target?.rotate;
  const restore = target?.restore;
  const [attempt, setAttempt] = useState(0);
  const key = JSON.stringify([id, version, published, rotate, restore, attempt]);
  const [result, setResult] = useState<{ key: string; review?: RelayReview }>();
  useEffect(() => {
    setResult(undefined);
    if (!open || !id) return;
    const c = new AbortController();
    void getRelayImpacts(id, rotate, restore, c.signal)
      .then((review) => {
        if (c.signal.aborted) return;
        if (
          review.engine_id !== id ||
          review.draft_version !== version ||
          review.published_revision !== published ||
          !/^[a-f0-9]{64}$/.test(review.snapshot) ||
          !Array.isArray(review.items) ||
          !review.items.every(
            (item) =>
              typeof item.id === 'string' &&
              item.id &&
              typeof item.name === 'string' &&
              Array.isArray(item.roles) &&
              item.roles.length &&
              item.roles.every((role) => Object.hasOwn(landingLabels, role)) &&
              Array.isArray(item.reasons) &&
              item.reasons.length &&
              item.reasons.every((reason) => Object.hasOwn(reasons, reason)) &&
              [item.draft_version, item.target_revision, item.serving_revision].every(
                (v) => Number.isSafeInteger(v) && v >= 0,
              ),
          )
        )
          throw new Error('无法核实关联线路');
        setResult({ key, review });
      })
      .catch(() => {
        if (!c.signal.aborted) setResult({ key });
      });
    return () => c.abort();
  }, [id, version, published, rotate, restore, key, open]);
  const current = open && result?.key === key ? result : undefined;
  return {
    review: current?.review,
    failed: !!current && !current.review,
    retry: () => setAttempt((v) => v + 1),
  };
}

export function RelayImpactReview({
  state,
  refresh,
}: {
  state: ReturnType<typeof useRelayReview>;
  refresh: () => Promise<void>;
}) {
  const { review, failed, retry } = state;
  if (!review)
    return (
      <div
        role="status"
        className="flex flex-wrap items-center gap-2 text-(length:--text-sm) text-text-secondary"
      >
        {failed ? '尚未核实关联线路，请重新读取' : '正在核实关联线路…'}
        {failed && (
          <Button
            size="sm"
            variant="secondary"
            type="button"
            onClick={async () => {
              try {
                await refresh();
              } finally {
                retry();
              }
            }}
          >
            重新核实
          </Button>
        )}
      </div>
    );
  return (
    <section aria-label="关联中转线路影响" className="min-w-0 space-y-2 text-(length:--text-sm)">
      <h3 className="font-medium">受影响的可见线路（{review.items.length} 条）</h3>
      {review.items.length > 0 && (
        <ul className="divide-y divide-border-subtle">
          {review.items.map((item) => (
            <li key={item.id} className="space-y-1 py-2 wrap-anywhere">
              <Link className="text-accent underline" to={relayRoutePath(item.id)}>
                {item.name}，查看诊断
              </Link>
              <p className="text-text-secondary">
                {item.roles
                  .map((role) =>
                    role === 'draft' && item.roles.length > 1 ? '草稿' : landingLabels[role],
                  )
                  .join('、')}
                ，{item.reasons.map((r) => reasons[r]).join('、')}
              </p>
              <p className="text-(length:--text-xs) tabular-nums text-text-muted">
                草稿 v{item.draft_version}，目标 r{item.target_revision}，生效{' '}
                {item.serving_revision ? `r${item.serving_revision}` : '未确认'}
              </p>
            </li>
          ))}
        </ul>
      )}
    </section>
  );
}

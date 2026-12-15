import { useEffect, useRef, useState } from 'react';
import {
  checkAlertSampling,
  metricLabels,
  type SamplingCheck,
  type SamplingRisk,
} from '@/api/alerts';
import { ApiError } from '@/api/client';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import Pagination from '@/components/pagination';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

type Review = {
  draft: SamplingCheck;
  proceed: () => void;
  result?: { items: SamplingRisk[]; total: number; page: number; pageSize: number };
};

export function SamplingAdvice({ risk }: { risk: SamplingRisk }) {
  const exact = (risk.snapshot_gap_seconds ?? risk.interval_seconds) === risk.window_minutes * 60;
  return (
    <li className="space-y-1 wrap-anywhere py-3 text-sm tabular-nums">
      <div className="font-medium">
        {risk.node_name}
        {risk.rule_name && ` / ${risk.rule_name}`}
      </div>
      <p className="text-xs text-text-secondary">
        {risk.rule_id ? `规则 ID ${risk.rule_id}` : `节点 ID ${risk.node_id}`}
      </p>
      <p>
        {metricLabels[risk.metric]}
        {risk.snapshot_gap_seconds
          ? `每 ${risk.interval_seconds} 秒上报一次，相邻快照可能相隔 ${risk.snapshot_gap_seconds} 秒。`
          : `每 ${risk.interval_seconds} 秒采样一次。`}
        {risk.window_minutes} 分钟窗口
        {exact ? '遇到采样延迟时可能少于两点。' : '内通常只有一个采样点。'}
      </p>
      <p className="text-text-secondary">建议将窗口设为至少 {risk.suggested_minutes} 分钟。</p>
    </li>
  );
}

// The draft and its save callback stay together across preview pages. A page
// change or retry must never commit a draft without an explicit decision.
export function useAlertSampling(token: string) {
  const [review, setReview] = useState<Review>();
  const [checking, setChecking] = useState(false);
  const request = useRef<AbortController | null>(null);
  const trigger = useRef<HTMLElement | null>(null);
  const [, report] = useToastFeedback('error', 'alert-sampling');
  useEffect(() => () => request.current?.abort(), []);

  function close() {
    request.current?.abort();
    setChecking(false);
    setReview(undefined);
  }

  async function load(current: Review, page: number, pageSize: number, first = false) {
    request.current?.abort();
    const ctl = new AbortController();
    request.current = ctl;
    setChecking(true);
    try {
      const result = await checkAlertSampling(token, current.draft, page, pageSize, ctl.signal);
      if (ctl.signal.aborted) return;
      report('');
      if (first && result.total === 0) {
        current.proceed();
        return;
      }
      setReview({ ...current, result: { ...result, page, pageSize } });
    } catch (error) {
      if (ctl.signal.aborted) return;
      report(`无法检查告警采样周期。${error instanceof Error ? error.message : '请重试。'}`);
      if (error instanceof ApiError && [400, 401, 403].includes(error.status ?? 0)) return;
      setReview(current);
    } finally {
      if (!ctl.signal.aborted) setChecking(false);
    }
  }

  function check(draft: SamplingCheck, proceed: () => void) {
    trigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
    void load({ draft, proceed }, 1, 10, true);
  }

  const result = review?.result;
  const dialog = (
    <Dialog
      open={!!review}
      onOpenChange={(open) => {
        if (!open) close();
      }}
    >
      <DialogContent
        title={result ? '核对告警统计窗口' : '尚未核对告警统计窗口'}
        description={
          result
            ? '按常规采样周期估算。有效读数需覆盖窗口起点，且窗口内至少有两个采样点。'
            : '可返回重试，或跳过本次检查继续保存。'
        }
        onCloseAutoFocus={(event) => {
          if (trigger.current?.isConnected) {
            event.preventDefault();
            trigger.current.focus();
          }
        }}
        footer={
          <>
            <Button type="button" variant="secondary" onClick={close}>
              返回调整
            </Button>
            <Button
              type="button"
              disabled={checking}
              onClick={() => {
                close();
                review?.proceed();
              }}
            >
              {result?.total === 0 ? '保存更改' : '仍然保存'}
            </Button>
          </>
        }
      >
        {review && result && (
          <div className="space-y-3" aria-busy={checking}>
            {result.total === 0 ? (
              <p>当前没有受影响的规则。</p>
            ) : (
              <ul className="divide-y divide-border">
                {result.items.map((risk) => (
                  <SamplingAdvice key={risk.rule_id ?? risk.node_id} risk={risk} />
                ))}
              </ul>
            )}
            {result.total > 10 && (
              <Pagination
                label="受影响的告警"
                page={result.page}
                pageSize={result.pageSize}
                total={result.total}
                maxPageSize={50}
                busy={checking}
                onPageChange={(page) => void load(review, page, result.pageSize)}
                onPageSizeChange={(size) => void load(review, 1, size)}
              />
            )}
          </div>
        )}
      </DialogContent>
    </Dialog>
  );
  return { check, checking, dialog };
}

import { ClipboardPaste, SlidersHorizontal } from 'lucide-react';
import { useEffect, useId, useRef, useState } from 'react';
import { Link, useOutletContext } from 'react-router';
import type { Session } from '@/api/auth';
import { getTask, parseTask, type TaskRecord } from '@/api/tasks';
import type { TelemetryFast } from '@/api/telemetry';
import { calibrateTraffic, defaultTrafficSettings, gbToBytes } from '@/api/traffic';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { RefreshButton } from '@/components/refresh-button';
import { useServerEvent } from '@/hooks/realtime';
import { bytesToGbInput, formatBytes } from '@/utils/byte-units';
import { trafficTime } from '@/utils/traffic-settings';
import { calibrationReceipt, taskFinished, taskNote } from '@/views/tasks/task-display';
import { CalibrationResult } from './CalibrationResult';
import {
  acceptsCalibrationUpdate,
  type CalibrationRequest,
  calibrationRequest,
} from './calibration-request';

export default function TrafficCalibration({
  id,
  traffic,
  timeZone = defaultTrafficSettings.timezone,
  enabled,
}: {
  id: string;
  traffic?: TelemetryFast['traffic'];
  timeZone?: string;
  enabled: boolean;
}) {
  const formId = useId();
  const session = useOutletContext<Session>();
  const { toast } = useToastStack();
  const period = traffic?.month_start;
  const [draft, setDraft] = useState({ period, rx: '', tx: '' });
  // A dialog can stay open across a reset. Never submit the previous targets
  // against a new period, or discard them during a temporary sampling gap.
  const { rx, tx } = period && draft.period !== period ? { rx: '', tx: '' } : draft;
  const [busy, setBusy] = useState(false);
  const [refreshing, setRefreshing] = useState(false);
  const [task, setTask] = useState<TaskRecord>();
  const request = useRef<CalibrationRequest | undefined>(undefined);
  const mounted = useRef(true);
  const submitting = useRef(false);

  useEffect(() => {
    mounted.current = true;
    return () => {
      mounted.current = false;
    };
  }, []);

  const available =
    !!traffic &&
    traffic.rx_bytes !== undefined &&
    traffic.tx_bytes !== undefined &&
    !traffic.quality.includes('unknown');

  const active = !!task && !taskFinished(task);

  const sequence = useRef(0);
  function apply(next: TaskRecord, submitted = false) {
    const current = request.current;
    if (!current || next.node_id !== id || !acceptsCalibrationUpdate(current, next)) return;
    current.task = next;
    sequence.current++;
    setRefreshing(false);
    setTask(next);
    if (!taskFinished(next)) {
      if (submitted)
        toast({
          id: `traffic-calibration-${id}`,
          type: 'info',
          title: next.state === 'queued' ? '流量校准任务已排队' : '流量校准任务处理中',
          description: taskNote(next),
        });
      return;
    }
    if (next.state === 'succeeded' && calibrationReceipt(next))
      toast({
        id: `traffic-calibration-${id}`,
        type: 'success',
        title: '流量校准已生效',
        description: 'Agent 已保存校准值，后续采样将继续累计。',
      });
    else if (next.state === 'cancelled' || next.state === 'rolled_back')
      toast({
        id: `traffic-calibration-${id}`,
        type: 'info',
        title: next.state === 'cancelled' ? '流量校准任务已取消' : '流量校准任务已回滚',
        description: '核对当前周期和累计值后可重新提交。',
      });
    else
      toast({
        id: `traffic-calibration-${id}`,
        type: 'error',
        title: '流量校准未确认成功',
        description:
          next.state === 'failed'
            ? taskNote(next)
            : '请重新同步节点流量并核对周期，再决定是否重新校准。',
      });
  }
  async function refresh() {
    if (!task || taskFinished(task) || submitting.current) return;
    const version = ++sequence.current;
    setRefreshing(true);
    try {
      const next = await getTask(task.id);
      if (mounted.current && version === sequence.current) apply(next);
    } catch (error) {
      if (
        !mounted.current ||
        version !== sequence.current ||
        (error instanceof Error && error.name === 'AbortError')
      )
        return;
      toast({
        id: `traffic-calibration-read-${id}`,
        type: 'error',
        title: '读取校准任务失败',
        description: error instanceof Error ? error.message : '请重新读取任务。',
      });
    } finally {
      if (mounted.current && version === sequence.current) setRefreshing(false);
    }
  }

  useServerEvent(
    (event) => {
      if (!enabled || !task || !active) return;
      if (event.type === 'ready') {
        void refresh();
        return;
      }
      if (
        event.type !== 'change' ||
        event.change.kind !== 'tasks' ||
        (event.change.task_id && event.change.task_id !== task.id)
      )
        return;
      if (event.change.task?.id === task.id) {
        apply(parseTask(event.change.task));
      } else void refresh();
    },
    enabled && task && active ? [{ kind: 'tasks', task_id: task.id }] : [],
  );

  const refreshLatest = useRef(refresh);
  refreshLatest.current = refresh;
  const selectedTask = active ? task?.id : undefined;
  useEffect(() => {
    if (enabled && selectedTask) void refreshLatest.current();
  }, [selectedTask, enabled]);

  async function submit() {
    if (!enabled || !available || !traffic || submitting.current || active) return;
    submitting.current = true;
    setBusy(true);
    try {
      const down = gbToBytes(rx),
        up = gbToBytes(tx);
      sequence.current++;
      setRefreshing(false);
      request.current = calibrationRequest(request.current, id, traffic.month_start, down, up);
      const next = await calibrateTraffic(
        session,
        id,
        request.current.key,
        traffic.month_start,
        down,
        up,
      );
      if (!mounted.current) return;
      apply(next, true);
    } catch (error) {
      if (error instanceof Error && error.name === 'AbortError') return;
      if (mounted.current)
        toast({
          id: `traffic-calibration-${id}`,
          type: 'error',
          title: '流量校准提交未确认',
          description: `${error instanceof Error ? error.message : '请重试。'} 同一周期和数值重试将复用请求标识。`,
        });
    } finally {
      submitting.current = false;
      if (mounted.current) setBusy(false);
    }
  }

  const targetBytes = (value: string) => {
    try {
      return BigInt(gbToBytes(value));
    } catch {
      return undefined;
    }
  };
  const targets = [targetBytes(rx), targetBytes(tx)] as const;
  const valid = targets.every((target) => target !== undefined);
  return (
    <Dialog>
      <div className="flex flex-wrap items-center gap-3">
        <Link
          to={`/nodes/${encodeURIComponent(id)}?tab=health#calibration-history`}
          className="text-(length:--text-sm) text-accent-strong hover:underline focus-visible:underline"
        >
          查看校准历史
        </Link>
        <DialogTrigger asChild>
          <Button id="traffic-calibration" type="button" variant="secondary" size="sm">
            <SlidersHorizontal size={14} aria-hidden="true" />
            校准本周期流量
          </Button>
        </DialogTrigger>
      </div>
      <DialogContent
        title="本周期流量手动校准"
        description="填写本周期新的收发累计值。校准生效后继续累计，历史采样保持原值。"
        footer={
          <Button
            type="submit"
            form={formId}
            loading={busy}
            disabled={!enabled || !available || busy || active || !valid}
          >
            <SlidersHorizontal size={16} aria-hidden="true" />
            提交校准
          </Button>
        }
      >
        <form
          id={formId}
          className="space-y-6"
          onSubmit={(event) => {
            event.preventDefault();
            event.stopPropagation();
            void submit();
          }}
        >
          <fieldset
            disabled={!enabled || !available || busy || active}
            className="grid min-w-0 gap-6"
          >
            {(
              [
                ['接收（RX / 下行）', traffic?.rx_bytes, rx, 'rx'],
                ['发送（TX / 上行）', traffic?.tx_bytes, tx, 'tx'],
              ] as const
            ).map(([label, bytes, value, field], index) => {
              const target = targets[index];
              const delta =
                bytes !== undefined && target !== undefined ? target - BigInt(bytes) : undefined;
              return (
                <div key={label} className="space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <h4 className="font-medium text-foreground">{label}</h4>
                    <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
                      当前累计 {formatBytes(bytes)}
                    </span>
                  </div>
                  <Input
                    label={`${label}目标累计值（GB）`}
                    inputMode="decimal"
                    value={value}
                    onChange={(e) => setDraft({ period, rx, tx, [field]: e.target.value })}
                    placeholder="填写目标累计值"
                    description="1 GB = 1024 MB"
                  />
                  <p className="min-h-5 text-(length:--text-xs) text-text-secondary tabular-nums">
                    调整量：
                    {delta === undefined
                      ? '待填写'
                      : `${delta < 0n ? '−' : delta > 0n ? '+' : ''}${formatBytes(delta < 0n ? -delta : delta)}`}
                  </p>
                </div>
              );
            })}
          </fieldset>
          <div className="flex flex-wrap items-center justify-between gap-4 border-t border-border pt-4">
            <p className="wrap-anywhere text-(length:--text-xs) text-text-secondary tabular-nums">
              {traffic
                ? `当前周期始于 ${trafficTime(traffic.month_start, timeZone)}（${timeZone}）`
                : '周期未知'}
            </p>
            <div className="flex flex-wrap gap-2">
              <Button
                type="button"
                variant="secondary"
                disabled={!enabled || !available || busy || active}
                onClick={() => {
                  if (traffic?.rx_bytes !== undefined && traffic.tx_bytes !== undefined) {
                    setDraft({
                      period,
                      rx: bytesToGbInput(traffic.rx_bytes),
                      tx: bytesToGbInput(traffic.tx_bytes),
                    });
                  }
                }}
              >
                <ClipboardPaste size={16} aria-hidden="true" />
                填入当前累计值
              </Button>
            </div>
          </div>
          {task && (
            <div
              role="status"
              className="flex flex-wrap items-center justify-between gap-3 border-t border-border pt-4 text-(length:--text-xs)"
            >
              <div className="min-w-0 space-y-1">
                <p
                  className={
                    calibrationReceipt(task)
                      ? 'text-(--status-positive-text)'
                      : task.state === 'failed'
                        ? 'text-(--status-negative-text)'
                        : 'text-text-secondary'
                  }
                >
                  {task.state === 'succeeded' && !calibrationReceipt(task)
                    ? '回执待核对'
                    : ((
                        {
                          queued: '等待派发',
                          dispatched: '已派发，等待接收',
                          accepted: '节点已接收',
                          running: '正在校准',
                          succeeded: '已确认生效',
                          failed: '执行失败',
                          cancelled: '已取消',
                          rolled_back: '已回滚',
                        } as Record<string, string>
                      )[task.state] ?? task.state)}
                </p>
                {(task.state === 'failed' || calibrationReceipt(task)) && (
                  <CalibrationResult task={task} timeZone={timeZone} />
                )}
                <p className="wrap-anywhere text-text-secondary">任务 {task.id}</p>
              </div>
              {active && (
                <RefreshButton
                  label="刷新校准状态"
                  loading={refreshing}
                  disabled={busy}
                  onClick={() => void refresh()}
                />
              )}
            </div>
          )}
        </form>
      </DialogContent>
    </Dialog>
  );
}

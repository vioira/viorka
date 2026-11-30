import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react';
import {
  type ProbeOptions,
  type ProbeResult,
  probeOptions,
  probeReason,
  probeTarget,
} from '@/api/reality-probe';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { Select } from '@/components/arc/select/select';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

interface Props {
  target: string;
  serverName: string;
  csrfToken: string;
  nodeId?: string;
  nodeName?: string;
  onChange: (target: string, serverName: string) => void;
}
export default function RealityTargetFields({
  target,
  serverName,
  csrfToken,
  nodeId,
  nodeName,
  onChange,
}: Props) {
  const [options, setOptions] = useState<ProbeOptions | null>(null);
  const optionsRequest = useRef<AbortController | null>(null);
  const [optionsFailed, setOptionsFailed] = useState(false);
  const [source, setSource] = useState(nodeId ?? '');
  const [names, setNames] = useState<string[]>([]);
  const [checking, setChecking] = useState(false);
  const [open, setOpen] = useState(false);
  const [concurrency, setConcurrency] = useState('4');
  const [running, setRunning] = useState(false);
  const [results, setResults] = useState<Record<string, ProbeResult>>({});
  const [complete, setComplete] = useState(false);
  const request = useRef<AbortController | null>(null);
  const scan = useRef<AbortController | null>(null);
  const trigger = useRef<HTMLButtonElement>(null);
  const apply = useRef(onChange);
  useLayoutEffect(() => {
    apply.current = onChange;
  }, [onChange]);
  const [, report] = useToastFeedback('error', 'reality-probe');
  const loadOptions = useCallback(() => {
    optionsRequest.current?.abort();
    const ctl = new AbortController();
    optionsRequest.current = ctl;
    setOptionsFailed(false);
    probeOptions(ctl.signal)
      .then((data) => {
        if (!ctl.signal.aborted) setOptions(data);
      })
      .catch((e) => {
        if (!ctl.signal.aborted) {
          setOptionsFailed(true);
          report(e.message);
        }
      });
  }, [report]);
  useEffect(() => {
    if (csrfToken) loadOptions();
    return () => optionsRequest.current?.abort();
  }, [loadOptions, csrfToken]);
  useEffect(
    () => () => {
      request.current?.abort();
      scan.current?.abort();
    },
    [],
  );
  const available = Boolean(options && (!source || Object.hasOwn(options.nodes, source)));
  function cancelCheck() {
    request.current?.abort();
    setChecking(false);
  }
  function close() {
    scan.current?.abort();
    setRunning(false);
    setOpen(false);
  }
  async function check(nextTarget: string, name = '', candidates?: string[]) {
    cancelCheck();
    const ctl = new AbortController();
    request.current = ctl;
    setChecking(true);
    try {
      const result = await probeTarget(nextTarget, name, false, source, csrfToken, ctl.signal);
      if (ctl.signal.aborted) return;
      if (!result.successes) throw new Error(probeReason(result.failure));
      const selected = name || result.names[0];
      setNames(candidates ?? result.names);
      // An IP discovery handshake has no SNI. Verify its chosen DNS identity with SNI enabled.
      if (!name && /^(?:\[|\d+\.\d+\.\d+\.\d+:)/.test(nextTarget)) {
        const verified = await probeTarget(
          nextTarget,
          selected,
          false,
          source,
          csrfToken,
          ctl.signal,
        );
        if (ctl.signal.aborted) return;
        if (!verified.successes) throw new Error(probeReason(verified.failure));
      }
      apply.current(nextTarget, selected);
    } catch (e) {
      if (!ctl.signal.aborted) report(e instanceof Error ? e.message : '检测失败，请重试');
    } finally {
      if (!ctl.signal.aborted) setChecking(false);
    }
  }
  async function start() {
    if (!available || !options || running) return;
    const ctl = new AbortController();
    scan.current = ctl;
    setResults({});
    setComplete(false);
    setRunning(true);
    let index = 0;
    const worker = async () => {
      while (!ctl.signal.aborted && index < options.catalog.length) {
        const { domain } = options.catalog[index++];
        const result = await probeTarget(`${domain}:443`, '', true, source, csrfToken, ctl.signal);
        if (!ctl.signal.aborted) setResults((old) => ({ ...old, [domain]: result }));
      }
    };
    try {
      await Promise.all(Array.from({ length: Number(concurrency) }, worker));
      if (!ctl.signal.aborted) setComplete(true);
    } catch (e) {
      if (!ctl.signal.aborted) {
        report(e instanceof Error ? e.message : '请求失败，请重新测试');
        ctl.abort();
      }
    } finally {
      if (scan.current === ctl) setRunning(false);
    }
  }
  const rows = [...(options?.catalog ?? [])];
  if (complete)
    rows.sort(
      (a, b) =>
        results[b.domain].successes - results[a.domain].successes ||
        results[a.domain].average_ms - results[b.domain].average_ms ||
        (a.domain < b.domain ? -1 : 1),
    );
  const candidates = Array.from(new Set([serverName, ...names].filter(Boolean)));
  return (
    <div className="min-w-0 space-y-3">
      <Input
        label="握手目标"
        name="target"
        value={target}
        placeholder="example.org:443"
        maxLength={260}
        onChange={(e) => {
          cancelCheck();
          setNames([]);
          onChange(e.target.value, '');
        }}
      />
      {!nodeId && options && (
        <Select
          label="测试位置"
          value={source ? `node/${source}` : 'panel'}
          options={[
            { value: 'panel', label: 'Panel' },
            ...Object.entries(options.nodes).map(([id, label]) => ({ value: `node/${id}`, label })),
          ]}
          onValueChange={(v) => {
            cancelCheck();
            setSource(v === 'panel' ? '' : v.slice(5));
            setNames([]);
            setResults({});
            setComplete(false);
          }}
        />
      )}
      {nodeId && (
        <p className="text-(length:--text-xs) text-text-secondary">
          测试节点 {nodeName}
          {options && !available ? '（离线、未授权或 Agent 需升级）' : ''}
        </p>
      )}
      <div className="flex flex-wrap gap-2">
        <Button
          type="button"
          variant="secondary"
          disabled={!available || !target || checking}
          onClick={() => check(target)}
        >
          {checking ? '检测中…' : '检测目标'}
        </Button>
        <Button
          ref={trigger}
          type="button"
          variant="secondary"
          disabled={!options || checking}
          onClick={() => setOpen(true)}
        >
          域名优选
        </Button>
        {(optionsFailed || (nodeId && options && !available)) && (
          <Button type="button" variant="ghost" onClick={loadOptions}>
            重新读取测试位置
          </Button>
        )}
      </div>
      <Select
        name="server_name"
        label="SNI"
        placeholder="检测握手目标后选择"
        value={serverName}
        disabled={
          !available || checking || names.length === 0 || (names.length === 1 && !!serverName)
        }
        options={candidates.map((value) => ({ value, label: value }))}
        onValueChange={(name) => check(target, name, names)}
      />
      <Dialog
        open={open}
        onOpenChange={(v) => {
          if (!v) close();
        }}
      >
        <DialogContent
          title="REALITY SNI 域名优选"
          description={`测试位置：${nodeName ?? options?.nodes[source] ?? 'Panel'}`}
          className="[--dialog-width:760px]"
          onCloseAutoFocus={(e) => {
            e.preventDefault();
            trigger.current?.focus();
          }}
        >
          <div className="flex flex-wrap items-end gap-3">
            <Select
              label="并发数"
              value={concurrency}
              disabled={running}
              options={['1', '2', '3', '4'].map((value) => ({ value, label: value }))}
              onValueChange={setConcurrency}
            />
            <Button
              type="button"
              variant="secondary"
              disabled={!available || running}
              onClick={start}
            >
              开始测试
            </Button>
            {running && (
              <Button
                type="button"
                variant="secondary"
                onClick={() => {
                  scan.current?.abort();
                  setRunning(false);
                }}
              >
                停止测试
              </Button>
            )}
            <p role="status" className="text-(length:--text-sm) tabular-nums">
              已测 {Object.keys(results).length} / {rows.length}
            </p>
          </div>
          <ul
            className="mt-4 max-h-[50dvh] divide-y divide-border overflow-y-auto"
            aria-label="候选域名"
          >
            {rows.map(({ domain, category }) => {
              const r = results[domain];
              return (
                <li key={domain} className="flex flex-wrap items-center justify-between gap-2 py-2">
                  <div className="min-w-0 flex-1">
                    <p className="wrap-anywhere text-(length:--text-sm)">{domain}</p>
                    <p className="text-(length:--text-xs) text-text-secondary">{category}</p>
                  </div>
                  <div className="text-right text-(length:--text-xs) tabular-nums">
                    {r ? (
                      <>
                        <p>
                          {r.successes}/3 成功　{r.successes ? `${r.average_ms} ms` : '—'}
                        </p>
                        {r.failure && <p>{probeReason(r.failure)}</p>}
                      </>
                    ) : (
                      '待测试'
                    )}
                  </div>
                  <Button
                    size="sm"
                    type="button"
                    variant="secondary"
                    disabled={!r?.successes || running}
                    onClick={() => {
                      close();
                      cancelCheck();
                      setNames(r.names);
                      onChange(`${domain}:443`, r.names[0]);
                    }}
                  >
                    使用目标
                  </Button>
                </li>
              );
            })}
          </ul>
        </DialogContent>
      </Dialog>
    </div>
  );
}

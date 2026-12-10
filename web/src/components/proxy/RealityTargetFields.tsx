import { ArrowUpDown, Check, Sparkles } from 'lucide-react';
import { useCallback, useEffect, useId, useLayoutEffect, useMemo, useRef, useState } from 'react';
import {
  type ProbeOptions,
  type ProbeResult,
  probeOptions,
  probeReason,
  probeTarget,
  type RealityCandidate,
} from '@/api/reality-probe';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { Checkbox } from '@/components/arc/checkbox/checkbox';
import { Dialog, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import { SearchField } from '@/components/arc/search-field/search-field';
import SegmentedControl from '@/components/arc/segmented-control/segmented-control';
import { Select } from '@/components/arc/select/select';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

export type CatalogGroup = 'all' | 'university' | 'registry' | 'mirror' | 'other';
export type CatalogSortMode = 'recommend' | 'default';

const catalogGroups: { value: CatalogGroup; label: string }[] = [
  { value: 'all', label: '全部' },
  { value: 'university', label: '高校' },
  { value: 'registry', label: '包仓库' },
  { value: 'mirror', label: '镜像与软件' },
  { value: 'other', label: '其他' },
];

export function normalizeRealityTarget(raw: string): string {
  const trimmed = raw.trim();
  if (!trimmed) return '';
  if (/^\[[^\]]+\]:\d+$/.test(trimmed)) return trimmed;
  if (/^\[[^\]]+\]$/.test(trimmed)) return `${trimmed}:443`;
  if (/^[\da-f:]+$/i.test(trimmed) && (trimmed.match(/:/g)?.length ?? 0) >= 2) {
    return `[${trimmed}]:443`;
  }
  if (/^[^:[\]/\s]+$/.test(trimmed)) return `${trimmed}:443`;
  return trimmed;
}

export function catalogGroupOf(category: string): Exclude<CatalogGroup, 'all'> {
  if (category.includes('高校')) return 'university';
  if (category.includes('包仓库')) return 'registry';
  if (
    category.includes('镜像') ||
    category.includes('分发') ||
    category.includes('扩展') ||
    category.includes('元数据')
  ) {
    return 'mirror';
  }
  return 'other';
}

export function sortCatalogRows(
  catalog: RealityCandidate[],
  results: Record<string, ProbeResult>,
  sortMode: CatalogSortMode,
): RealityCandidate[] {
  const rows = [...catalog];
  if (sortMode !== 'recommend' || Object.keys(results).length === 0) return rows;
  return rows.sort((a, b) => {
    const ra = results[a.domain];
    const rb = results[b.domain];
    if (ra && !rb) return -1;
    if (!ra && rb) return 1;
    if (!ra && !rb) return 0;
    if (rb.successes !== ra.successes) return rb.successes - ra.successes;
    if (ra.successes > 0 && rb.successes > 0 && ra.average_ms !== rb.average_ms) {
      return ra.average_ms - rb.average_ms;
    }
    return a.domain < b.domain ? -1 : 1;
  });
}

interface Props {
  target: string;
  serverName: string;
  csrfToken: string;
  nodeId?: string;
  nodeName?: string;
  overridden?: boolean;
  targetError?: string;
  serverNameError?: string;
  onReset?: () => void;
  onChange: (target: string, serverName: string) => void;
}

export default function RealityTargetFields({
  target,
  serverName,
  csrfToken,
  nodeId,
  nodeName,
  overridden = false,
  targetError,
  serverNameError,
  onReset,
  onChange,
}: Props) {
  const targetInputId = useId();
  const [options, setOptions] = useState<ProbeOptions | null>(null);
  const optionsRequest = useRef<AbortController | null>(null);
  const [optionsFailed, setOptionsFailed] = useState(false);
  const source = nodeId ?? '';
  const [names, setNames] = useState<string[]>([]);
  const [verifiedMs, setVerifiedMs] = useState<number | null>(null);
  const [checking, setChecking] = useState(false);
  const [open, setOpen] = useState(false);
  const [concurrency, setConcurrency] = useState('4');
  const [running, setRunning] = useState(false);
  const [results, setResults] = useState<Record<string, ProbeResult>>({});
  const [testingDomains, setTestingDomains] = useState<string[]>([]);
  const [query, setQuery] = useState('');
  const [group, setGroup] = useState<CatalogGroup>('all');
  const [onlyAvailable, setOnlyAvailable] = useState(false);
  const [sortMode, setSortMode] = useState<CatalogSortMode>('recommend');
  const request = useRef<AbortController | null>(null);
  const scan = useRef<AbortController | null>(null);
  const apply = useRef(onChange);
  useLayoutEffect(() => {
    apply.current = onChange;
  }, [onChange]);
  const { toast } = useToastStack();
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

  const available = !source || Boolean(options && Object.hasOwn(options.nodes, source));
  const locationLabel = nodeId
    ? `节点 ${nodeName ?? options?.nodes[source] ?? source}`
    : 'Panel 本机';

  function cancelCheck() {
    request.current?.abort();
    setChecking(false);
  }

  function stopScan() {
    scan.current?.abort();
    setRunning(false);
    setTestingDomains([]);
  }

  function close() {
    stopScan();
    setOpen(false);
  }

  async function check(nextTarget: string, name = '', candidates?: string[]) {
    cancelCheck();
    if (!available) return;
    const ctl = new AbortController();
    request.current = ctl;
    setChecking(true);
    try {
      const result = await probeTarget(nextTarget, name, false, source, csrfToken, ctl.signal);
      if (ctl.signal.aborted) return;
      if (!result.successes) throw new Error(probeReason(result.failure));
      const selected = name || result.names[0];
      let averageMs = result.average_ms;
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
        if (verified.average_ms > 0) averageMs = verified.average_ms;
      }
      setNames(candidates ?? result.names);
      setVerifiedMs(averageMs > 0 ? averageMs : null);
      apply.current(nextTarget, selected);
      toast({
        id: 'reality-target-check',
        type: 'success',
        title: '握手目标检测通过',
        description:
          averageMs > 0 ? `SNI ${selected}，平均延迟 ${averageMs} ms` : `SNI ${selected}`,
      });
    } catch (e) {
      if (!ctl.signal.aborted) {
        toast({
          id: 'reality-target-check',
          type: 'error',
          title: e instanceof Error ? e.message : '检测失败，请重试',
        });
      }
    } finally {
      if (!ctl.signal.aborted) setChecking(false);
    }
  }

  function verifyCurrentTarget() {
    const normalized = normalizeRealityTarget(target);
    if (!normalized) return;
    if (normalized !== target) {
      setNames([]);
      setVerifiedMs(null);
      onChange(normalized, '');
    }
    void check(normalized);
  }

  async function startScan() {
    if (!available || !options || running) return;
    const ctl = new AbortController();
    scan.current = ctl;
    setResults({});
    setTestingDomains([]);
    setRunning(true);
    let index = 0;
    const worker = async () => {
      while (!ctl.signal.aborted && index < options.catalog.length) {
        const { domain } = options.catalog[index++];
        setTestingDomains((old) => (old.includes(domain) ? old : [...old, domain]));
        try {
          const result = await probeTarget(
            `${domain}:443`,
            '',
            true,
            source,
            csrfToken,
            ctl.signal,
          );
          if (!ctl.signal.aborted) {
            setResults((old) => ({ ...old, [domain]: result }));
          }
        } finally {
          if (!ctl.signal.aborted) {
            setTestingDomains((old) => old.filter((item) => item !== domain));
          }
        }
      }
    };
    try {
      await Promise.all(Array.from({ length: Number(concurrency) }, worker));
    } catch (e) {
      if (!ctl.signal.aborted) {
        report(e instanceof Error ? e.message : '请求失败，请重新测速');
        ctl.abort();
      }
    } finally {
      if (scan.current === ctl) {
        setRunning(false);
        setTestingDomains([]);
      }
    }
  }

  const catalog = options?.catalog ?? [];
  const testedEntries = Object.entries(results);
  const testedCount = testedEntries.length;
  const passingEntries = testedEntries.filter(([, r]) => r.successes > 0);
  const bestDomain = useMemo(() => {
    if (testedCount < 3 || passingEntries.length === 0) return '';
    return passingEntries.reduce((best, item) => {
      const [, br] = best;
      const [, ir] = item;
      if (ir.successes !== br.successes) return ir.successes > br.successes ? item : best;
      return ir.average_ms < br.average_ms ? item : best;
    })[0];
  }, [testedCount, passingEntries]);

  const fastestMs = useMemo(() => {
    if (passingEntries.length === 0) return null;
    return Math.min(...passingEntries.map(([, r]) => r.average_ms));
  }, [passingEntries]);

  const visibleRows = useMemo(() => {
    const search = query.trim().toLocaleLowerCase();
    const filtered = catalog.filter((item) => {
      if (group !== 'all' && catalogGroupOf(item.category) !== group) return false;
      if (
        search &&
        !item.domain.toLocaleLowerCase().includes(search) &&
        !item.category.toLocaleLowerCase().includes(search)
      ) {
        return false;
      }
      if (onlyAvailable) {
        const result = results[item.domain];
        if (!result || result.successes === 0) return false;
      }
      return true;
    });
    return sortCatalogRows(filtered, results, sortMode);
  }, [catalog, group, query, onlyAvailable, results, sortMode]);

  const candidates = Array.from(new Set([serverName, ...names].filter(Boolean)));
  const currentHost = target.replace(/:\d+$/, '').replace(/^\[|\]$/g, '');
  const progressPercent = catalog.length > 0 ? Math.round((testedCount / catalog.length) * 100) : 0;

  let statusTone: 'neutral' | 'success' | 'warning' = 'neutral';
  let statusText = nodeId ? '沿用协议配置' : '已填写';
  if (nodeId && options && !available) {
    statusTone = 'warning';
    statusText = '节点不可用';
  } else if (checking) {
    statusTone = 'neutral';
    statusText = '检测中';
  } else if (!serverName) {
    statusTone = 'warning';
    statusText = '待检测';
  } else if (verifiedMs !== null) {
    statusTone = 'success';
    statusText = `已验证 ${verifiedMs} ms`;
  } else if (nodeId && overridden) {
    statusTone = 'neutral';
    statusText = '已覆盖';
  }

  let sniMetaText = '来自协议配置';
  if (nodeId && options && !available && !serverName) {
    sniMetaText = '暂不可检测';
  } else if (checking) {
    sniMetaText = '正在校验 TLS 1.3 证书';
  } else if (!serverName) {
    sniMetaText = '需先检测握手目标';
  } else if (candidates.length >= 2) {
    sniMetaText = `共 ${candidates.length} 个可选域名`;
  } else if (verifiedMs !== null) {
    sniMetaText = '已通过 TLS 1.3 与 H2 校验';
  } else if (!nodeId) {
    sniMetaText = '来自目标 TLS 证书';
  }

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) setOpen(true);
        else close();
      }}
    >
      <div className="min-w-0 space-y-3.5">
        {/* Section Header */}
        <div className="flex flex-wrap items-center justify-between gap-2">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-(length:--text-sm) font-medium text-foreground">
              REALITY 伪装目标
            </span>
            <Badge size="sm" tone={statusTone} className="tabular-nums">
              {statusText}
            </Badge>
          </div>
          <div className="flex items-center gap-1.5">
            {onReset && overridden && (
              <Button type="button" variant="ghost" size="sm" onClick={onReset}>
                恢复默认
              </Button>
            )}
            <DialogTrigger asChild>
              <Button type="button" variant="secondary" size="sm">
                <Sparkles size={14} strokeWidth={1.75} aria-hidden="true" />
                优选域名
              </Button>
            </DialogTrigger>
          </div>
        </div>

        {/* Handshake Target Input + Verify Action */}
        <div className="min-w-0">
          <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
            <label
              htmlFor={targetInputId}
              className="text-(length:--text-sm) font-medium text-text-muted"
            >
              握手目标
            </label>
            <span className="text-(length:--text-xs) text-text-secondary">
              由{locationLabel}检测
            </span>
          </div>
          <div className="flex items-start gap-2">
            <div className="min-w-0 flex-1">
              <Input
                id={targetInputId}
                label="握手目标"
                hideLabel
                name="target"
                value={target}
                error={targetError}
                placeholder="例如 www.python.org:443 或 [2001:db8::1]:443"
                maxLength={260}
                className="font-mono"
                onKeyDown={(event) => {
                  if (
                    event.key === 'Enter' &&
                    !serverName &&
                    available &&
                    target.trim() &&
                    !checking
                  ) {
                    event.preventDefault();
                    verifyCurrentTarget();
                  }
                }}
                onChange={(event) => {
                  cancelCheck();
                  setNames([]);
                  setVerifiedMs(null);
                  onChange(event.target.value, '');
                }}
              />
            </div>
            <Button
              type="button"
              variant="secondary"
              className="shrink-0"
              disabled={!available || !target.trim()}
              loading={checking}
              onClick={verifyCurrentTarget}
            >
              检测目标
            </Button>
          </div>
          <p className="mt-2 text-(length:--text-xs) text-text-secondary">
            {!serverName && target.trim()
              ? '目标已变更，点击“检测目标”将自动补全默认端口 :443 并提取有效 SNI。'
              : '支持 域名:端口 或 [IPv6]:端口，未填端口时检测将自动补全 :443。'}
          </p>
        </div>

        {/* Adaptive SNI Display / Selector */}
        <div className="min-w-0">
          <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
            <span className="text-(length:--text-sm) font-medium text-text-muted">
              证书域名（SNI）
            </span>
            <span className="text-(length:--text-xs) text-text-secondary tabular-nums">
              {sniMetaText}
            </span>
          </div>

          {checking ? (
            <div
              role="status"
              className="flex min-h-(--control-height-md) items-center gap-2 rounded-(--radius-control) border border-border bg-surface-raised px-3 text-(length:--text-xs) text-text-secondary"
            >
              <span>正在向目标发起 TLS 1.3 握手并读取证书域名…</span>
            </div>
          ) : !serverName ? (
            <div
              className={`flex min-h-(--control-height-md) flex-wrap items-center justify-between gap-2 rounded-(--radius-control) border bg-background px-3 py-2 text-(length:--text-xs) ${
                serverNameError ? 'border-danger' : 'border-dashed border-border'
              }`}
            >
              <span className="text-text-secondary">等待检测握手目标后自动提取有效 SNI</span>
              <span className="shrink-0 font-medium text-(--status-warning-text)">待检测</span>
            </div>
          ) : candidates.length >= 2 ? (
            <Select
              name="server_name"
              label="证书域名（SNI）"
              hideLabel
              value={serverName}
              disabled={!available || checking}
              options={candidates.map((value) => ({ value, label: value }))}
              onValueChange={(name) => void check(target, name, names)}
            />
          ) : (
            <div className="flex min-h-(--control-height-md) items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-raised px-3">
              <div className="flex min-w-0 items-center gap-2">
                {verifiedMs !== null && (
                  <Check
                    size={15}
                    strokeWidth={2}
                    className="shrink-0 text-(--status-positive-text)"
                    aria-hidden="true"
                  />
                )}
                <span className="truncate font-mono text-(length:--text-sm) text-foreground">
                  {serverName}
                </span>
              </div>
              <span className="shrink-0 text-(length:--text-xs) text-text-secondary">
                {verifiedMs !== null
                  ? '证书唯一域名'
                  : nodeId && !overridden
                    ? '沿用协议配置'
                    : '已配置'}
              </span>
            </div>
          )}

          {serverNameError && (
            <p role="alert" className="mt-1.5 text-(length:--text-xs) text-danger">
              {serverNameError}
            </p>
          )}
          {(optionsFailed || (nodeId && options && !available)) && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-(--radius-control) border border-border bg-background px-3 py-2 text-(length:--text-xs)">
              <span className="text-(--status-warning-text)">
                {optionsFailed
                  ? '检测选项读取失败，请重新读取。'
                  : '节点离线、未授权或 Agent 版本过低，暂无法执行目标检测。'}
              </span>
              <Button type="button" variant="ghost" size="sm" onClick={loadOptions}>
                重新读取
              </Button>
            </div>
          )}
        </div>
      </div>

      {/* Nested Domain Optimizer Dialog */}
      <DialogContent
        title="REALITY 域名优选"
        description={`检测位置 ${locationLabel}，校验 TLS 1.3、HTTP/2 与握手延迟`}
        className="[--dialog-width:780px]"
        footer={
          <div className="flex w-full flex-wrap items-center justify-between gap-3">
            <span className="text-(length:--text-xs) text-text-secondary">
              已通过测速的域名可直接选用，未测域名选用后将自动验证。
            </span>
            <Button type="button" variant="secondary" onClick={close}>
              关闭
            </Button>
          </div>
        }
      >
        <div className="min-w-0 space-y-3.5">
          {/* Toolbar Row 1: Search + Concurrency + Primary CTA */}
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <div className="min-w-[180px] flex-1">
              <SearchField
                label="搜索候选域名"
                hideLabel
                placeholder="搜索域名或分类"
                value={query}
                onValueChange={setQuery}
              />
            </div>
            <div className="flex flex-wrap items-center gap-2.5">
              <div className="flex items-center gap-2">
                <span className="text-(length:--text-xs) text-text-secondary">并发</span>
                <SegmentedControl
                  label="测速并发数"
                  value={concurrency}
                  className={running ? 'pointer-events-none opacity-60' : undefined}
                  options={['1', '2', '3', '4'].map((value) => ({ value, label: value }))}
                  onValueChange={(value) => {
                    if (!running) setConcurrency(value);
                  }}
                />
              </div>
              <Button
                type="button"
                variant={running ? 'secondary' : 'primary'}
                disabled={!running && (!available || catalog.length === 0)}
                onClick={running ? stopScan : () => void startScan()}
              >
                {running ? '停止测速' : testedCount > 0 ? '重新测速' : '开始测速'}
              </Button>
            </div>
          </div>

          {/* Toolbar Row 2: Category Filters + Only Available + Sort */}
          <div className="flex flex-wrap items-center justify-between gap-2.5">
            <SegmentedControl
              label="域名分类筛选"
              value={group}
              options={catalogGroups}
              onValueChange={(next) => setGroup(next as CatalogGroup)}
            />
            <div className="flex flex-wrap items-center gap-3">
              <Checkbox
                label="仅看可用"
                checked={onlyAvailable}
                onCheckedChange={(checked) => setOnlyAvailable(checked === true)}
              />
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() =>
                  setSortMode((mode) => (mode === 'recommend' ? 'default' : 'recommend'))
                }
              >
                <ArrowUpDown size={14} strokeWidth={1.75} aria-hidden="true" />
                {sortMode === 'recommend' ? '排序：推荐优先' : '排序：默认顺序'}
              </Button>
            </div>
          </div>

          {/* Live Progress Strip */}
          {(running || testedCount > 0) && catalog.length > 0 && (
            <div className="space-y-1.5 border-t border-border-subtle pt-3">
              <div
                role="status"
                aria-live="polite"
                className="flex flex-wrap items-center justify-between gap-2 text-(length:--text-xs) tabular-nums"
              >
                <div className="flex flex-wrap items-center gap-3">
                  <span className="font-medium text-foreground">
                    已测 {testedCount} / {catalog.length}
                  </span>
                  <span className="text-(--status-positive-text)">
                    可用 {passingEntries.length}
                  </span>
                  {fastestMs !== null && (
                    <span className="text-text-secondary">最快 {fastestMs} ms</span>
                  )}
                </div>
                <span className="text-text-secondary">
                  {running
                    ? `并发 ${concurrency} 测速中`
                    : testedCount === catalog.length
                      ? '测速完成'
                      : '已停止'}
                </span>
              </div>
              <div className="h-1.5 w-full overflow-hidden rounded-full bg-surface-muted">
                <div
                  className="h-full rounded-full bg-accent transition-[width] duration-250 ease-out motion-reduce:transition-none"
                  style={{ width: `${progressPercent}%` }}
                />
              </div>
            </div>
          )}

          {/* Error / Unavailable State inside Picker */}
          {(optionsFailed || (options && !available)) && (
            <div className="flex flex-wrap items-center justify-between gap-2 rounded-(--radius-control) border border-border bg-background px-3.5 py-2.5 text-(length:--text-xs)">
              <span className="text-(--status-warning-text)">
                {optionsFailed
                  ? '未能读取候选域名与检测选项。'
                  : '当前检测节点离线、未授权或 Agent 需升级，暂无法开始测速。'}
              </span>
              <Button type="button" variant="ghost" size="sm" onClick={loadOptions}>
                重新读取检测选项
              </Button>
            </div>
          )}

          {/* Domain Table / List */}
          {catalog.length === 0 && !optionsFailed ? (
            <p
              role="status"
              className="py-8 text-center text-(length:--text-sm) text-text-secondary"
            >
              {options ? '暂无候选域名' : '正在读取候选域名…'}
            </p>
          ) : visibleRows.length === 0 ? (
            <p
              role="status"
              className="py-8 text-center text-(length:--text-sm) text-text-secondary"
            >
              没有符合筛选条件的候选域名
            </p>
          ) : (
            <div className="overflow-hidden rounded-(--radius-control) border border-border">
              <div className="hidden grid-cols-[minmax(0,1fr)_11rem_6.75rem] items-center gap-3 border-b border-border-subtle bg-background px-3.5 py-2 text-(length:--text-xs) text-text-secondary sm:grid">
                <span>候选域名与分类</span>
                <span className="text-right">握手结果与延迟</span>
                <span className="text-right">操作</span>
              </div>
              <ul
                className="max-h-[46dvh] divide-y divide-border-subtle overflow-y-auto"
                aria-label="候选域名"
              >
                {visibleRows.map(({ domain, category }) => {
                  const r = results[domain];
                  const isTesting = testingDomains.includes(domain);
                  const isBest = bestDomain === domain;
                  const isCurrent = currentHost === domain;
                  const failed = Boolean(r && r.successes === 0);
                  const passed = Boolean(r && r.successes > 0);
                  return (
                    <li
                      key={domain}
                      className="flex flex-wrap items-center justify-between gap-3 px-3.5 py-2.5 sm:grid sm:grid-cols-[minmax(0,1fr)_11rem_6.75rem]"
                    >
                      <div className="min-w-0 flex-1">
                        <div className="flex flex-wrap items-center gap-1.5">
                          <span className="wrap-anywhere font-mono text-(length:--text-sm) text-foreground">
                            {domain}
                          </span>
                          {isBest && (
                            <Badge size="sm" tone="success">
                              最低延迟
                            </Badge>
                          )}
                          {isCurrent && (
                            <Badge size="sm" tone="neutral">
                              当前使用
                            </Badge>
                          )}
                        </div>
                        <p className="text-(length:--text-xs) text-text-secondary">{category}</p>
                      </div>

                      <div className="text-right text-(length:--text-xs) tabular-nums">
                        {isTesting ? (
                          <span className="text-text-secondary">检测中…</span>
                        ) : r ? (
                          r.successes > 0 ? (
                            <div>
                              <div className="flex items-center justify-end gap-2">
                                <span
                                  className={
                                    r.successes === 3
                                      ? 'text-(--status-positive-text)'
                                      : 'text-(--status-warning-text)'
                                  }
                                >
                                  {r.successes}/3 通过
                                </span>
                                <span className="font-medium text-foreground">
                                  {r.average_ms} ms
                                </span>
                              </div>
                              {r.failure ? (
                                <p className="text-(--status-warning-text)">
                                  {probeReason(r.failure)}
                                </p>
                              ) : r.names.length > 1 ? (
                                <p className="text-text-secondary">
                                  证书含 {r.names.length} 个 SNI
                                </p>
                              ) : null}
                            </div>
                          ) : (
                            <div>
                              <p className="text-(--status-negative-text)">0/3 未通过</p>
                              {r.failure && (
                                <p className="text-text-secondary">{probeReason(r.failure)}</p>
                              )}
                            </div>
                          )
                        ) : (
                          <span className="text-text-secondary">未测试</span>
                        )}
                      </div>

                      <div className="flex justify-end">
                        <Button
                          size="sm"
                          type="button"
                          variant={passed ? 'secondary' : 'ghost'}
                          disabled={failed || (!passed && !available)}
                          aria-label={
                            failed
                              ? `${domain} 不可用`
                              : passed
                                ? `选用目标 ${domain}`
                                : `选用并检测目标 ${domain}`
                          }
                          onClick={() => {
                            const nextTarget = `${domain}:443`;
                            close();
                            if (r && r.successes > 0) {
                              cancelCheck();
                              const nextName = r.names[0] ?? domain;
                              setNames(r.names);
                              setVerifiedMs(r.average_ms > 0 ? r.average_ms : null);
                              onChange(nextTarget, nextName);
                              toast({
                                id: 'reality-target-check',
                                type: 'success',
                                title: `已选用 ${domain}`,
                                description:
                                  r.average_ms > 0
                                    ? `平均延迟 ${r.average_ms} ms，无需重复检测。`
                                    : undefined,
                              });
                              return;
                            }
                            setNames([]);
                            setVerifiedMs(null);
                            onChange(nextTarget, '');
                            void check(nextTarget);
                          }}
                        >
                          {failed ? '不可用' : passed ? '选用' : '选用并检测'}
                        </Button>
                      </div>
                    </li>
                  );
                })}
              </ul>
            </div>
          )}
        </div>
      </DialogContent>
    </Dialog>
  );
}

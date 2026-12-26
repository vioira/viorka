import { Check, ChevronDown, ExternalLink, RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useState } from 'react';
import { Link } from 'react-router';
import { ApiError } from '@/api/client';
import type { EngineRecord } from '@/api/engines';
import {
  getProtocolPreset,
  isPlainProxy,
  isQuicProtocol,
  listProtocolPresets,
  type ProtocolPreset,
  protocolLabel,
  transportLabel,
} from '@/api/protocol-presets';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { Tooltip } from '@/components/arc/tooltip/tooltip';
import { observeListEnd } from '@/components/scroll-list-end';
import { PickerSearch } from '@/components/scroll-picker';
import { appendScrollPage, optionId } from '@/hooks/use-scroll-list';

export type InboundCapabilities = Pick<
  EngineRecord,
  | 'shared_users_capable'
  | 'singbox_users_capable'
  | 'singbox_metering'
  | 'hysteria2_capable'
  | 'hysteria2_options_capable'
  | 'hopping_capable'
  | 'tuic_capable'
  | 'ss_inbound_capable'
  | 'certificate_capable'
  | 'socks5_capable'
  | 'http_capable'
>;
export function presetIssue(
  preset: ProtocolPreset,
  engine: string,
  capabilities?: InboundCapabilities,
) {
  const issue = preset.reference_issues?.[engine];
  if (issue === '') {
    const p = preset.config.protocol;
    if (p === 'shadowsocks' && !capabilities?.ss_inbound_capable)
      return '节点未声明 Shadowsocks 入站能力，请检查 Agent 版本';
    if (isPlainProxy(p) && !capabilities?.[`${p}_capable`])
      return `节点未声明 ${protocolLabel(p)} 入站能力，请检查 Agent 版本`;
    if (
      (p === 'hysteria2' && !capabilities?.hysteria2_capable) ||
      (p === 'tuic' && !capabilities?.tuic_capable)
    )
      return '节点未声明此 UDP 入站能力，请检查 Agent 版本';
    if (isQuicProtocol(p) && !capabilities?.certificate_capable)
      return '节点不支持面板证书，请更新 Agent 并检查证书存储权限';
  }
  return preset.reference_issues?.[engine] ?? '尚未确认当前引擎兼容性，请刷新协议配置';
}

function securityLabel(security: string) {
  if (security === 'reality') return 'REALITY';
  if (security === 'tls') return 'TLS';
  return security;
}

const batchSize = 50;

type PresetOptions = {
  items: ProtocolPreset[];
  total: number;
  nextPage: number | null;
  reference?: ProtocolPreset;
};

export async function loadPresetOptions(
  previous: PresetOptions | null,
  value: string,
  signal: AbortSignal,
): Promise<PresetOptions> {
  if (previous && !previous.nextPage) return previous;
  const index = previous?.nextPage ?? 1;
  const page = await listProtocolPresets(index, signal, batchSize);
  // 只在新一批内分组，避免把新选项插到当前滚动位置上方。
  const groups = new Map<string, ProtocolPreset[]>();
  for (const preset of page.items) {
    const protocol = preset.config.protocol;
    const group = groups.get(protocol);
    if (group) group.push(preset);
    else groups.set(protocol, [preset]);
  }
  const batch = appendScrollPage(
    previous,
    { ...page, items: Array.from(groups.values()).flat() },
    batchSize,
    optionId,
  );
  let reference = previous?.reference;
  if (!previous && batch.nextPage && value && !batch.items.some((item) => item.id === value)) {
    try {
      reference = await getProtocolPreset(value, signal);
    } catch (error) {
      if (!(error instanceof ApiError && error.status === 404)) throw error;
    }
  }
  return { ...batch, reference };
}

export function filterPresetGroups(items: ProtocolPreset[], search: string) {
  const groups: { protocol: string; presets: ProtocolPreset[] }[] = [];
  for (const preset of items) {
    const config = preset.config;
    const protocol = protocolLabel(config.protocol);
    if (
      search &&
      ![config.name, protocol, transportLabel(config), config.method, config.security, config.port]
        .join(' ')
        .toLowerCase()
        .includes(search)
    )
      continue;
    const last = groups.at(-1);
    if (last?.protocol === protocol) last.presets.push(preset);
    else groups.push({ protocol, presets: [preset] });
  }
  return groups;
}

export default function PresetPicker({
  engine,
  capabilities,
  value,
  onSelect,
  onResolve,
  selectionIssue,
}: {
  engine: string;
  capabilities: InboundCapabilities;
  value: string;
  onSelect: (preset: ProtocolPreset) => void;
  onResolve: (preset: ProtocolPreset | null) => void;
  selectionIssue?: (preset: ProtocolPreset) => string;
}) {
  const { toast, dismiss } = useToastStack();
  const [options, setOptions] = useState<PresetOptions | null>(null);
  const [request, setRequest] = useState({ previous: options, value });
  const items = options?.items ?? null;
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const search = query.trim().toLowerCase();
  const [loadState, setLoadState] = useState<'loading' | 'ready' | 'failed'>('loading');
  const loading = loadState === 'loading';
  const failed = loadState === 'failed';

  useEffect(() => {
    const controller = new AbortController();
    setLoadState('loading');
    loadPresetOptions(request.previous, request.value, controller.signal)
      .then((result) => {
        if (controller.signal.aborted) return;
        setOptions(result);
        setLoadState('ready');
      })
      .catch((error) => {
        if (controller.signal.aborted) return;
        setLoadState('failed');
        toast({
          id: 'preset-picker',
          type: 'error',
          title: '未能读取协议配置',
          description: error instanceof Error ? error.message : '请刷新协议配置后重试。',
          action: { label: '重新加载', onClick: () => setRequest({ ...request }) },
        });
      });
    return () => {
      controller.abort();
      dismiss('preset-picker');
    };
  }, [request, toast, dismiss]);

  // 接口不支持搜索。筛选后列表不足一屏时，末尾仍可见，会继续读取直到填满或读完。
  const observeEnd = useCallback(
    (end: HTMLDivElement | null) => {
      if (end) return observeListEnd(end, () => setRequest({ previous: options, value }));
    },
    [options, value],
  );
  const selected =
    items?.find((preset) => preset.id === value) ??
    (options?.reference?.id === value ? options.reference : null);
  useEffect(() => {
    onResolve(selected);
  }, [selected, onResolve]);
  const issue = (preset: ProtocolPreset) =>
    presetIssue(preset, engine, capabilities) || selectionIssue?.(preset) || '';
  const status = selected
    ? issue(selected)
    : !value || (items === null && failed)
      ? ''
      : items === null
        ? '正在查找引用的配置，请稍后或刷新。'
        : '引用的配置已不可用，请重新选择。';
  const summary = selected
    ? [
        protocolLabel(selected.config.protocol),
        transportLabel(selected.config),
        selected.config.method || securityLabel(selected.config.security),
        `默认端口 ${selected.config.port}`,
      ]
        .filter(Boolean)
        .join(' / ')
    : '';
  const groups = filterPresetGroups(items ?? [], search);
  const triggerLabel =
    selected?.config.name ??
    (items === null
      ? loading
        ? '正在读取协议配置…'
        : '协议配置尚未读取'
      : items.length
        ? '请选择协议配置'
        : '尚无协议配置');
  return (
    <section className="min-w-0" aria-label="选择协议配置" aria-busy={loading}>
      <div className="mb-2 flex flex-wrap items-baseline justify-between gap-x-3 gap-y-1">
        <span aria-hidden="true" className="text-(length:--text-sm) font-medium text-text-muted">
          协议配置
        </span>
        {summary && (
          <span className="min-w-0 wrap-anywhere text-(length:--text-xs) text-text-secondary tabular-nums">
            {summary}
          </span>
        )}
      </div>
      <div className="flex items-start gap-2">
        <div className="min-w-0 flex-1">
          <Popover
            open={open}
            onOpenChange={(visible) => {
              setOpen(visible);
              setQuery('');
            }}
          >
            <PopoverTrigger asChild>
              <button
                type="button"
                className="group flex min-h-(--control-height-md) w-full min-w-0 cursor-pointer items-center justify-between gap-3 rounded-(--radius-control) border border-border bg-(--button-secondary-background) px-3 text-left text-(length:--text-sm) text-foreground transition-colors duration-(--duration-fast) hover:border-border-strong hover:bg-(--button-secondary-hover) active:bg-surface-muted disabled:cursor-not-allowed disabled:opacity-50 disabled:hover:border-border disabled:hover:bg-(--button-secondary-background) data-[state=open]:border-border-strong data-[state=open]:bg-surface-muted"
                disabled={!items?.length}
                aria-label={`协议配置，${triggerLabel}`}
              >
                <span
                  className={
                    selected
                      ? 'min-w-0 flex-1 truncate font-medium'
                      : 'min-w-0 flex-1 truncate text-text-muted'
                  }
                >
                  {triggerLabel}
                </span>
                <ChevronDown
                  size={16}
                  strokeWidth={1.75}
                  aria-hidden="true"
                  className="shrink-0 text-text-muted transition-transform duration-(--duration-fast) ease-(--ease-standard) group-data-[state=open]:rotate-180 motion-reduce:transition-none"
                />
              </button>
            </PopoverTrigger>
            <PopoverContent
              align="start"
              aria-label="选择协议配置"
              className="flex max-h-(--radix-popover-content-available-height) w-(--radix-popover-trigger-width)! min-w-[min(18rem,calc(100vw-20px))]! max-w-[calc(100vw-20px)]! flex-col overflow-hidden p-0!"
            >
              <div className="border-b border-border-subtle p-2.5">
                <PickerSearch
                  label="搜索协议配置"
                  placeholder="搜索名称、协议或端口"
                  value={query}
                  onValueChange={setQuery}
                />
              </div>
              <div
                key={search}
                role="region"
                aria-label="协议配置列表"
                tabIndex={options?.nextPage ? 0 : undefined}
                aria-busy={loading}
                className="min-h-0 max-h-80 space-y-2.5 overflow-y-auto overscroll-contain p-2"
              >
                {groups.map(({ protocol, presets }) => (
                  <fieldset key={presets[0].id} className="min-w-0 space-y-1">
                    <legend className="px-2.5 pt-1 pb-0.5 text-(length:--text-xs) font-medium text-text-secondary">
                      {protocol}
                    </legend>
                    {presets.map((preset) => {
                      const reason = issue(preset);
                      const isSelected = value === preset.id;
                      const meta = [
                        transportLabel(preset.config),
                        preset.config.method || securityLabel(preset.config.security),
                      ]
                        .filter(Boolean)
                        .join(' / ');
                      return (
                        <button
                          key={preset.id}
                          type="button"
                          disabled={Boolean(reason)}
                          aria-pressed={isSelected}
                          onClick={() => {
                            onSelect(preset);
                            setOpen(false);
                            setQuery('');
                          }}
                          className={`flex w-full min-w-0 items-center justify-between gap-3 rounded-(--radius-control) border px-3 py-2 text-left transition-colors duration-(--duration-instant) ${
                            isSelected
                              ? 'border-(--table-row-selected-border) bg-(--table-row-selected)'
                              : 'border-transparent bg-transparent'
                          } ${
                            reason
                              ? 'cursor-not-allowed opacity-55'
                              : isSelected
                                ? 'cursor-pointer'
                                : 'cursor-pointer hover:bg-(--navigation-hover)'
                          }`}
                        >
                          <span className="min-w-0 flex-1 space-y-0.5">
                            <span
                              className="block truncate text-(length:--text-sm) font-medium text-foreground"
                              title={preset.config.name}
                            >
                              {preset.config.name}
                            </span>
                            <span className="block wrap-anywhere text-(length:--text-xs) text-text-secondary">
                              {reason || meta}
                            </span>
                          </span>
                          <span className="flex shrink-0 items-center gap-2.5">
                            {!reason && (
                              <span className="font-mono text-(length:--text-xs) text-text-secondary tabular-nums">
                                :{preset.config.port}
                              </span>
                            )}
                            <span className="flex size-4 shrink-0 items-center justify-center text-accent">
                              {isSelected && <Check size={15} strokeWidth={2} aria-hidden="true" />}
                            </span>
                          </span>
                        </button>
                      );
                    })}
                  </fieldset>
                ))}
                {open && options?.nextPage && loadState === 'ready' && (
                  <div ref={observeEnd} aria-hidden="true" />
                )}
                {failed && options?.nextPage && (
                  <Button
                    type="button"
                    variant="ghost"
                    className="w-full"
                    onClick={() => setRequest({ ...request })}
                  >
                    重新加载
                  </Button>
                )}
                {(loading || (!groups.length && !failed)) && (
                  <p
                    role="status"
                    className="px-3 py-2 text-center text-(length:--text-sm) text-text-secondary"
                  >
                    {loading || options?.nextPage ? '正在加载协议配置…' : '没有匹配的协议配置。'}
                  </p>
                )}
              </div>
            </PopoverContent>
          </Popover>
        </div>
        <Tooltip content="刷新配置">
          <Button
            type="button"
            variant="ghost"
            className="shrink-0"
            aria-label="刷新配置"
            loading={loading}
            onClick={() => {
              if (loading) return;
              setRequest({ previous: null, value });
            }}
          >
            <RefreshCw size={16} aria-hidden="true" />
          </Button>
        </Tooltip>
      </div>
      {items?.length === 0 && (
        <Link
          to="/proxy/protocol-presets/new"
          target="_blank"
          rel="noreferrer"
          className="mt-2 inline-flex items-center gap-2 py-1 text-(length:--text-sm) font-medium text-foreground underline-offset-4 hover:underline"
        >
          新建协议配置
          <ExternalLink size={16} strokeWidth={1.75} aria-hidden="true" />
          <span className="sr-only">（在新标签页打开）</span>
        </Link>
      )}
      {status && (
        <p className="mt-2 min-w-0 text-(length:--text-xs) text-text-secondary" role="status">
          {status}
        </p>
      )}
    </section>
  );
}

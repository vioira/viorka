import { Check, ChevronDown, ExternalLink, RefreshCw } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Link } from 'react-router';
import type { EngineRecord } from '@/api/engines';
import {
  isPlainProxy,
  listProtocolPresets,
  type ProtocolPreset,
  protocolLabel,
  transportLabel,
} from '@/api/protocol-presets';
import { Button } from '@/components/arc/button/button';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { Tooltip } from '@/components/arc/tooltip/tooltip';

export type InboundCapabilities = Pick<
  EngineRecord,
  | 'shared_users_capable'
  | 'singbox_users_capable'
  | 'singbox_metering'
  | 'hysteria2_capable'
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
      return '节点未声明此 UDP 入站能力，请检查 Agent 版本及本地证书目录';
  }
  return preset.reference_issues?.[engine] ?? '尚未确认当前引擎兼容性，请刷新协议配置';
}

function securityLabel(security: string) {
  if (security === 'reality') return 'REALITY';
  if (security === 'tls') return 'TLS';
  return security;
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
  const { toast } = useToastStack();
  const [items, setItems] = useState<ProtocolPreset[] | null>(null);
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const search = query.trim().toLowerCase();
  const [next, setNext] = useState('');
  const [loading, setLoading] = useState(true);
  const abort = useRef<AbortController | null>(null);
  const autoPages = useRef(new Set<string>());
  const load = useCallback(
    async (after = '') => {
      abort.current?.abort();
      const controller = new AbortController();
      abort.current = controller;
      setLoading(true);
      try {
        const result = await listProtocolPresets(after, controller.signal);
        if (controller.signal.aborted) return;
        setItems((previous) => (after ? [...(previous ?? []), ...result.items] : result.items));
        setNext(result.next_cursor);
      } catch (error) {
        if (!controller.signal.aborted)
          toast({
            id: 'preset-picker',
            type: 'error',
            title: '未能读取协议配置',
            description: error instanceof Error ? error.message : '请刷新协议配置后重试。',
          });
      } finally {
        if (!controller.signal.aborted) setLoading(false);
      }
    },
    [toast],
  );
  useEffect(() => {
    void load();
    return () => abort.current?.abort();
  }, [load]);
  const selected = items?.find((preset) => preset.id === value) ?? null;
  useEffect(() => {
    onResolve(selected);
  }, [selected, onResolve]);
  // Both a saved reference and a text match may be on a later page.
  useEffect(() => {
    if (
      ((value && !selected) || (open && search)) &&
      items &&
      next &&
      !loading &&
      !autoPages.current.has(next)
    ) {
      autoPages.current.add(next);
      void load(next);
    }
  }, [value, items, selected, open, search, next, loading, load]);
  const issue = (preset: ProtocolPreset) =>
    presetIssue(preset, engine, capabilities) || selectionIssue?.(preset) || '';
  const status = selected
    ? issue(selected)
    : value
      ? items === null || next || loading
        ? '正在查找引用的配置，请稍后或刷新。'
        : '引用的配置已不可用，请重新选择。'
      : '';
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
  const groups = new Map<string, ProtocolPreset[]>();
  for (const preset of items ?? []) {
    const config = preset.config;
    const protocol = protocolLabel(config.protocol);
    const searchable = [
      config.name,
      protocol,
      transportLabel(config),
      config.method,
      config.security,
      config.port,
    ]
      .join(' ')
      .toLowerCase();
    if (!searchable.includes(search)) continue;
    const group = groups.get(protocol);
    if (group) group.push(preset);
    else groups.set(protocol, [preset]);
  }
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
              className="w-(--radix-popover-trigger-width)! min-w-[min(18rem,calc(100vw-20px))]! max-w-[calc(100vw-20px)]! overflow-hidden p-0!"
            >
              <div className="border-b border-border-subtle p-2.5">
                <SearchField
                  label="搜索协议配置"
                  hideLabel
                  placeholder="搜索名称、协议或端口"
                  value={query}
                  onValueChange={setQuery}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') event.preventDefault();
                  }}
                />
              </div>
              <div className="max-h-[min(20rem,var(--radix-popover-content-available-height))] space-y-2.5 overflow-y-auto overscroll-contain p-2">
                {Array.from(groups, ([protocol, presets]) => (
                  <fieldset key={protocol} className="min-w-0 space-y-1">
                    <legend className="px-2.5 pt-1 pb-0.5 text-(length:--text-xs) font-medium text-text-muted">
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
                              <span className="font-mono text-(length:--text-xs) text-text-muted tabular-nums">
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
                {groups.size === 0 && (
                  <p
                    role="status"
                    className="px-3 py-6 text-center text-(length:--text-sm) text-text-secondary"
                  >
                    {loading
                      ? '正在搜索配置…'
                      : next
                        ? '已读取的配置中没有匹配项。'
                        : '没有匹配的协议配置。'}
                  </p>
                )}
                {next && (
                  <div className="border-t border-border-subtle pt-1.5">
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="w-full"
                      loading={loading}
                      onClick={() => load(next)}
                    >
                      加载更多配置
                    </Button>
                  </div>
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
              autoPages.current.clear();
              return load();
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

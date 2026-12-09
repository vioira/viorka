import { Search } from 'lucide-react';
import { useCallback, useEffect, useId, useRef, useState } from 'react';
import { useNavigate } from 'react-router';
import type { Session } from '@/api/auth';
import { type SearchItem, searchEntities } from '@/api/entity-search';
import { Dialog, DialogContent, DialogTrigger } from '@/components/arc/dialog/dialog';
import { SearchField } from '@/components/arc/search-field/search-field';
import { ToolbarIconButton } from '@/components/arc/toolbar-icon-button/toolbar-icon-button';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { navigationGroups } from './PanelNavigation';

type Role = Session['user']['role'];
type Command = {
  label: string;
  path: string;
  detail: string;
  adminOnly?: boolean;
  manageOnly?: boolean;
};
const secondary: Command[] = [
  { label: '代理服务', path: '/proxy/services', detail: '代理' },
  { label: '中转线路', path: '/proxy/relays', detail: '代理' },
  { label: '协议配置', path: '/proxy/protocol-presets', detail: '代理' },
  { label: '证书管理', path: '/proxy/certificates', detail: '代理' },
  { label: '出口配置', path: '/proxy/outbounds', detail: '代理' },
  { label: '分发规则', path: '/subscriptions/rules', detail: '订阅' },
  { label: '配置模板', path: '/subscriptions/templates', detail: '订阅' },
  { label: '恢复核对', path: '/subscriptions/recovery', detail: '订阅', manageOnly: true },
  { label: '任务中心', path: '/operations/tasks', detail: '运维' },
  { label: '审计日志', path: '/operations/audit-logs', detail: '运维', adminOnly: true },
  { label: '管理通行密钥', path: '/settings?tab=security', detail: '快捷操作' },
  { label: '查看登录会话', path: '/settings?tab=sessions', detail: '快捷操作' },
  { label: '创建中转线路', path: '/proxy/relays?create=1', detail: '快捷操作', manageOnly: true },
  {
    label: '新建配置模板',
    path: '/subscriptions/templates/new',
    detail: '快捷操作',
    adminOnly: true,
  },
];
const pages: Command[] = [
  ...navigationGroups.flatMap((group) =>
    group.items.map((item) => ({ ...item, detail: group.label })),
  ),
  ...secondary,
];
function entityCommand(item: SearchItem): Command {
  const id = encodeURIComponent(item.id);
  const destination = {
    node: ['节点', `/nodes/${id}`],
    member: ['成员', `/subscriptions/members/${id}`],
    service: ['服务', `/proxy/services?service=${id}`],
    relay: ['中转', `/proxy/relays?route=${id}`],
  }[item.kind];
  return {
    label: item.name,
    path: destination[1],
    detail: [destination[0], item.detail].filter(Boolean).join(' / '),
  };
}

export default function CommandPalette({ role }: { role: Role }) {
  const [open, setOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const [remote, setRemote] = useState<{ term: string; items: Command[]; failed?: boolean } | null>(
    null,
  );
  const [, report] = useToastFeedback('error', 'console-search');
  const opener = useRef<HTMLButtonElement>(null);
  const field = useRef<HTMLInputElement>(null);
  const destination = useRef<string | null>(null);
  const list = useId();
  const navigate = useNavigate();
  const term = query.trim();
  const changeOpen = useCallback((value: boolean) => {
    setOpen(value);
    if (!value) {
      setQuery('');
      setActive(0);
      setRemote(null);
    }
  }, []);
  useEffect(() => {
    const shortcut = (event: KeyboardEvent) => {
      if (
        event.key.toLowerCase() !== 'k' ||
        !(event.metaKey || event.ctrlKey) ||
        event.shiftKey ||
        event.altKey ||
        event.isComposing ||
        event.repeat
      )
        return;
      if (!open && document.querySelector('[role="dialog"][data-state="open"]')) return;
      event.preventDefault();
      changeOpen(!open);
    };
    document.addEventListener('keydown', shortcut);
    return () => document.removeEventListener('keydown', shortcut);
  }, [open, changeOpen]);
  useEffect(() => {
    if (!open || !term) return;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      void searchEntities(term, controller.signal)
        .then((r) => {
          if (!controller.signal.aborted) setRemote({ term, items: r.items.map(entityCommand) });
        })
        .catch(() => {
          if (!controller.signal.aborted) {
            setRemote({ term, items: [], failed: true });
            report('实体搜索失败，请重新搜索。');
          }
        });
    }, 180);
    return () => {
      controller.abort();
      clearTimeout(timer);
    };
  }, [open, term, report]);
  const prompt =
    role === 'admin'
      ? '搜索页面、操作、节点、服务、中转或成员'
      : '搜索页面、操作、节点、服务或中转';
  const needle = term.toLocaleLowerCase();
  const matches = pages.filter(
    (item) =>
      (!item.adminOnly || role === 'admin') &&
      (!item.manageOnly || role !== 'viewer') &&
      [item.label, item.detail, item.path].some((value) =>
        value.toLocaleLowerCase().includes(needle),
      ),
  );
  if (term && remote?.term === term) matches.push(...remote.items);
  const selected = Math.min(active, Math.max(0, matches.length - 1));
  const optionId = `${list}-${selected}`;
  useEffect(() => {
    if (open) document.getElementById(optionId)?.scrollIntoView({ block: 'nearest' });
  }, [open, optionId]);
  function go(command: Command) {
    destination.current = command.path;
    changeOpen(false);
  }
  return (
    <Dialog open={open} onOpenChange={changeOpen}>
      <DialogTrigger asChild>
        <ToolbarIconButton
          ref={opener}
          aria-label="搜索控制台"
          title="搜索控制台 (Ctrl / ⌘ + K)"
          aria-keyshortcuts="Control+k Meta+k"
          aria-haspopup="dialog"
        >
          <Search size={17} aria-hidden="true" />
        </ToolbarIconButton>
      </DialogTrigger>
      <DialogContent
        title="搜索控制台"
        className="[--dialog-width:38rem]"
        onOpenAutoFocus={(event) => {
          event.preventDefault();
          field.current?.focus();
        }}
        onCloseAutoFocus={(event) => {
          event.preventDefault();
          const path = destination.current;
          destination.current = null;
          if (path) {
            void Promise.resolve(navigate(path)).then(() =>
              document.getElementById('panel-content')?.focus({ preventScroll: true }),
            );
          } else opener.current?.focus({ preventScroll: true });
        }}
      >
        <SearchField
          ref={field}
          label={prompt}
          hideLabel
          placeholder={prompt}
          maxLength={64}
          value={query}
          onValueChange={(v) => {
            setQuery(v);
            setActive(0);
          }}
          role="combobox"
          aria-autocomplete="list"
          aria-expanded
          aria-controls={list}
          aria-activedescendant={matches.length ? optionId : undefined}
          onKeyDown={(event) => {
            if (event.nativeEvent.isComposing) return;
            if (event.key === 'Enter' && matches[selected]) {
              event.preventDefault();
              go(matches[selected]);
              return;
            }
            if (!matches.length) return;
            if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
              event.preventDefault();
              setActive(
                (selected + (event.key === 'ArrowDown' ? 1 : -1) + matches.length) % matches.length,
              );
            }
          }}
        />
        <div
          role="listbox"
          id={list}
          aria-label="搜索结果"
          className="mt-3 max-h-[50svh] overflow-y-auto"
        >
          {matches.map((item, i) => (
            <button
              type="button"
              role="option"
              key={item.path}
              id={`${list}-${i}`}
              aria-selected={i === selected}
              tabIndex={-1}
              className="flex w-full items-center justify-between gap-3 rounded-(--radius-control) px-3 py-2 text-left hover:bg-surface-muted aria-selected:bg-(--nav-selected) aria-selected:text-(--nav-selected-text)"
              onClick={() => go(item)}
            >
              <span className="min-w-0 truncate">{item.label}</span>
              <span className="max-w-1/2 truncate text-(length:--text-xs) text-text-secondary">
                {item.detail}
              </span>
            </button>
          ))}
        </div>
        {term && remote?.term !== term ? (
          <p role="status" className="mt-3 text-text-secondary">
            正在搜索实体…
          </p>
        ) : !matches.length && !remote?.failed ? (
          <p role="status" className="mt-3 text-text-secondary">
            没有匹配结果
          </p>
        ) : null}
      </DialogContent>
    </Dialog>
  );
}

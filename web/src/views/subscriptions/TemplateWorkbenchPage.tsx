import { diffLines } from 'diff';
import {
  ArrowDown,
  ArrowUp,
  Eye,
  GitCompareArrows,
  History,
  Info,
  Plus,
  RefreshCw,
  X,
} from 'lucide-react';
import { useId, useMemo, useRef, useState } from 'react';
import { Navigate, useParams, useSearchParams } from 'react-router';
import {
  previewSubscriptionTemplate,
  type SubscriptionReplacement,
  type SubscriptionTemplate,
  type SubscriptionTemplateEdit,
  saveSubscriptionTemplate,
} from '@/api/subscriptions';
import { Badge } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { CopyButton } from '@/components/arc/copy-button/copy-button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Input } from '@/components/arc/input/input';
import {
  Popover,
  PopoverClose,
  PopoverContent,
  PopoverTrigger,
} from '@/components/arc/popover/popover';
import { Textarea } from '@/components/arc/textarea/textarea';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import InitialSkeleton from '@/components/initial-skeleton';
import ProxyWorkbench from '@/components/proxy/ProxyWorkbench';
import { useDocumentTitle } from '@/hooks/use-document-title';
import { useReturnToList } from '@/hooks/use-list-return';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';
import { CodeEditorField } from './components/CodeEditorField';
import TemplateHistoryDrawer from './components/TemplateHistoryDrawer';
import TemplateReviewDialog, { templateParams } from './components/TemplateReviewDialog';
import { useSubscriptionsContext } from './context';

type EditableReplacement = SubscriptionReplacement & { key: string };
type PipelineStage = 'config' | 'replace' | 'script';

const templateVariables = [
  { token: '{{proxies}}', desc: '节点配置；sing-box 为逗号分隔的出口对象' },
  { token: '{{proxy_names}}', desc: '节点名称列表，不含直连' },
  { token: '{{proxy_choices}}', desc: '节点名称与直连选项' },
  { token: '{{default_proxy}}', desc: '首个可用节点名称' },
  {
    token: '{{proxy_names|country=JP|relay=false}}',
    desc: '按国家代码、地区、分组、协议或中转标记筛选节点名称。多个条件均须匹配。',
  },
  { token: '{{port}}', desc: 'Mihomo 本机端口' },
];

export default function TemplateWorkbenchPage() {
  const { templateId } = useParams();
  const [searchParams] = useSearchParams();
  const returnToList = useReturnToList('/subscriptions/templates');
  const { session, isAdmin, templates, templatesLoading, reloadTemplates, reloadRules } =
    useSubscriptionsContext();

  if (!isAdmin) return <Navigate to="/subscriptions/templates" replace />;

  const existing = Boolean(templateId);
  const fromId = searchParams.get('from');
  const source = templates
    ? existing
      ? templates.find((item) => item.id === templateId)
      : (templates.find((item) => item.id === fromId) ??
        templates.find((item) => item.builtin) ??
        templates[0])
    : undefined;

  if (!templates) {
    return (
      <section className="min-w-0 space-y-5">
        <div className="flex flex-wrap items-center justify-between gap-3">
          <Button variant="secondary" size="sm" onClick={() => void returnToList()}>
            返回配置模板
          </Button>
          {!templatesLoading && (
            <Button variant="secondary" size="sm" onClick={() => void reloadTemplates()}>
              <RefreshCw size={14} strokeWidth={1.75} aria-hidden="true" />
              重新读取
            </Button>
          )}
        </div>
        {templatesLoading ? (
          <InitialSkeleton label="正在读取配置模板" lines={6} />
        ) : (
          <div className="rounded-(--radius-panel) border-[1px] border-border bg-surface p-8 text-center text-(length:--text-sm) text-text-secondary">
            未能读取配置模板，请重新读取或返回列表。
          </div>
        )}
      </section>
    );
  }

  if (!source) {
    return (
      <section className="min-w-0 space-y-5">
        <Button variant="secondary" size="sm" onClick={() => void returnToList()}>
          返回配置模板
        </Button>
        <div className="rounded-(--radius-panel) border-[1px] border-border bg-surface p-8 text-center text-(length:--text-sm) text-text-secondary">
          未找到指定的配置模板。
        </div>
      </section>
    );
  }

  return (
    <TemplateWorkbenchForm
      key={`${existing ? 'edit' : 'new'}:${source.id}:${source.version}`}
      source={source}
      existing={existing}
      session={session}
      onClose={() => void returnToList()}
      onSaved={() => {
        void reloadTemplates();
        void reloadRules();
        void returnToList();
      }}
      onRestored={() => {
        void reloadTemplates();
        void reloadRules();
      }}
    />
  );
}

function TemplateWorkbenchForm({
  source,
  existing,
  session,
  onClose,
  onSaved,
  onRestored,
}: {
  source: SubscriptionTemplate;
  existing: boolean;
  session: import('@/api/auth').Session;
  onClose: () => void;
  onSaved: () => void;
  onRestored: () => void;
}) {
  const form = useId();
  const { toast } = useToastStack();

  useDocumentTitle([existing ? `编辑 ${source.name}` : '新建配置模板', '配置模板']);

  const initialName = existing ? source.name : `${source.name} 副本`;
  const [name, setName] = useState(initialName);
  const [stage, setStage] = useState<PipelineStage>('config');
  const [body, setBody] = useState(source.body);
  const bodyEditor = useRef<HTMLTextAreaElement>(null);
  const mobile = useMobileViewport();
  const [nodeName, setNodeName] = useState(source.node_name ?? '');
  const [script, setScript] = useState(source.script);
  const [replacements, setReplacements] = useState<EditableReplacement[]>(() =>
    source.replacements.map((item, index) => ({ ...item, key: `initial-${index}` })),
  );
  const [showVariables, setShowVariables] = useState(false);
  const [userAgent, setUserAgent] = useState('');
  const [query, setQuery] = useState('');
  const [preview, setPreview] = useState<string | null>(null);
  const [previewSource, setPreviewSource] = useState('');
  const [previewing, setPreviewing] = useState(false);
  const [busy, setBusy] = useState(false);
  const [confirming, setConfirming] = useState(false);
  const [historyOpen, setHistoryOpen] = useState(false);
  const [diffOpen, setDiffOpen] = useState(false);
  const [nameAttempted, setNameAttempted] = useState(false);
  const nameInputRef = useRef<HTMLInputElement>(null);

  const format = source.format;
  const shareLinks = format === 'shadowrocket' || format === 'generic';
  const nodeList = shareLinks || format === 'surge' || format === 'quantumult-x';

  function buildEdit(confirm = false): SubscriptionTemplateEdit {
    return {
      name: name.trim(),
      format,
      body,
      script,
      node_name: nodeName,
      replacements: replacements.map(({ key: _, ...item }) => item),
      version: existing ? source.version : 0,
      expected_references: existing ? source.references : 0,
      confirm,
    };
  }

  function updateReplacement(key: string, change: Partial<SubscriptionReplacement>) {
    setReplacements((old) => old.map((item) => (item.key === key ? { ...item, ...change } : item)));
  }

  function moveReplacement(index: number, direction: number) {
    setReplacements((old) => {
      const next = [...old];
      [next[index], next[index + direction]] = [next[index + direction], next[index]];
      return next;
    });
  }

  async function save(confirm = false) {
    if (busy) return;
    if (!name.trim()) {
      setNameAttempted(true);
      nameInputRef.current?.focus();
      return;
    }
    if (existing && source.references > 0 && !confirm) {
      setConfirming(true);
      return;
    }
    setBusy(true);
    try {
      await saveSubscriptionTemplate(existing ? source.id : null, buildEdit(confirm), session);
      setConfirming(false);
      toast({ type: 'success', title: '配置模板已保存' });
      onSaved();
    } catch (error) {
      toast({
        id: 'subscription-template-save',
        type: 'error',
        title: '未能保存配置模板',
        description: error instanceof Error ? error.message : '请检查配置内容后重试。',
      });
    } finally {
      setBusy(false);
    }
  }

  async function renderPreview() {
    if (busy || previewing) return;
    setPreviewing(true);
    try {
      const params = templateParams(query);
      const result = await previewSubscriptionTemplate(buildEdit(), userAgent, params, session);
      setPreview(result.body);
      setPreviewSource(JSON.stringify([body, nodeName, script, replacements, userAgent, query]));
      toast({ type: 'success', title: '配置预览已生成' });
    } catch (error) {
      toast({
        id: 'subscription-template-preview',
        type: 'error',
        title: '未能生成配置预览',
        description: error instanceof Error ? error.message : '请检查配置、替换条件和脚本。',
      });
    } finally {
      setPreviewing(false);
    }
  }

  function insertVariable(token: string) {
    const editor = bodyEditor.current;
    if (!editor) return;
    const { selectionStart, selectionEnd } = editor;
    if (editor.value.length - (selectionEnd - selectionStart) + token.length > editor.maxLength) {
      toast({
        id: 'template-body-limit',
        type: 'error',
        title: '模板正文已达长度上限',
        description: '请先缩短正文再插入变量。',
      });
      return;
    }
    editor.setRangeText(token, selectionStart, selectionEnd, 'end');
    setBody(editor.value);
    editor.focus();
  }

  const variableButtons = (
    <div className="@container flex w-full min-w-0 flex-wrap gap-1.5">
      {templateVariables.map((item) => {
        const button = (
          <Button
            key={item.token}
            type="button"
            size="sm"
            variant="secondary"
            className="font-mono"
            disabled={busy}
            onClick={() => insertVariable(item.token)}
          >
            <span className="max-w-[calc(100cqi-2rem)] wrap-anywhere whitespace-normal py-1">
              {item.token}
            </span>
          </Button>
        );
        return mobile ? (
          <PopoverClose key={item.token} asChild>
            {button}
          </PopoverClose>
        ) : (
          button
        );
      })}
    </div>
  );

  const dirty =
    name !== initialName ||
    body !== source.body ||
    nodeName !== (source.node_name ?? '') ||
    script !== source.script ||
    JSON.stringify(replacements.map(({ key: _, ...item }) => item)) !==
      JSON.stringify(source.replacements);

  const previewStale =
    preview !== null &&
    previewSource !== JSON.stringify([body, nodeName, script, replacements, userAgent, query]);

  const sourceDiffs = useMemo(() => {
    if (!diffOpen) return [];
    const sections: { key: string; title: string; before: string; after: string }[] = [
      { key: 'name', title: '模板名称', before: initialName, after: name },
      { key: 'node_name', title: '节点命名模板', before: source.node_name ?? '', after: nodeName },
      { key: 'body', title: '配置正文', before: source.body, after: body },
      {
        key: 'replacements',
        title: '正则替换规则',
        before: JSON.stringify(source.replacements, null, 2),
        after: JSON.stringify(
          replacements.map(({ key: _, ...item }) => item),
          null,
          2,
        ),
      },
      { key: 'script', title: 'JavaScript 脚本', before: source.script, after: script },
    ];
    return sections
      .filter((section) => section.before !== section.after)
      .map((section) => ({
        ...section,
        changes: diffLines(section.before, section.after, { maxEditLength: 512 }),
      }));
  }, [diffOpen, initialName, name, source, nodeName, body, replacements, script]);

  return (
    <>
      <ProxyWorkbench
        parentPath="/subscriptions/templates"
        parentLabel="配置模板"
        breadcrumbLabel={existing ? source.name : '新建配置模板'}
        title={existing ? source.name : '创建配置模板'}
        subtitle={
          existing
            ? `${source.references} 条应用规则引用，格式创建后固定`
            : `基于 ${source.name} 复制，格式固定为 ${format}`
        }
        backLabel="配置模板"
        meta={
          <>
            <Badge tone="neutral" size="sm" className="font-mono">
              {format}
            </Badge>
            {existing && (
              <Badge tone="neutral" size="sm" className="tabular-nums">
                v{source.version}
              </Badge>
            )}
          </>
        }
        actions={
          <div className="flex flex-wrap items-center gap-2 max-sm:w-full max-sm:[&>button]:flex-1">
            {existing && (
              <Button
                type="button"
                variant="secondary"
                disabled={busy}
                onClick={() => setHistoryOpen(true)}
              >
                <History size={15} strokeWidth={1.75} aria-hidden="true" />
                版本历史
              </Button>
            )}
            <Button
              type="button"
              variant="secondary"
              disabled={!dirty || busy}
              onClick={() => setDiffOpen(true)}
            >
              <GitCompareArrows size={15} strokeWidth={1.75} aria-hidden="true" />
              源码差异
            </Button>
          </div>
        }
        form={form}
        saveLabel="保存模板"
        busy={busy}
        dirty={dirty}
        onClose={onClose}
      >
        <div className="grid min-w-0 items-start gap-6 xl:grid-cols-12">
          {/* Left Pane: 3-Stage Processing Pipeline Editor */}
          <form
            id={form}
            className="min-w-0 rounded-(--radius-panel) border-[1px] border-border bg-surface p-3 sm:p-5 xl:col-span-7"
            onSubmit={(event) => {
              event.preventDefault();
              void save(false);
            }}
          >
            <fieldset disabled={busy} className="min-w-0 space-y-5">
              <Input
                ref={nameInputRef}
                label="模板名称"
                value={name}
                required
                error={nameAttempted && !name.trim() ? '请填写模板名称。' : undefined}
                maxLength={128}
                onChange={(event) => {
                  setName(event.target.value);
                  if (event.target.value.trim()) setNameAttempted(false);
                }}
              />

              {/* Visual 3-Stage Pipeline Switcher */}
              <div
                role="tablist"
                aria-label="模板处理阶段"
                className="grid grid-cols-3 gap-1 rounded-(--radius-control) border-[1px] border-border-subtle bg-surface-muted p-1 sm:gap-2"
              >
                {(
                  [
                    { id: 'config', title: '1. 配置正文', short: '正文', detail: '节点变量注入' },
                    {
                      id: 'replace',
                      title: `2. 正则替换 (${replacements.length})`,
                      short: `替换 (${replacements.length})`,
                      detail: 'Go RE2 条件替换',
                    },
                    {
                      id: 'script',
                      title: '3. JavaScript',
                      short: '脚本',
                      detail: script.trim() ? '已配置脚本' : '可选后处理',
                    },
                  ] as const
                ).map((step) => {
                  const active = stage === step.id;
                  return (
                    <button
                      key={step.id}
                      type="button"
                      role="tab"
                      aria-selected={active}
                      className={`min-h-11 min-w-0 cursor-pointer rounded-(--radius-control) border-[1px] px-1 py-2 transition-colors sm:px-3 sm:text-left ${
                        active
                          ? 'border-border bg-surface text-foreground'
                          : 'border-transparent bg-transparent text-text-secondary hover:text-foreground'
                      }`}
                      onClick={() => setStage(step.id)}
                    >
                      <span
                        className="sm:hidden text-(length:--text-sm) font-medium"
                        aria-hidden="true"
                      >
                        {step.short}
                      </span>
                      <div className="text-(length:--text-xs) font-medium max-sm:sr-only">
                        {step.title}
                      </div>
                      <div className="mt-0.5 hidden sm:block truncate text-(length:--text-xs) text-text-secondary">
                        {step.detail}
                      </div>
                    </button>
                  );
                })}
              </div>

              {stage === 'config' && (
                <div className="space-y-4">
                  {!mobile && (
                    <div className="space-y-2">
                      <span className="text-(length:--text-xs) text-text-secondary">
                        在光标处插入变量
                      </span>
                      {variableButtons}
                    </div>
                  )}
                  <Input
                    label="节点命名模板"
                    value={nodeName}
                    maxLength={256}
                    onChange={(e) => setNodeName(e.target.value)}
                    placeholder="{country} {name} ({route})"
                    description="可用字段为 {name}、{country}、{region}、{group}、{protocol}、{route}。留空沿用原名。"
                  />
                  <CodeEditorField
                    ref={bodyEditor}
                    action={
                      mobile && (
                        <Popover>
                          <PopoverTrigger asChild>
                            <Button type="button" variant="secondary" size="sm" disabled={busy}>
                              插入变量
                            </Button>
                          </PopoverTrigger>
                          <PopoverContent
                            align="end"
                            aria-label="在光标处插入变量"
                            className="w-[min(22rem,calc(100vw-2rem))]"
                            onCloseAutoFocus={(event) => {
                              if (document.activeElement === bodyEditor.current)
                                event.preventDefault();
                            }}
                          >
                            {variableButtons}
                          </PopoverContent>
                        </Popover>
                      )
                    }
                    label={`${format} 配置正文`}
                    rows={22}
                    value={body}
                    maxLength={131072}
                    describedBy={`${form}-body-hint`}
                    disabled={busy}
                    onValueChange={setBody}
                  />
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <p
                      id={`${form}-body-hint`}
                      className="text-(length:--text-xs) text-text-secondary"
                    >
                      {shareLinks
                        ? '每行填写一个节点链接。分发时会将整份列表编码为 Base64。'
                        : nodeList
                          ? '每行填写一个节点，使用 {{proxies}} 插入订阅所选节点。'
                          : '编辑 DNS、代理组与分流规则，节点由变量填入。'}
                    </p>
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      aria-expanded={showVariables}
                      aria-controls={`${form}-variables`}
                      onClick={() => setShowVariables((prev) => !prev)}
                    >
                      <Info size={15} strokeWidth={1.75} aria-hidden="true" />
                      {showVariables ? '收起变量说明' : '查看变量说明'}
                    </Button>
                  </div>
                  {showVariables && (
                    <dl
                      id={`${form}-variables`}
                      className="grid grid-cols-1 gap-2 border-t-[1px] border-border-subtle pt-4 text-(length:--text-xs) sm:grid-cols-[auto_1fr]"
                    >
                      {templateVariables.map((item) => (
                        <div key={item.token} className="contents">
                          <dt className="font-mono text-foreground wrap-anywhere">{item.token}</dt>
                          <dd className="text-text-secondary">{item.desc}</dd>
                        </div>
                      ))}
                      <dd className="text-text-secondary sm:col-span-2">
                        {format === 'loon'
                          ? 'Loon 使用逗号分隔节点名称。'
                          : '名称列表使用 JSON 数组，单个名称使用带引号的字符串。'}
                      </dd>
                    </dl>
                  )}
                </div>
              )}

              {stage === 'replace' && (
                <div className="space-y-4">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <p className="text-(length:--text-xs) text-text-secondary">
                      从上到下替换配置全文，再执行 JavaScript。捕获组写作 ${'{1}'}。
                    </p>
                    <Button
                      type="button"
                      size="sm"
                      variant="secondary"
                      disabled={replacements.length >= 32}
                      onClick={() =>
                        setReplacements((old) => [
                          ...old,
                          {
                            key: crypto.randomUUID(),
                            pattern: '',
                            replacement: '',
                            parameter: '',
                            value: '',
                          },
                        ])
                      }
                    >
                      <Plus size={14} strokeWidth={1.75} aria-hidden="true" />
                      添加替换规则
                    </Button>
                  </div>
                  {replacements.length === 0 && (
                    <p className="rounded-(--radius-control) border-[1px] border-border-subtle py-10 text-center text-(length:--text-sm) text-text-secondary">
                      尚未添加正则替换规则
                    </p>
                  )}
                  {replacements.map((item, index) => (
                    <section
                      key={item.key}
                      aria-label={`替换 ${index + 1}`}
                      className="space-y-3 rounded-(--radius-control) border-[1px] border-border-subtle p-4"
                    >
                      <div className="flex items-center justify-between gap-2">
                        <h3 className="text-(length:--text-xs) font-medium">替换 {index + 1}</h3>
                        <div className="flex items-center gap-1">
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            aria-label={`上移替换 ${index + 1}`}
                            disabled={index === 0}
                            onClick={() => moveReplacement(index, -1)}
                          >
                            <ArrowUp size={15} strokeWidth={1.75} aria-hidden="true" />
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            aria-label={`下移替换 ${index + 1}`}
                            disabled={index === replacements.length - 1}
                            onClick={() => moveReplacement(index, 1)}
                          >
                            <ArrowDown size={15} strokeWidth={1.75} aria-hidden="true" />
                          </Button>
                          <Button
                            type="button"
                            variant="ghost"
                            size="sm"
                            aria-label={`移除替换 ${index + 1}`}
                            onClick={() =>
                              setReplacements((old) =>
                                old.filter((entry) => entry.key !== item.key),
                              )
                            }
                          >
                            <X size={15} strokeWidth={1.75} aria-hidden="true" />
                          </Button>
                        </div>
                      </div>
                      <div className="grid gap-3 sm:grid-cols-2">
                        <Input
                          label="正则表达式 (RE2)"
                          value={item.pattern}
                          maxLength={1024}
                          onChange={(event) =>
                            updateReplacement(item.key, { pattern: event.target.value })
                          }
                        />
                        <Input
                          label="替换为"
                          value={item.replacement}
                          maxLength={4096}
                          onChange={(event) =>
                            updateReplacement(item.key, { replacement: event.target.value })
                          }
                        />
                        <Input
                          label="条件参数（留空始终执行）"
                          placeholder="support-x25519mlkem768"
                          value={item.parameter}
                          maxLength={64}
                          onChange={(event) =>
                            updateReplacement(item.key, { parameter: event.target.value })
                          }
                        />
                        <Input
                          label="参数等于"
                          placeholder="true"
                          value={item.value}
                          maxLength={256}
                          disabled={!item.parameter}
                          onChange={(event) =>
                            updateReplacement(item.key, { value: event.target.value })
                          }
                        />
                      </div>
                    </section>
                  ))}
                </div>
              )}

              {stage === 'script' && (
                <div className="space-y-3">
                  <CodeEditorField
                    label="配置处理脚本"
                    rows={22}
                    maxLength={16384}
                    value={script}
                    describedBy={`${form}-script-hint`}
                    disabled={busy}
                    onValueChange={setScript}
                    placeholder={
                      'if (context.params["support-x25519mlkem768"] === "true") {\n  config = config.replace(/(fp=|tls-profile=)chrome(?=,|$)/gm, "$1chrome147");\n}\nreturn config;'
                    }
                  />
                  <div
                    id={`${form}-script-hint`}
                    className="space-y-1 text-(length:--text-xs) text-text-secondary [overflow-wrap:anywhere]"
                  >
                    <p>
                      <span className="font-mono text-foreground">config</span>{' '}
                      为替换后的配置字符串，必须返回字符串；留空则跳过。
                    </p>
                    <p>
                      可读取 <span className="font-mono text-foreground">context.userAgent</span> 与{' '}
                      <span className="font-mono text-foreground">context.params</span>
                      。context.nodes 包含导出的名称、国家代码、地区、分组、协议与中转标记。执行上限
                      100 毫秒，不提供网络、文件或系统命令接口。
                    </p>
                  </div>
                </div>
              )}
            </fieldset>
          </form>

          {/* Right Pane: Live Preview Sandbox */}
          <aside
            aria-label="模板输出预览"
            className="min-w-0 space-y-4 rounded-(--radius-panel) border-[1px] border-border bg-surface p-5 xl:col-span-5"
          >
            <div className="flex flex-wrap items-center justify-between gap-3">
              <div>
                <h3 className="text-(length:--text-sm) font-medium">脱敏输出预览</h3>
                <p className="mt-0.5 text-(length:--text-xs) text-text-secondary">
                  使用示例节点运行当前草稿与语法校验。
                </p>
              </div>
              <Button
                type="button"
                variant="secondary"
                disabled={busy}
                loading={previewing}
                onClick={() => void renderPreview()}
              >
                <Eye size={15} strokeWidth={1.75} aria-hidden="true" />
                {previewStale ? '重新生成' : '生成预览'}
              </Button>
            </div>
            <div className="grid gap-3 sm:grid-cols-2">
              <Input
                label="模拟 User-Agent"
                value={userAgent}
                maxLength={1024}
                disabled={busy}
                onChange={(event) => setUserAgent(event.target.value)}
                placeholder="例如：Loon/3.3"
              />
              <Input
                label="模拟链接参数"
                value={query}
                maxLength={8192}
                disabled={busy}
                placeholder="client_version=1.14.5"
                onChange={(event) => setQuery(event.target.value)}
              />
            </div>
            <div className="space-y-2">
              <div className="flex flex-wrap items-center justify-between gap-2">
                {previewStale ? (
                  <Badge tone="warning" size="sm">
                    内容已修改，需重新生成
                  </Badge>
                ) : (
                  <span className="text-(length:--text-xs) text-text-secondary">
                    {preview !== null ? '已生成脱敏示例配置' : '点击右上角生成完整配置预览'}
                  </span>
                )}
                {preview && <CopyButton value={preview} label="复制预览" variant="plain" />}
              </div>
              <Textarea
                label="预览内容"
                rows={22}
                readOnly
                spellCheck={false}
                value={preview ?? ''}
                placeholder="生成后显示完整配置"
                className="font-mono text-(length:--text-xs)"
              />
            </div>
          </aside>
        </div>
      </ProxyWorkbench>

      {confirming && (
        <TemplateReviewDialog
          source={source}
          draft={buildEdit(true)}
          userAgent={userAgent}
          query={query}
          session={session}
          busy={busy}
          onClose={() => setConfirming(false)}
          onConfirm={() => void save(true)}
        />
      )}

      {existing && (
        <TemplateHistoryDrawer
          source={historyOpen ? source : null}
          session={session}
          onClose={() => setHistoryOpen(false)}
          onRestored={() => {
            setHistoryOpen(false);
            onRestored();
          }}
        />
      )}

      <Dialog open={diffOpen} onOpenChange={setDiffOpen}>
        <DialogContent
          title={existing ? `草稿与线上版本 (v${source.version}) 源码差异` : '草稿与原始模板差异'}
          description="实时对比当前未保存草稿与基线源码行级变更（− 基线移除，+ 草稿新增）。"
          className="[--dialog-width:min(56rem,94vw)]"
          footer={
            <Button variant="secondary" onClick={() => setDiffOpen(false)}>
              关闭
            </Button>
          }
        >
          {sourceDiffs.length === 0 ? (
            <p className="text-(length:--text-sm) text-text-secondary">
              当前草稿与线上基线源码完全一致，暂无改动。
            </p>
          ) : (
            <div className="max-h-[62vh] space-y-4 overflow-y-auto pr-1">
              {sourceDiffs.map((section) => (
                <section key={section.key} className="space-y-2">
                  <h3 className="text-(length:--text-xs) font-medium text-text-secondary">
                    {section.title}
                  </h3>
                  {section.changes ? (
                    <pre className="max-h-72 overflow-auto whitespace-pre-wrap break-all rounded-(--radius-control) border border-border-subtle bg-background font-mono text-(length:--text-xs)">
                      {section.changes.map((change, index) => {
                        const prefix = change.added ? '+' : change.removed ? '−' : ' ';
                        const lines = change.value.replace(/\n$/, '').split('\n');
                        return (
                          <span
                            // biome-ignore lint/suspicious/noArrayIndexKey: Read-only snapshot chunk.
                            key={index}
                            className={`block px-3 py-0.5 ${
                              change.added
                                ? 'bg-(--success-muted) text-foreground'
                                : change.removed
                                  ? 'bg-(--danger-muted) text-foreground'
                                  : 'text-text-secondary'
                            }`}
                          >
                            {lines.map((line) => `${prefix} ${line}`).join('\n')}
                          </span>
                        );
                      })}
                    </pre>
                  ) : (
                    <div className="grid min-w-0 gap-3 md:grid-cols-2">
                      <p className="text-(length:--text-xs) text-text-secondary md:col-span-2">
                        变更行较多，以下显示两个版本的完整源码。
                      </p>
                      {[
                        { name: '线上版本', text: section.before },
                        { name: '当前草稿', text: section.after },
                      ].map((side) => (
                        <div key={side.name} className="min-w-0 space-y-2">
                          <h4 className="text-sm font-medium">{side.name}</h4>
                          <pre className="max-h-72 overflow-auto rounded-(--radius-control) border border-border-subtle p-3 text-xs">
                            {side.text || '无内容'}
                          </pre>
                        </div>
                      ))}
                    </div>
                  )}
                </section>
              ))}
            </div>
          )}
        </DialogContent>
      </Dialog>
    </>
  );
}

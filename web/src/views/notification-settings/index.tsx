import { Activity, BellOff, FileText, Plus, Send } from 'lucide-react';
import { useCallback, useEffect, useRef, useState } from 'react';
import { Navigate, useOutletContext } from 'react-router';
import {
  type AlertChannel,
  type AlertConfig,
  type AlertRule,
  type AlertSettings,
  type AlertSilence,
  type AlertTemplate,
  getAlertSettings,
  saveAlertSettings,
  testAlertChannel,
} from '@/api/alerts';
import { ApiError } from '@/api/client';
import { useAlertSampling } from '@/components/alert-sampling';
import { Button } from '@/components/arc/button/button';
import { Dialog, DialogContent } from '@/components/arc/dialog/dialog';
import { Drawer, DrawerContent } from '@/components/arc/drawer/drawer';
import { Input } from '@/components/arc/input/input';
import { Tabs, TabsContent, TabsTrigger } from '@/components/arc/tabs/tabs';
import EmptyStates from '@/components/empty-states';
import InitialSkeleton from '@/components/initial-skeleton';
import { PageTabsList } from '@/components/page-tabs';
import { RefreshButton } from '@/components/refresh-button';
import { useServerEvent } from '@/hooks/realtime';
import { useQueryChoice } from '@/hooks/use-query-choice';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import type { PanelContext } from '@/layouts/PanelContext';
import ChannelEditor from './components/ChannelEditor';
import ChannelList from './components/ChannelList';
import NotificationOverview from './components/NotificationOverview';
import RuleEditor, { newRule } from './components/RuleEditor';
import RuleList from './components/RuleList';
import RuleStatus from './components/RuleStatus';
import { ruleCondition, ruleScope } from './components/rule-condition';
import SilenceEditor, { recurrenceLabels } from './components/SilenceEditor';
import TemplateEditor from './components/TemplateEditor';

type Area = 'rules' | 'channels' | 'templates' | 'silences';
type Editor =
  | { kind: 'silences'; value: AlertSilence }
  | { kind: 'rules'; value: AlertRule }
  | { kind: 'channels'; value: AlertChannel }
  | { kind: 'templates'; value: AlertTemplate };
const areas = {
  rules: '告警规则',
  silences: '维护静默',
  channels: '推送渠道',
  templates: '消息模板',
};
const objects = { silences: '静默窗口', rules: '规则', channels: '渠道', templates: '模板' };
const deliveryEvents = [
  'alert.delivery',
  'certificate.updated',
  'certificate.alerts.updated',
  'certificate.scan.completed',
] as const;
function replace<T extends { id: string }>(items: T[], value: T) {
  return items.some((x) => x.id === value.id)
    ? items.map((x) => (x.id === value.id ? value : x))
    : [...items, value];
}
export default function NotificationSettings() {
  const session = useOutletContext<PanelContext>();
  if (session.user.role !== 'admin') return <Navigate to="/settings" replace />;
  return <NotificationWorkspace token={session.csrf_token} />;
}
function NotificationWorkspace({ token }: { token: string }) {
  const [zoneOpen, setZoneOpen] = useState(false);
  const [templateId, selectTemplate] = useState('default');
  const [data, setData] = useState<AlertSettings | null>(null);
  const [area, choose] = useQueryChoice('tab', 'rules', [
    'rules',
    'channels',
    'templates',
    'silences',
  ]);
  const [edit, open] = useState<Editor | null>(null);
  const [status, inspect] = useState<AlertRule | null>(null);
  const [remove, confirm] = useState<{
    area: Area;
    id: string;
    name: string;
    count?: number;
  } | null>(null);
  const [zone, setZone] = useState('');
  const sampling = useAlertSampling(token);
  const [submitting, setPending] = useState(false);
  const pending = submitting || sampling.checking;
  const busy = useRef(false);
  const deliveryGeneration = useRef(0);
  const trigger = useRef<HTMLElement | null>(null);
  function rememberFocus() {
    trigger.current = document.activeElement instanceof HTMLElement ? document.activeElement : null;
  }
  function restoreFocus(event: Event) {
    if (trigger.current?.isConnected) {
      event.preventDefault();
      trigger.current.focus();
    }
  }

  const [loading, setLoading] = useState(false);
  const [, error] = useToastFeedback('error', 'notifications-config');
  const [, success] = useToastFeedback('success');
  const refresh = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
      try {
        const v = await getAlertSettings(signal);
        if (!signal?.aborted) {
          deliveryGeneration.current++;
          setData(v);
          setZone(v.config.timezone);
        }
      } catch (e) {
        if (!signal?.aborted) error((e as Error).message);
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [error],
  );
  useEffect(() => {
    const ctl = new AbortController();
    void refresh(ctl.signal);
    return () => ctl.abort();
  }, [refresh]);
  const [deliveryChange, setDeliveryChange] = useState(0);
  useServerEvent(
    (event) => {
      if (
        event.type === 'ready' ||
        (event.type === 'change' && deliveryEvents.some((kind) => kind === event.change.kind))
      ) {
        setDeliveryChange((n) => n + 1);
      }
    },
    deliveryEvents.map((kind) => ({ kind, all: true })),
  );
  useEffect(() => {
    if (!deliveryChange) return;
    const controller = new AbortController();
    const timer = setTimeout(() => {
      const generation = deliveryGeneration.current;
      void getAlertSettings(controller.signal)
        .then((next) => {
          if (!controller.signal.aborted && generation === deliveryGeneration.current)
            setData((old) =>
              old?.config.revision === next.config.revision
                ? { ...old, delivery: next.delivery, queues: next.queues }
                : old,
            );
        })
        .catch((e: Error) => {
          if (!controller.signal.aborted) error(e.message);
        });
    }, 200);
    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [deliveryChange, error]);
  async function save(
    c: AlertConfig,
    secrets?: Record<string, string>,
    review?: { id: string; count: number },
  ) {
    if (busy.current) return;
    busy.current = true;
    setPending(true);
    try {
      const next = await saveAlertSettings(
        token,
        c,
        secrets,
        review && { [review.id]: review.count },
      );
      deliveryGeneration.current++;
      setData(next);
      setZone(next.config.timezone);
      open(null);
      confirm(null);
      setZoneOpen(false);
      success('通知设置已保存。');
    } catch (e) {
      if (review && e instanceof ApiError && e.code === 'alert_queue_changed') {
        try {
          const next = await getAlertSettings();
          if (next.config.revision !== c.revision) {
            error('通知设置已变化，请刷新后重新编辑。');
            return;
          }
          deliveryGeneration.current++;
          setData(next);
          const count = next.queues[review.id]?.pending;
          if (remove?.area === 'channels') confirm({ ...remove, count });
          else if (count) return count;
        } catch (refreshError) {
          error((refreshError as Error).message);
          return;
        }
      }
      error((e as Error).message);
    } finally {
      busy.current = false;
      setPending(false);
    }
  }
  async function test(id: string) {
    if (busy.current) return;
    busy.current = true;
    setPending(true);
    try {
      await testAlertChannel(token, id);
      success('测试通知已加入投递队列。');
      await refresh();
    } catch (e) {
      error((e as Error).message);
    } finally {
      busy.current = false;
      setPending(false);
    }
  }
  const c = data?.config;
  const disabled = pending || loading || !c;
  const template =
    edit?.kind === 'templates'
      ? edit.value
      : (c?.templates.find((t) => t.id === templateId) ?? c?.templates[0]);
  function saveRule(r: AlertRule) {
    if (!c || disabled) return;
    const commit = () => void save({ ...c, rules: replace(c.rules, r) });
    const { metric, window_minutes, nodes, categories } = r;
    if (!r.enabled || metric === 'offline' || metric === 'monthly') return commit();
    sampling.check({ rule: { metric, window_minutes, nodes, categories } }, commit);
  }
  function create() {
    if (!c) return;
    rememberFocus();
    if (area === 'silences') {
      const start = new Date();
      start.setSeconds(0, 0);
      open({
        kind: 'silences',
        value: {
          id: crypto.randomUUID(),
          name: '',
          starts_at: start.toISOString(),
          ends_at: new Date(start.getTime() + 3600000).toISOString(),
          recurrence: 'once',
        },
      });
    }
    if (area === 'rules') open({ kind: area, value: newRule() });
    if (area === 'channels')
      open({
        kind: area,
        value: { id: crypto.randomUUID(), name: '', kind: 'telegram', target: '' },
      });
    if (area === 'templates') {
      const t = c.templates.find((x) => x.id === 'default');
      if (t) open({ kind: area, value: { ...t, id: crypto.randomUUID(), name: '' } });
    }
  }
  return (
    <div className="min-w-0 space-y-6">
      <NotificationOverview
        data={data}
        disabled={disabled}
        editZone={() => {
          rememberFocus();
          setZone(c?.timezone ?? '');
          setZoneOpen(true);
        }}
      />
      <Tabs
        value={area}
        onValueChange={(v) => {
          choose(v as Area);
          open(null);
        }}
      >
        <PageTabsList aria-label="通知与告警分类">
          {(Object.keys(areas) as Area[]).map((key) => {
            const Icon = {
              rules: Activity,
              channels: Send,
              templates: FileText,
              silences: BellOff,
            }[key];
            return (
              <TabsTrigger key={key} value={key} disabled={pending} aria-label={areas[key]}>
                <span className="flex items-center gap-2">
                  <Icon className="hidden sm:block" aria-hidden="true" size={16} />
                  {areas[key]}
                  {c && (
                    <span className="tabular-nums text-(length:--text-xs)">
                      {c[key]?.length ?? 0}
                    </span>
                  )}
                </span>
              </TabsTrigger>
            );
          })}
        </PageTabsList>
        <div className="flex flex-wrap items-center justify-end gap-2 border-b border-border py-2">
          <RefreshButton
            label="刷新设置"
            loading={loading && !!data}
            disabled={pending || loading}
            onClick={() => void refresh()}
          />
          <Button disabled={disabled} onClick={create}>
            <Plus size={16} aria-hidden="true" />
            添加{objects[area]}
          </Button>
        </div>
        {!data || !c ? (
          loading ? (
            <div className="v-card">
              <InitialSkeleton label="正在读取通知设置" lines={4} />
            </div>
          ) : (
            <div className="v-card">
              <EmptyStates
                headingLevel={2}
                compact
                variant="unknown"
                title="通知设置尚未读取"
                description="请检查连接后重新加载通知规则、渠道与维护静默配置。"
                action={
                  <Button variant="secondary" disabled={loading} onClick={() => void refresh()}>
                    重新加载
                  </Button>
                }
              />
            </div>
          )
        ) : (
          <>
            <TabsContent value="rules">
              <RuleList
                config={c}
                disabled={disabled}
                onToggle={saveRule}
                onStatus={(r) => {
                  rememberFocus();
                  inspect(r);
                }}
                onEdit={(value) => {
                  rememberFocus();
                  open({ kind: 'rules', value });
                }}
                onDelete={({ id, name }) => confirm({ area: 'rules', id, name })}
              />
            </TabsContent>
            <TabsContent value="silences">
              {(c.silences ?? []).length === 0 ? (
                <div className="v-card">
                  <EmptyStates
                    headingLevel={3}
                    compact
                    variant="empty"
                    title="暂无维护静默窗口"
                    description="维护期间可临时抑制告警发送，避免计划停机产生噪音。"
                  />
                </div>
              ) : (
                <div className="v-card divide-y divide-border-subtle py-1">
                  {(c.silences ?? []).map((s) => (
                    <div
                      key={s.id}
                      className="flex flex-wrap items-center justify-between gap-3 py-3"
                    >
                      <div className="min-w-0">
                        <p className="break-words font-medium text-foreground">{s.name}</p>
                        <p className="text-(length:--text-xs) text-text-secondary tabular-nums">
                          {recurrenceLabels[s.recurrence]}，{s.starts_at.replace('T', ' ')} 至{' '}
                          {s.ends_at.replace('T', ' ')}，
                          {c.rules.find((r) => r.id === s.rule_id)?.name ?? '全部告警'}
                        </p>
                      </div>
                      <div className="flex gap-2">
                        <Button
                          variant="secondary"
                          size="sm"
                          disabled={disabled}
                          onClick={() => {
                            rememberFocus();
                            open({ kind: 'silences', value: s });
                          }}
                        >
                          编辑窗口
                        </Button>
                        <Button
                          variant="ghost"
                          size="sm"
                          disabled={disabled}
                          onClick={() => confirm({ area: 'silences', id: s.id, name: s.name })}
                        >
                          删除窗口
                        </Button>
                      </div>
                    </div>
                  ))}
                </div>
              )}
            </TabsContent>
            <TabsContent value="channels">
              <ChannelList
                data={data}
                disabled={disabled}
                onTest={test}
                onEdit={(value) => {
                  rememberFocus();
                  open({ kind: 'channels', value });
                }}
                onDelete={({ id, name }) =>
                  confirm({ area: 'channels', id, name, count: data.queues[id]?.pending })
                }
              />
            </TabsContent>
            <TabsContent value="templates">
              <div className="grid items-start gap-6 lg:grid-cols-[minmax(12rem,1fr)_minmax(0,3fr)]">
                <div className="min-w-0 space-y-2">
                  <h2 className="font-medium text-foreground">模板列表</h2>
                  <div className="flex flex-wrap gap-2 lg:flex-col">
                    {c.templates.map((t) => (
                      <Button
                        key={t.id}
                        variant={template?.id === t.id ? 'secondary' : 'ghost'}
                        aria-pressed={template?.id === t.id}
                        disabled={disabled}
                        onClick={() => {
                          selectTemplate(t.id);
                          open(null);
                        }}
                      >
                        <span className="break-all">{t.name}</span>
                      </Button>
                    ))}
                  </div>
                </div>
                {template && (
                  <section className="min-w-0 space-y-4 rounded-(--radius-panel) border border-border bg-surface p-4 lg:p-6">
                    <div className="flex flex-wrap items-center justify-between gap-2">
                      <h2 className="min-w-0 break-all font-medium text-foreground text-lg">
                        {edit?.kind === 'templates' ? '新建模板' : template.name}
                      </h2>
                      {edit?.kind !== 'templates' && (
                        <div className="flex gap-2">
                          <Button
                            variant="secondary"
                            disabled={disabled}
                            onClick={() =>
                              open({
                                kind: 'templates',
                                value: {
                                  ...template,
                                  id: crypto.randomUUID(),
                                  name: `${template.name} 副本`,
                                },
                              })
                            }
                          >
                            复制模板
                          </Button>
                          {template.id !== 'default' && (
                            <Button
                              variant="ghost"
                              disabled={disabled || c.rules.some((r) => r.template === template.id)}
                              onClick={() =>
                                confirm({ area: 'templates', id: template.id, name: template.name })
                              }
                            >
                              删除模板
                            </Button>
                          )}
                        </div>
                      )}
                    </div>
                    <TemplateEditor
                      key={`${template.id}:${c.revision}`}
                      initial={template}
                      timezone={c.timezone}
                      token={token}
                      pending={disabled}
                      cancel={() => open(null)}
                      save={(v) => {
                        selectTemplate(v.id);
                        void save({ ...c, templates: replace(c.templates, v) });
                      }}
                    />
                  </section>
                )}
              </div>
            </TabsContent>
          </>
        )}
      </Tabs>
      <Drawer
        open={
          !!status ||
          edit?.kind === 'rules' ||
          edit?.kind === 'channels' ||
          edit?.kind === 'silences'
        }
        onOpenChange={(v) => {
          if (!v && !pending) {
            inspect(null);
            open(null);
          }
        }}
      >
        <DrawerContent
          onCloseAutoFocus={restoreFocus}
          className={status ? 'md:min-w-[44rem]' : undefined}
          titleDetail={status ? (status.enabled ? '已启用' : '已停用') : undefined}
          description={
            status ? `${ruleCondition(status, true)}，适用于${ruleScope(status)}` : undefined
          }
          title={
            status
              ? status.name
              : edit && c
                ? `${c[edit.kind]?.some((x) => x.id === edit.value.id) ? '编辑' : '添加'}${objects[edit.kind]}`
                : '规则详情'
          }
        >
          {status && <RuleStatus key={status.id} id={status.id} />}
          {edit?.kind === 'rules' && c && (
            <RuleEditor
              key={edit.value.id}
              initial={edit.value}
              config={c}
              pending={pending}
              cancel={() => open(null)}
              save={saveRule}
            />
          )}
          {edit?.kind === 'silences' && c && (
            <SilenceEditor
              key={edit.value.id}
              initial={edit.value}
              rules={c.rules}
              pending={pending}
              cancel={() => open(null)}
              save={(v) => void save({ ...c, silences: replace(c.silences ?? [], v) })}
            />
          )}
          {edit?.kind === 'channels' && data && c && (
            <ChannelEditor
              key={edit.value.id}
              initial={edit.value}
              hasSecret={!!data.credentials[edit.value.id]}
              queue={data.queues[edit.value.id]}
              pending={pending}
              cancel={() => open(null)}
              save={(v, secret, count) =>
                save(
                  { ...c, channels: replace(c.channels, v) },
                  secret ? { [v.id]: secret } : undefined,
                  c.channels.some((ch) => ch.id === v.id) ? { id: v.id, count } : undefined,
                )
              }
            />
          )}
        </DrawerContent>
      </Drawer>
      {sampling.dialog}
      <Dialog
        open={zoneOpen}
        onOpenChange={(v) => {
          if (!pending) setZoneOpen(v);
        }}
      >
        <DialogContent
          onCloseAutoFocus={restoreFocus}
          title="修改通知时区"
          description="用于通知消息中的时间。节点账期仍使用节点时区。"
          footer={
            <>
              <Button variant="secondary" disabled={pending} onClick={() => setZoneOpen(false)}>
                取消
              </Button>
              <Button
                form="notification-timezone"
                type="submit"
                disabled={disabled || !zone.trim() || zone.trim() === c?.timezone}
              >
                保存时区
              </Button>
            </>
          }
        >
          <form
            className="space-y-3"
            id="notification-timezone"
            onSubmit={(e) => {
              e.preventDefault();
              if (c) void save({ ...c, timezone: zone.trim() });
            }}
          >
            <Input
              label="IANA 时区"
              required
              value={zone}
              placeholder="Asia/Shanghai"
              onChange={(e) => setZone(e.target.value)}
            />
            <div className="flex flex-wrap gap-2">
              {['Asia/Shanghai', 'UTC', 'America/New_York'].map((t) => (
                <Button
                  key={t}
                  aria-pressed={zone === t}
                  type="button"
                  variant={zone === t ? 'secondary' : 'ghost'}
                  size="sm"
                  disabled={pending}
                  onClick={() => setZone(t)}
                >
                  {t}
                </Button>
              ))}
            </div>
          </form>
        </DialogContent>
      </Dialog>
      <Dialog
        open={!!remove}
        onOpenChange={(v) => {
          if (!v && !pending) confirm(null);
        }}
      >
        <DialogContent
          title={remove ? `删除${objects[remove.area]}` : '删除'}
          description={`将删除“${remove?.name ?? ''}”。${remove?.area === 'channels' ? `将取消 ${remove.count ?? 0} 条待发通知，已发出的请求无法撤回。` : remove?.area === 'rules' ? '该规则的专用静默窗口将同时删除。' : '此操作无法撤销。'}`}
          footer={
            <>
              <Button variant="secondary" disabled={pending} onClick={() => confirm(null)}>
                取消
              </Button>
              <Button
                variant="danger"
                loading={pending}
                onClick={() => {
                  if (c && remove)
                    void save(
                      {
                        ...c,
                        ...(remove.area === 'rules'
                          ? { silences: c.silences?.filter((s) => s.rule_id !== remove.id) }
                          : {}),
                        [remove.area]: c[remove.area]?.filter((x) => x.id !== remove.id),
                      },
                      undefined,
                      remove.area === 'channels'
                        ? { id: remove.id, count: remove.count ?? 0 }
                        : undefined,
                    );
                }}
              >
                确认删除
              </Button>
            </>
          }
        />
      </Dialog>
    </div>
  );
}

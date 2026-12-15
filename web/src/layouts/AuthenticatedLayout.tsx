import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Outlet, useLoaderData, useLocation, useNavigate } from 'react-router';
import { logout } from '@/api/auth';
import { ApiError } from '@/api/client';
import { getSettings, type SettingsResponse } from '@/api/settings';
import { useToastStack } from '@/components/arc/toast-stack/toast-stack';
import { RealtimeProvider, useServerEvent } from '@/hooks/realtime';
import { SessionSnapshotsProvider } from '@/hooks/session-snapshots-context';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import PanelLayout from '@/layouts/PanelLayout';
import { clearRecentVisits, recentVisitOwner } from '@/layouts/recent-visits';
import type { requireSession } from '@/router/auth-loaders';
import { taskNote } from '@/views/tasks/task-display';

function AgentUpdateNotifications() {
  const { toast } = useToastStack();
  const navigate = useNavigate();
  const seen = useRef(new Set<string>());
  useServerEvent(
    (event) => {
      if (event.type !== 'change') return;
      const task = event.change.task;
      if (task?.operation !== 'agent.update' || !['failed', 'succeeded'].includes(task.state))
        return;
      const outcome = `${task.id}/${task.state}/${task.error_code}`;
      if (seen.current.has(outcome)) return;
      seen.current.add(outcome);
      const unknown = task.error_code === 'update_result_unknown';
      if (seen.current.size > 256) {
        const first = seen.current.values().next();
        if (!first.done) seen.current.delete(first.value);
      }
      toast({
        id: `agent-update-result-${task.id}`,
        type: unknown ? 'warning' : task.state === 'failed' ? 'error' : 'success',
        title: `${task.node_name || task.node_id} 的 Agent 更新${unknown ? '结果待确认' : task.state === 'failed' ? '失败' : '成功'}`,
        description: taskNote(task),
        action: {
          label: '查看任务详情',
          onClick: () => void navigate(`/operations/tasks?task=${encodeURIComponent(task.id)}`),
        },
      });
    },
    [{ kind: 'agent_update_result', all: true }],
  );
  return null;
}
export default function AuthenticatedLayout() {
  const { toast, dismiss } = useToastStack();
  const session = useLoaderData<typeof requireSession>();
  const navigate = useNavigate();
  const location = useLocation();
  const node = /^\/nodes\/([^/]+)$/.exec(location.pathname)?.[1] ?? '';
  const [pending, setPending] = useState(false);
  const [error, setError] = useToastFeedback('error');
  const [panelSettings, updateSettings] = useState<SettingsResponse | null>(null);
  const [settingsError, setSettingsError] = useState('');
  const reloadSettings = useCallback(async () => {
    setSettingsError('');
    try {
      updateSettings(await getSettings());
      return true;
    } catch (error) {
      setSettingsError(error instanceof Error ? error.message : '无法读取面板设置，请重试。');
      return false;
    }
  }, []);
  useEffect(() => {
    const controller = new AbortController();
    getSettings(controller.signal)
      .then(updateSettings)
      .catch((error) => {
        if (!controller.signal.aborted)
          setSettingsError(error instanceof Error ? error.message : '无法读取面板设置，请重试。');
      });
    return () => controller.abort();
  }, []);

  useEffect(() => {
    if (settingsError)
      toast({
        id: 'panel-settings',
        type: 'error',
        title: '无法读取面板设置',
        description: settingsError,
        action: { label: '重新加载', onClick: () => void reloadSettings() },
      });
    else dismiss('panel-settings');
  }, [settingsError, toast, dismiss, reloadSettings]);

  async function signOut() {
    if (pending) return;
    setPending(true);
    setError('');
    try {
      await logout(session);
      clearRecentVisits();
      await navigate('/login', { replace: true });
    } catch (cause) {
      if (cause instanceof ApiError && cause.status === 401) {
        clearRecentVisits();
        await navigate('/login', { replace: true });
      } else {
        setError(cause instanceof Error ? cause.message : '退出未完成，请稍后重试。');
      }
    } finally {
      setPending(false);
    }
  }

  const outletContext = useMemo(
    () => ({ ...session, panelSettings, settingsError, reloadSettings, updateSettings }),
    [session, panelSettings, settingsError, reloadSettings],
  );

  return (
    <RealtimeProvider
      key={recentVisitOwner(session)}
      csrf={session.csrf_token}
      node={node}
      enabled={panelSettings?.settings.realtime_updates ?? (settingsError ? false : null)}
    >
      <AgentUpdateNotifications />
      <SessionSnapshotsProvider>
        <PanelLayout
          session={session}
          panelName={panelSettings?.settings.panel_name}
          realtime={panelSettings?.settings.realtime_updates ?? false}
          username={session.user.username}
          role={session.user.role}
          pending={pending}
          onSignOut={signOut}
        >
          <Outlet context={outletContext} />
        </PanelLayout>
      </SessionSnapshotsProvider>
    </RealtimeProvider>
  );
}

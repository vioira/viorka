import { useCallback, useEffect, useRef, useState } from 'react';
import type { Session } from '@/api/auth';
import { ApiError } from '@/api/client';
import {
  getTurnstileSettings,
  saveTurnstileSettings,
  type TurnstileSettings,
} from '@/api/settings';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';
import { PasswordField } from '@/components/arc/password-field/password-field';
import { Switch } from '@/components/arc/switch/switch';
import InitialSkeleton from '@/components/initial-skeleton';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import SettingsSection from './SettingsSection';

export default function TurnstileSettingsForm({ session }: { session: Session }) {
  const [settings, setSettings] = useState<TurnstileSettings | null>(null);
  const [draft, setDraft] = useState<TurnstileSettings | null>(null);
  const [secretKey, setSecretKey] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [conflict, setConflict] = useState(false);
  const busy = useRef(false);
  const [, reportError] = useToastFeedback('error');
  const [, reportSuccess] = useToastFeedback('success');

  const load = useCallback(
    async (signal?: AbortSignal) => {
      setLoading(true);
      try {
        const saved = await getTurnstileSettings(signal);
        if (signal?.aborted) return;
        setSettings(saved);
        setDraft(null);
        setSecretKey('');
        setConflict(false);
        reportError('');
      } catch (e) {
        if (!signal?.aborted)
          reportError(e instanceof Error ? e.message : '读取 Turnstile 设置失败，请重试。');
      } finally {
        if (!signal?.aborted) setLoading(false);
      }
    },
    [reportError],
  );
  useEffect(() => {
    const controller = new AbortController();
    void load(controller.signal);
    return () => controller.abort();
  }, [load]);

  const values = draft ?? settings;
  const dirty =
    settings &&
    values &&
    (secretKey.trim() !== '' ||
      values.enabled !== settings.enabled ||
      values.login_enabled !== settings.login_enabled ||
      values.site_key.trim() !== settings.site_key);

  async function save() {
    if (!values || !dirty || busy.current || loading || conflict) return;
    busy.current = true;
    setSaving(true);
    try {
      setSettings(await saveTurnstileSettings(session, values, secretKey));
      setDraft(null);
      setSecretKey('');
      reportError('');
      reportSuccess('Turnstile 设置已保存。');
      if (values.enabled) window.dispatchEvent(new Event('viorka-access-required'));
    } catch (e) {
      if (e instanceof ApiError && e.status === 409) {
        setConflict(true);
        reportError('其他管理员已更新 Turnstile 设置，请重新读取后再修改。');
      } else {
        reportError(e instanceof Error ? e.message : '保存 Turnstile 设置失败，请重试。');
      }
    } finally {
      busy.current = false;
      setSaving(false);
    }
  }

  return (
    <SettingsSection
      title="Cloudflare Turnstile"
      description="首次访问验证通过后，12 小时内可在同一浏览器会话中访问各页面并登录。"
    >
      {values ? (
        <form
          className="max-w-2xl space-y-4"
          onSubmit={(event) => {
            event.preventDefault();
            void save();
          }}
        >
          <fieldset disabled={loading || saving || conflict} className="min-w-0 space-y-4">
            <div className="grid gap-2 justify-items-start [--switch-thumb:var(--text-secondary)]">
              <Switch
                label="首次访问时验证"
                checked={values.enabled}
                onCheckedChange={(enabled) => setDraft({ ...values, enabled })}
              />
              <Switch
                label="登录时验证"
                checked={values.login_enabled}
                onCheckedChange={(login_enabled) => setDraft({ ...values, login_enabled })}
              />
            </div>
            <div className="grid gap-4 sm:grid-cols-2">
              <Input
                label="站点密钥（Site Key）"
                value={values.site_key}
                maxLength={256}
                autoComplete="off"
                spellCheck={false}
                required={values.enabled || values.login_enabled}
                onChange={(event) => setDraft({ ...values, site_key: event.target.value })}
              />
              <PasswordField
                label="服务端密钥（Secret Key）"
                messages={{ showPassword: '显示密钥', hidePassword: '隐藏密钥' }}
                value={secretKey}
                maxLength={256}
                autoComplete="new-password"
                spellCheck={false}
                placeholder={values.secret_configured ? '已配置，留空保留现有密钥' : undefined}
                required={(values.enabled || values.login_enabled) && !values.secret_configured}
                onChange={(event) => setSecretKey(event.target.value)}
              />
            </div>
          </fieldset>
          {conflict ? (
            <Button type="button" variant="secondary" loading={loading} onClick={() => load()}>
              放弃修改并读取最新设置
            </Button>
          ) : (
            <Button type="submit" loading={saving} disabled={!dirty || loading || saving}>
              保存 Turnstile 设置
            </Button>
          )}
        </form>
      ) : loading ? (
        <InitialSkeleton label="正在读取 Turnstile 设置" />
      ) : (
        <Button type="button" variant="secondary" onClick={() => load()}>
          重新读取 Turnstile 设置
        </Button>
      )}
    </SettingsSection>
  );
}

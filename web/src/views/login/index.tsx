import { useRef, useState } from 'react';
import { useLoaderData, useNavigate } from 'react-router';
import { login } from '@/api/auth';
import { loginWithPasskey, passkeyError } from '@/api/login-security';
import AppearanceSwitch from '@/components/AppearanceSwitch';
import { Button } from '@/components/arc/button/button';
import { Input } from '@/components/arc/input/input';
import { PasswordField } from '@/components/arc/password-field/password-field';
import TurnstileChallenge from '@/components/TurnstileChallenge';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import type { loginLoader } from '@/router/auth-loaders';
import { version } from '../../../package.json';

export default function LoginPage() {
  const loginOptions = useLoaderData<typeof loginLoader>();
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const navigate = useNavigate();
  const [pending, setPending] = useState(false);
  const [, setError] = useToastFeedback('error');
  const busy = useRef(false);
  const [token, setToken] = useState<string | null>(null);
  const [challengeAttempt, setChallengeAttempt] = useState(0);

  function resetChallenge() {
    setToken(null);
    setChallengeAttempt((value) => value + 1);
  }

  async function submit(method: 'password' | 'passkey') {
    if (busy.current || token === null) return;
    busy.current = true;
    setPending(true);
    setError('');
    try {
      if (method === 'password') {
        await login(username, password, token || undefined);
        setPassword('');
      } else {
        await loginWithPasskey(token || undefined);
      }
      await navigate('/overview', { replace: true });
    } catch (cause) {
      resetChallenge();
      setError(
        method === 'passkey'
          ? passkeyError(cause)
          : cause instanceof Error
            ? cause.message
            : '登录未完成，请稍后重试。',
      );
    } finally {
      busy.current = false;
      setPending(false);
    }
  }

  return (
    <main className="grid min-h-svh place-items-center bg-background bg-(image:--workspace-wash) p-4 font-ui text-foreground max-[24rem]:px-2 max-[22rem]:px-0 max-sm:pt-[max(1rem,env(safe-area-inset-top))] max-sm:pb-[max(1rem,env(safe-area-inset-bottom))] sm:p-8">
      {/* 窄屏和刚切换双栏时同步收窄两侧留白，给横版 Turnstile 留出至少 300px。 */}
      <div className="grid w-full min-w-0 max-w-200 overflow-hidden rounded-(--radius-panel) border-[1px] border-border bg-(--surface) max-[24rem]:*:px-4 max-[22rem]:*:px-2 md:grid-cols-2 md:max-[52rem]:*:px-6">
        <div className="flex flex-col bg-(image:--brand-panel) px-5 py-4 text-(--brand-ink) md:min-h-130 md:p-9">
          <div className="flex items-center gap-3 font-title text-(length:--text-xl) font-medium">
            <img src="/image/viorka.svg" alt="" width="96" height="80" className="w-10" />
            Viorka
            <span className="font-ui text-(length:--text-xs) font-normal tabular-nums">
              v{version}
            </span>
          </div>
          <p className="mt-8 hidden font-title md:block text-(length:--text-2xl) leading-[1.35] font-medium">
            统一管理你的
            <br />
            节点与代理服务
          </p>
          <p className="mt-4 hidden max-w-72 md:block text-(length:--text-sm) leading-[1.8]">
            VPS、NAT VPS 与中转链路，一个控制面板。
          </p>
          <p className="mt-auto hidden pt-12 text-(length:--text-xs) md:block">Viorka by Vioira</p>
        </div>
        <section
          className="flex min-w-0 flex-col justify-center p-5 sm:p-8 md:px-10 md:py-11"
          aria-labelledby="login-title"
        >
          <div className="w-full">
            <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
              <h1
                id="login-title"
                className="m-0 font-title text-(length:--text-xl) leading-(--leading-display) font-medium tracking-(--tracking-display)"
              >
                登录 Viorka
              </h1>
              <AppearanceSwitch />
            </div>
            <p className="mt-2 mb-4 text-(length:--text-sm) sm:mb-6 leading-[1.7] wrap-anywhere text-text-secondary">
              登录控制台，管理你的节点与代理服务。
            </p>
            <form
              className="grid gap-4 [--control-height-md:48px] sm:gap-6 sm:[--control-height-md:52px]"
              onSubmit={(event) => {
                event.preventDefault();
                void submit('password');
              }}
              aria-busy={pending}
            >
              <Input
                label="用户名"
                name="username"
                autoComplete="username"
                autoCapitalize="none"
                spellCheck={false}
                required
                maxLength={64}
                value={username}
                onChange={(event) => setUsername(event.target.value)}
                readOnly={pending}
              />
              <PasswordField
                label="密码"
                name="password"
                autoComplete="current-password"
                required
                value={password}
                onChange={(event) => setPassword(event.target.value)}
                readOnly={pending}
                messages={{ showPassword: '显示密码', hidePassword: '隐藏密码' }}
              />
              <TurnstileChallenge
                size="flexible"
                initialLogin={loginOptions}
                attempt={challengeAttempt}
                onReady={setToken}
                onRetry={resetChallenge}
              />
              <Button
                type="submit"
                variant="primary"
                loading={pending}
                disabled={token === null}
                className="w-full"
              >
                登录控制台
              </Button>
              <Button
                type="button"
                variant="secondary"
                disabled={pending || token === null}
                className="w-full"
                onClick={() => submit('passkey')}
              >
                使用通行密钥登录
              </Button>
            </form>
          </div>
        </section>
      </div>
    </main>
  );
}

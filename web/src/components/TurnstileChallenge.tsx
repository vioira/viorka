import { RotateCw } from 'lucide-react';
import { useEffect, useRef, useState } from 'react';
import { getLoginSiteKey } from '@/api/auth';
import { Button, type ButtonVariant } from '@/components/arc/button/button';
import InitialSkeleton from '@/components/initial-skeleton';
import { useTheme } from '@/hooks/use-theme';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

export type TurnstileSize = 'compact' | 'normal' | 'flexible';
export type TurnstileStatus = 'loading' | 'ready' | 'verified' | 'failed';

interface Turnstile {
  render(
    container: HTMLElement,
    options: {
      sitekey: string;
      action: 'login' | 'access';
      theme: 'dark' | 'light';
      size: TurnstileSize;
      retry: 'never';
      'refresh-expired': 'never';
      'refresh-timeout': 'never';
      callback: (token: string) => void;
      'expired-callback': () => void;
      'error-callback': () => boolean;
      'timeout-callback': () => void;
    },
  ): string;
  remove(widgetId: string): void;
}

declare global {
  interface Window {
    turnstile?: Turnstile;
  }
}

const unavailable = '验证组件加载失败，请检查网络后重试。';
const verificationFailed = '人机验证失败，请重新验证。';
let scriptReady: Promise<Turnstile> | undefined;

function loadTurnstile(): Promise<Turnstile> {
  if (window.turnstile) return Promise.resolve(window.turnstile);
  scriptReady ??= new Promise<Turnstile>((resolve, reject) => {
    const script = document.createElement('script');
    const fail = () => {
      clearTimeout(timeout);
      script.remove();
      reject(new Error(unavailable));
    };
    const timeout = window.setTimeout(fail, 15000);
    script.src = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';
    script.async = true;
    script.onload = () => {
      clearTimeout(timeout);
      if (window.turnstile) resolve(window.turnstile);
      else fail();
    };
    script.onerror = fail;
    document.head.append(script);
  }).catch((error) => {
    scriptReady = undefined;
    throw error;
  });
  return scriptReady;
}

// null means pending verification, an empty string means the server disabled the challenge.
export default function TurnstileChallenge({
  accessSiteKey,
  initialLogin,
  attempt = 0,
  size = 'compact',
  retryVariant = 'secondary',
  onReady,
  onRetry,
  onStatusChange,
}: {
  accessSiteKey?: string;
  initialLogin?: { siteKey: string; error: null } | { siteKey: null; error: string };
  attempt?: number;
  size?: TurnstileSize;
  retryVariant?: ButtonVariant;
  onReady: (token: string | null) => void;
  onRetry: () => void;
  onStatusChange?: (status: TurnstileStatus) => void;
}) {
  const container = useRef<HTMLDivElement>(null);
  const onStatusChangeRef = useRef(onStatusChange);
  onStatusChangeRef.current = onStatusChange;
  const [status, setStatus] = useState<TurnstileStatus>('loading');
  const failed = status === 'failed';
  const [disabled, setDisabled] = useState(initialLogin?.siteKey === '');
  const [, reportError] = useToastFeedback(
    'error',
    accessSiteKey ? 'access-challenge' : 'login-challenge',
  );
  const { dark } = useTheme();

  useEffect(() => {
    // 失败后卸载本次组件，只有用户重试才重新发起验证。
    if (failed) return;
    const controller = new AbortController();
    const { signal } = controller;
    let widgetId: string | undefined;
    const updateStatus = (next: TurnstileStatus) => {
      setStatus(next);
      onStatusChangeRef.current?.(next);
    };
    const fail = (message: string) => {
      if (signal.aborted) return;
      controller.abort();
      onReady(null);
      setDisabled(false);
      updateStatus('failed');
      reportError(message);
    };
    async function verify() {
      onReady(null);
      updateStatus('loading');
      const initial = attempt === 0 ? initialLogin : undefined;
      if (initial?.siteKey === null) return fail(initial.error);
      const sitekey = accessSiteKey ?? initial?.siteKey ?? (await getLoginSiteKey(signal));
      if (signal.aborted) return;
      setDisabled(!sitekey);
      if (!sitekey) {
        updateStatus('verified');
        onReady('');
        return;
      }
      const widget = await loadTurnstile();
      if (signal.aborted || !container.current) return;
      updateStatus('ready');
      widgetId = widget.render(container.current, {
        sitekey,
        action: accessSiteKey ? 'access' : 'login',
        theme: dark ? 'dark' : 'light',
        size,
        retry: 'never',
        'refresh-expired': 'never',
        'refresh-timeout': 'never',
        callback: (token) => {
          if (signal.aborted) return;
          if (!token) return fail(verificationFailed);
          updateStatus('verified');
          reportError('');
          onReady(token);
        },
        'expired-callback': () => fail('人机验证已失效，请重新验证。'),
        'timeout-callback': () => fail('人机验证已超时，请重新验证。'),
        'error-callback': () => {
          fail(verificationFailed);
          return true;
        },
      });
    }
    void verify().catch((error) => fail(error instanceof Error ? error.message : unavailable));
    return () => {
      controller.abort();
      if (widgetId !== undefined) window.turnstile?.remove(widgetId);
    };
  }, [accessSiteKey, attempt, dark, failed, initialLogin, onReady, reportError, size]);

  const wide = size === 'flexible';

  // 骨架和异步插入的 iframe 共用同一个网格单元，避免交替渲染时短暂占两行。
  return (
    <div
      className={
        disabled
          ? 'hidden'
          : wide
            ? 'grid min-h-[65px] w-full min-w-0 items-center'
            : 'grid min-w-0'
      }
    >
      {failed ? (
        <Button
          type="button"
          variant={retryVariant}
          className={wide ? 'w-full' : undefined}
          onClick={() => {
            reportError('');
            if (!accessSiteKey) setStatus('loading');
            onRetry();
          }}
        >
          <RotateCw size={16} strokeWidth={1.75} aria-hidden="true" />
          重新加载验证
        </Button>
      ) : (
        <>
          {status === 'loading' && (
            <div className="col-start-1 row-start-1 flex h-full items-center rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-4 py-2">
              <InitialSkeleton label="正在加载人机验证" lines={2} className="w-full" />
            </div>
          )}
          <div
            key={`${attempt}-${dark}`}
            ref={container}
            className="col-start-1 row-start-1 w-full min-w-0 overflow-x-auto leading-0 empty:hidden"
          />
        </>
      )}
    </div>
  );
}

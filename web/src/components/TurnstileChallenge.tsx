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
      callback: (token: string) => void;
      'expired-callback': () => void;
      'error-callback': () => void;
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

const unavailable = '无法加载人机验证码，请检查网络后重试。';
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
  size = 'compact',
  retryVariant = 'secondary',
  onReady,
  onRetry,
  onStatusChange,
}: {
  accessSiteKey?: string;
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
  const [loadingWidget, setLoadingWidget] = useState(Boolean(accessSiteKey));
  const [disabled, setDisabled] = useState(false);
  const [, reportError] = useToastFeedback(
    'error',
    accessSiteKey ? 'access-challenge' : 'login-challenge',
  );
  const { dark } = useTheme();

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let widgetId: string | undefined;
    const updateStatus = (next: TurnstileStatus) => {
      setStatus(next);
      onStatusChangeRef.current?.(next);
    };
    const fail = (message: string) => {
      if (signal.aborted) return;
      onReady(null);
      setLoadingWidget(false);
      updateStatus('failed');
      reportError(message);
    };
    async function verify() {
      onReady(null);
      setDisabled(false);
      setLoadingWidget(Boolean(accessSiteKey));
      updateStatus('loading');
      const sitekey = accessSiteKey ?? (await getLoginSiteKey(signal));
      if (signal.aborted) return;
      if (!sitekey) {
        setDisabled(true);
        setLoadingWidget(false);
        updateStatus('verified');
        onReady('');
        return;
      }
      setLoadingWidget(true);
      const widget = await loadTurnstile();
      if (signal.aborted || !container.current) return;
      widgetId = widget.render(container.current, {
        sitekey,
        action: accessSiteKey ? 'access' : 'login',
        theme: dark ? 'dark' : 'light',
        size,
        retry: 'never',
        callback: (token) => {
          if (!signal.aborted) {
            setLoadingWidget(false);
            updateStatus('verified');
            reportError('');
            onReady(token || null);
          }
        },
        'expired-callback': () => {
          fail('人机验证已失效，请重新验证。');
        },
        'timeout-callback': () => {
          fail('人机验证已失效，请重新验证。');
        },
        'error-callback': () => fail('人机验证失败，请重新验证。'),
      });
      setLoadingWidget(false);
      updateStatus('ready');
    }
    void verify().catch((error) => fail(error instanceof Error ? error.message : unavailable));
    return () => {
      controller.abort();
      if (widgetId !== undefined) window.turnstile?.remove(widgetId);
    };
  }, [accessSiteKey, dark, onReady, reportError, size]);

  if (disabled) return null;

  const wide = size === 'flexible';

  return (
    <>
      {loadingWidget && status === 'loading' && (
        <div
          className={
            wide
              ? 'flex min-h-[65px] items-center rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-4 py-3'
              : 'rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 p-3'
          }
        >
          <InitialSkeleton label="正在加载人机验证" lines={2} className="w-full" />
        </div>
      )}
      <div
        ref={container}
        className={
          wide
            ? 'w-full min-w-0 overflow-x-auto empty:hidden'
            : 'min-w-0 overflow-x-auto empty:hidden'
        }
      />
      {status === 'failed' && (
        <Button
          type="button"
          variant={retryVariant}
          className={wide ? 'w-full' : undefined}
          onClick={() => {
            reportError('');
            onRetry();
          }}
        >
          <RotateCw size={16} strokeWidth={1.75} aria-hidden="true" />
          重新加载验证
        </Button>
      )}
    </>
  );
}

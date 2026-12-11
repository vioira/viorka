import { useEffect, useRef, useState } from 'react';
import { getLoginSiteKey } from '@/api/auth';
import { Button } from '@/components/arc/button/button';
import { useTheme } from '@/hooks/use-theme';
import { useToastFeedback } from '@/hooks/use-toast-feedback';

interface Turnstile {
  render(
    container: HTMLElement,
    options: {
      sitekey: string;
      action: 'login' | 'access';
      theme: 'dark' | 'light';
      size: 'compact';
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
  onReady,
  onRetry,
}: {
  accessSiteKey?: string;
  onReady: (token: string | null) => void;
  onRetry: () => void;
}) {
  const container = useRef<HTMLDivElement>(null);
  const [failed, setFailed] = useState(false);
  const [, reportError] = useToastFeedback('error', 'login-challenge');
  const { dark } = useTheme();

  useEffect(() => {
    const controller = new AbortController();
    const { signal } = controller;
    let widgetId: string | undefined;
    const fail = (message: string) => {
      if (signal.aborted) return;
      onReady(null);
      setFailed(true);
      reportError(message);
    };
    async function verify() {
      onReady(null);
      setFailed(false);
      const sitekey = accessSiteKey ?? (await getLoginSiteKey(signal));
      if (signal.aborted) return;
      if (!sitekey) {
        onReady('');
        return;
      }
      const widget = await loadTurnstile();
      if (signal.aborted || !container.current) return;
      widgetId = widget.render(container.current, {
        sitekey,
        action: accessSiteKey ? 'access' : 'login',
        theme: dark ? 'dark' : 'light',
        size: 'compact',
        retry: 'never',
        callback: (token) => {
          if (!signal.aborted) {
            setFailed(false);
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
    }
    void verify().catch((error) => fail(error instanceof Error ? error.message : unavailable));
    return () => {
      controller.abort();
      if (widgetId !== undefined) window.turnstile?.remove(widgetId);
    };
  }, [accessSiteKey, dark, onReady, reportError]);

  return (
    <>
      <div ref={container} className="min-w-0 empty:hidden" />
      {failed && (
        <Button
          type="button"
          variant="secondary"
          onClick={() => {
            reportError('');
            onRetry();
          }}
        >
          重新加载验证
        </Button>
      )}
    </>
  );
}

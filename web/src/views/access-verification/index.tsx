import { lazy, Suspense, useCallback, useEffect, useRef, useState } from 'react';
import { apiRequest } from '@/api/client';
import TurnstileChallenge, { type TurnstileStatus } from '@/components/TurnstileChallenge';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import AccessVerificationCard, {
  GateFallback,
  type VerificationPhase,
} from './components/AccessVerificationCard';

// Creating the router starts its loaders. Import it only after clearance.
const App = lazy(() => import('@/App'));
const verifyPath = '/verify-access';

function continueVisit() {
  if (history.state?.viorkaReturn === true) {
    history.back();
  } else {
    location.replace('/');
  }
}

async function accessOptions(signal?: AbortSignal) {
  const options = await apiRequest<{ turnstile_site_key: string; valid_for_ms?: number }>(
    '/auth/access/options',
    { signal },
  );
  if (typeof options?.turnstile_site_key !== 'string')
    throw new Error('访问验证配置无效，请重新读取。');
  return options;
}

export default function AccessGate() {
  const [attempt, setAttempt] = useState(0);
  const retry = useCallback(() => setAttempt((n) => n + 1), []);
  return <AccessCheck key={attempt} retry={retry} />;
}

function AccessCheck({ retry }: { retry: () => void }) {
  const [siteKey, setSiteKey] = useState<string | null>(null);
  const [pending, setPending] = useState(false);
  const [challengeStatus, setChallengeStatus] = useState<TurnstileStatus>('loading');
  const verification = useRef<AbortController | null>(null);
  const [error, reportError] = useToastFeedback('error', 'access-verification');
  const onChallenge = typeof location !== 'undefined' && location.pathname === verifyPath;

  useEffect(() => {
    const controller = new AbortController();
    let timer: number | undefined;
    const restore = () => location.reload();
    const show = (e: PageTransitionEvent) => {
      if (e.persisted) restore();
    };
    window.addEventListener('viorka-access-required', retry);
    window.addEventListener('pageshow', show);
    if (onChallenge) window.addEventListener('popstate', restore);
    async function load() {
      const options = await accessOptions(controller.signal);
      if (controller.signal.aborted) return;
      reportError('');
      if (options.turnstile_site_key && !onChallenge) {
        // Only a boolean enters the challenge document. Paths, queries and
        // bearer fragments stay in the original history entry, even on reload.
        history.pushState({ viorkaReturn: true }, '', verifyPath);
        location.reload();
        return;
      }
      if (!options.turnstile_site_key && onChallenge) {
        continueVisit();
        return;
      }
      if (location.pathname === '/docs' && import.meta.env.PROD) {
        location.reload();
        return;
      }
      if (options.valid_for_ms) {
        timer = window.setTimeout(retry, options.valid_for_ms);
      }
      setSiteKey(options.turnstile_site_key);
    }
    void load().catch((e) => {
      if (!controller.signal.aborted)
        reportError(e instanceof Error ? e.message : '读取访问验证失败');
    });
    return () => {
      controller.abort();
      verification.current?.abort();
      clearTimeout(timer);
      window.removeEventListener('viorka-access-required', retry);
      window.removeEventListener('pageshow', show);
      window.removeEventListener('popstate', restore);
    };
  }, [onChallenge, reportError, retry]);

  const verify = useCallback(
    async (token: string | null) => {
      if (!token || verification.current) return;
      const controller = new AbortController();
      verification.current = controller;
      setPending(true);
      try {
        await apiRequest('/auth/access/verify', {
          method: 'POST',
          json: { turnstile_token: token },
          responseType: 'void',
          signal: controller.signal,
        });
        if ((await accessOptions(controller.signal)).turnstile_site_key) {
          throw new Error('浏览器未取得访问凭证，请允许站点 Cookie 后重试。');
        }
        if (!controller.signal.aborted) continueVisit();
      } catch (e) {
        if (!controller.signal.aborted) {
          setSiteKey(null);
          reportError(e instanceof Error ? e.message : '访问验证失败，请重试。');
        }
      } finally {
        verification.current = null;
        if (!controller.signal.aborted) setPending(false);
      }
    },
    [reportError],
  );

  if (siteKey === null && !error) {
    return onChallenge ? (
      <AccessVerificationCard phase="checking" onRetry={retry} />
    ) : (
      <GateFallback label="正在打开页面" />
    );
  }
  if (siteKey === '') {
    return (
      <Suspense fallback={<GateFallback label="正在打开页面" />}>
        <App />
      </Suspense>
    );
  }

  let phase: VerificationPhase;
  if (pending) phase = 'verifying';
  else if (!siteKey) phase = 'error';
  else if (challengeStatus === 'failed') phase = 'challenge-failed';
  else if (challengeStatus === 'ready') phase = 'ready';
  else phase = 'loading-challenge';

  return (
    <AccessVerificationCard
      phase={phase}
      onRetry={retry}
      challenge={
        siteKey ? (
          <TurnstileChallenge
            accessSiteKey={siteKey}
            size="flexible"
            retryVariant="primary"
            onReady={verify}
            onRetry={retry}
            onStatusChange={setChallengeStatus}
          />
        ) : undefined
      }
    />
  );
}

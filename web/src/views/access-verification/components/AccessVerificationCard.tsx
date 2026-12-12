import { Clock3, RotateCw, ShieldCheck } from 'lucide-react';
import { motion, useReducedMotion } from 'motion/react';
import { type ReactNode, useId } from 'react';
import AppearanceSwitch from '@/components/AppearanceSwitch';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { motionTokens } from '@/components/arc/lib/motion-tokens';
import InitialSkeleton from '@/components/initial-skeleton';
import { version } from '../../../../package.json';

export type VerificationPhase =
  | 'checking'
  | 'loading-challenge'
  | 'ready'
  | 'verifying'
  | 'challenge-failed'
  | 'error';

interface PhaseMeta {
  badgeLabel: string;
  badgeTone: BadgeTone;
  description: string;
  active: boolean;
}

const PHASE_META: Record<VerificationPhase, PhaseMeta> = {
  checking: {
    badgeLabel: '检查状态',
    badgeTone: 'info',
    description: '正在检查当前浏览器的访问状态，请稍候。',
    active: true,
  },
  'loading-challenge': {
    badgeLabel: '加载验证',
    badgeTone: 'info',
    description: '正在加载 Cloudflare Turnstile 验证组件，请稍候。',
    active: true,
  },
  ready: {
    badgeLabel: '待验证',
    badgeTone: 'neutral',
    description: '完成下方 Cloudflare Turnstile 人机验证后即可继续访问页面。',
    active: false,
  },
  verifying: {
    badgeLabel: '正在验证',
    badgeTone: 'info',
    description: '正在核验访问凭证，通过后将自动返回原页面。',
    active: true,
  },
  'challenge-failed': {
    badgeLabel: '验证中断',
    badgeTone: 'warning',
    description: '人机验证未完成或已失效，请重新加载验证后再试。',
    active: false,
  },
  error: {
    badgeLabel: '验证失败',
    badgeTone: 'danger',
    description: '未能完成访问验证，请重试；若持续失败，请确认浏览器已允许站点 Cookie。',
    active: false,
  },
};

const MASK_STYLE = {
  maskImage: 'radial-gradient(ellipse 68% 58% at 50% 50%, currentColor 0%, transparent 100%)',
  WebkitMaskImage: 'radial-gradient(ellipse 68% 58% at 50% 50%, currentColor 0%, transparent 100%)',
} as const;

function BackdropGrid() {
  const gridId = useId();
  return (
    <svg
      aria-hidden="true"
      className="pointer-events-none absolute inset-0 h-full w-full text-foreground"
      style={MASK_STYLE}
    >
      <defs>
        <pattern id={gridId} width="32" height="32" patternUnits="userSpaceOnUse">
          <path d="M 32 0 L 0 0 0 32" fill="none" stroke="var(--border-subtle)" strokeWidth="1" />
          <circle cx="16" cy="16" r="1" fill="var(--border-strong)" fillOpacity="0.28" />
        </pattern>
      </defs>
      <rect width="100%" height="100%" fill={`url(#${gridId})`} />
      <line x1="50%" y1="0" x2="50%" y2="100%" stroke="var(--border-subtle)" strokeWidth="1" />
      <line x1="0" y1="50%" x2="100%" y2="50%" stroke="var(--border-subtle)" strokeWidth="1" />
      <circle
        cx="50%"
        cy="50%"
        r="240"
        fill="none"
        stroke="var(--border)"
        strokeWidth="1"
        strokeDasharray="2 6"
      />
      <circle cx="50%" cy="50%" r="360" fill="none" stroke="var(--border-subtle)" strokeWidth="1" />
    </svg>
  );
}

function ViorkaMark() {
  const id = useId();
  const leftId = `${id}-left`;
  const rightId = `${id}-right`;
  return (
    <svg viewBox="0 0 96 80" width="28" height="23" aria-hidden="true" className="block shrink-0">
      <defs>
        <linearGradient id={leftId} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor="var(--accent)" />
          <stop offset="100%" stopColor="var(--accent-strong)" />
        </linearGradient>
        <linearGradient id={rightId} x1="0" y1="1" x2="1" y2="0">
          <stop offset="0%" stopColor="var(--accent-strong)" />
          <stop offset="100%" stopColor="var(--accent)" stopOpacity="0.72" />
        </linearGradient>
      </defs>
      <path
        d="M8 12C5.5 8.3 8.3 5.5 12.8 5.5h17.5c4.6 0 6.9 1.5 9.3 5.8L55 40.4l-9.7 18.1c-2.2 4.2-6.8 6.7-11.6 4.4-2-.9-3.8-2.6-5.1-4.8L8 12Z"
        fill={`url(#${leftId})`}
      />
      <path
        d="M53.9 39.8 68.3 12c2.3-4.4 4.6-6.5 9.6-6.5h9.3c4.7 0 6.7 3.6 4.3 7.8L62.7 64.7C57.5 74 48.6 76.2 39.1 71.1c-2.9-1.6-5.1-3.9-6.8-6.8l-2.7-4.6c8.1 5.7 15.7 3.1 19.8-4.4l4.5-8.5Z"
        fill={`url(#${rightId})`}
      />
    </svg>
  );
}

function StatusRail({ active, reduce }: { active: boolean; reduce: boolean }) {
  if (!active) {
    return <div className="h-px w-full bg-border-subtle" aria-hidden="true" />;
  }
  return (
    <div className="relative h-0.75 w-full overflow-hidden bg-(--usage-track)" aria-hidden="true">
      {reduce ? (
        <span
          className="mx-auto block h-full w-2/5 rounded-(--radius-pill)"
          style={{ background: 'var(--usage-fill)' }}
        />
      ) : (
        <motion.span
          className="block h-full w-2/5 rounded-(--radius-pill)"
          style={{ background: 'var(--usage-fill)' }}
          initial={{ x: '-110%' }}
          animate={{ x: '260%' }}
          transition={{
            duration: 1.75,
            ease: [...motionTokens.ease.inOut],
            repeat: Number.POSITIVE_INFINITY,
          }}
        />
      )}
    </div>
  );
}

export function GateFallback({ label }: { label: string }) {
  return (
    <main className="grid min-h-svh place-items-center bg-background p-4 font-ui text-foreground max-sm:pt-[max(1rem,env(safe-area-inset-top))] max-sm:pb-[max(1rem,env(safe-area-inset-bottom))] sm:p-8">
      <div className="w-full max-w-sm">
        <InitialSkeleton label={label} lines={3} />
      </div>
    </main>
  );
}

export default function AccessVerificationCard({
  phase,
  onRetry,
  challenge,
}: {
  phase: VerificationPhase;
  onRetry: () => void;
  challenge?: ReactNode;
}) {
  const titleId = useId();
  const reduce = useReducedMotion() ?? false;
  const meta = PHASE_META[phase];

  return (
    <main className="relative isolate grid min-h-svh place-items-center overflow-hidden bg-background bg-(image:--workspace-wash) p-4 font-ui text-foreground max-sm:pt-[max(1rem,env(safe-area-inset-top))] max-sm:pb-[max(1rem,env(safe-area-inset-bottom))] sm:p-8">
      <BackdropGrid />
      <motion.section
        aria-busy={meta.active}
        aria-labelledby={titleId}
        className="relative w-full max-w-md overflow-hidden rounded-(--radius-panel) border border-border bg-surface shadow-(--shadow-floating)"
        initial={reduce ? false : { opacity: 0, y: 8, scale: 0.985 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        transition={reduce ? { duration: 0 } : motionTokens.spring.smooth}
      >
        <header className="flex items-center justify-between gap-3 bg-surface-muted/40 px-5 py-4 sm:px-7">
          <div className="flex min-w-0 items-center gap-2.5">
            <ViorkaMark />
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="font-title text-(length:--text-base) font-medium tracking-(--tracking-display) text-foreground">
                Viorka
              </span>
              <span className="text-(length:--text-xs) text-text-muted tabular-nums">
                v{version}
              </span>
            </div>
          </div>
          <AppearanceSwitch />
        </header>

        <StatusRail active={meta.active} reduce={reduce} />

        <div className="px-5 py-6 sm:px-7 sm:py-7">
          <div className="flex flex-wrap items-center justify-between gap-3">
            <h1
              id={titleId}
              className="m-0 font-title text-(length:--text-xl) leading-(--leading-display) font-medium tracking-(--tracking-display) text-foreground"
            >
              访问验证
            </h1>
            <Badge tone={meta.badgeTone} dot pill size="sm">
              {meta.badgeLabel}
            </Badge>
          </div>

          <p
            role="status"
            aria-live="polite"
            className="mt-2.5 text-(length:--text-sm) leading-(--leading-body) wrap-anywhere text-text-secondary"
          >
            {meta.description}
          </p>

          <div className="mt-6 grid min-w-0 gap-3">
            {phase === 'checking' ? (
              <div className="flex min-h-[65px] items-center rounded-(--radius-control) border border-border-subtle bg-surface-muted/45 px-4 py-3">
                <InitialSkeleton label="正在检查访问状态" lines={2} className="w-full" />
              </div>
            ) : phase === 'verifying' ? (
              <div className="flex min-h-[65px] items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted/55 px-4 py-3.5">
                <span className="flex min-w-0 items-center gap-2.5 text-(length:--text-sm) font-medium text-foreground">
                  <ShieldCheck
                    size={16}
                    strokeWidth={1.75}
                    aria-hidden="true"
                    className="shrink-0 text-accent"
                  />
                  <span className="truncate">正在核验访问凭证…</span>
                </span>
                <span className="shrink-0 text-(length:--text-xs) text-text-muted">请勿关闭</span>
              </div>
            ) : phase === 'error' ? (
              <Button type="button" variant="primary" className="w-full" onClick={onRetry}>
                <RotateCw size={16} strokeWidth={1.75} aria-hidden="true" />
                重新加载验证
              </Button>
            ) : (
              challenge
            )}
          </div>

          <footer className="mt-6 flex flex-wrap items-center justify-between gap-x-4 gap-y-2 border-t border-border-subtle pt-4 text-(length:--text-xs) text-text-muted">
            <span className="inline-flex items-center gap-1.5">
              <Clock3 size={14} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
              <span>
                通过后 <span className="tabular-nums">12</span> 小时内同浏览器有效
              </span>
            </span>
            <span className="inline-flex items-center gap-1.5">
              <ShieldCheck size={14} strokeWidth={1.75} aria-hidden="true" className="shrink-0" />
              <span>需允许站点 Cookie</span>
            </span>
          </footer>
        </div>
      </motion.section>
    </main>
  );
}

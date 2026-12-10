import { RotateCw } from 'lucide-react';
import { motion, useReducedMotion } from 'motion/react';
import { useEffect, useId } from 'react';
import { useRevalidator, useRouteError } from 'react-router';
import { ApiError } from '@/api/client';
import { Badge, type BadgeTone } from '@/components/arc/badge/badge';
import { Button } from '@/components/arc/button/button';
import { motionTokens } from '@/components/arc/lib/motion-tokens';
import { useToastFeedback } from '@/hooks/use-toast-feedback';
import { version } from '../../package.json';

type FeedbackTone = Extract<BadgeTone, 'info' | 'warning' | 'danger'>;

interface ToneTokens {
  primary: string;
  secondary: string;
}

const TONE_TOKENS: Record<FeedbackTone, ToneTokens> = {
  info: {
    primary: 'var(--accent)',
    secondary: 'var(--accent-strong)',
  },
  warning: {
    primary: 'var(--warning)',
    secondary: 'var(--warning)',
  },
  danger: {
    primary: 'var(--danger)',
    secondary: 'var(--danger)',
  },
};

const DIAL_TICKS = Array.from({ length: 24 }, (_, index) => {
  const angle = (index * 15 * Math.PI) / 180;
  const cardinal = index % 6 === 0;
  const major = index % 2 === 0;
  const inner = cardinal ? 58 : major ? 60 : 61.5;
  const outer = cardinal ? 65.5 : major ? 64 : 63.5;
  return {
    id: index,
    cardinal,
    major,
    x1: (72 + Math.cos(angle) * inner).toFixed(2),
    y1: (72 + Math.sin(angle) * inner).toFixed(2),
    x2: (72 + Math.cos(angle) * outer).toFixed(2),
    y2: (72 + Math.sin(angle) * outer).toFixed(2),
  };
});

const EQUALIZER_BARS = [
  { id: 'b0', frames: [0.35, 1, 0.45, 0.8, 0.35], rest: 0.45, delay: 0 },
  { id: 'b1', frames: [0.7, 0.35, 1, 0.5, 0.7], rest: 0.8, delay: 0.14 },
  { id: 'b2', frames: [0.45, 0.9, 0.35, 1, 0.45], rest: 0.6, delay: 0.28 },
  { id: 'b3', frames: [0.85, 0.4, 0.75, 0.35, 0.85], rest: 0.95, delay: 0.42 },
] as const;

const MASK_STYLE = {
  maskImage: 'radial-gradient(ellipse 68% 58% at 50% 50%, currentColor 0%, transparent 100%)',
  WebkitMaskImage: 'radial-gradient(ellipse 68% 58% at 50% 50%, currentColor 0%, transparent 100%)',
} as const;

function BackdropField() {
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
          <circle cx="16" cy="16" r="1" fill="var(--border-strong)" fillOpacity="0.32" />
        </pattern>
      </defs>
      <rect width="100%" height="100%" fill={`url(#${gridId})`} />
      <line x1="50%" y1="0" x2="50%" y2="100%" stroke="var(--border-subtle)" strokeWidth="1" />
      <line x1="0" y1="50%" x2="100%" y2="50%" stroke="var(--border-subtle)" strokeWidth="1" />
      <circle
        cx="50%"
        cy="50%"
        r="210"
        fill="none"
        stroke="var(--border)"
        strokeWidth="1"
        strokeDasharray="2 6"
      />
      <circle cx="50%" cy="50%" r="315" fill="none" stroke="var(--border-subtle)" strokeWidth="1" />
      <circle
        cx="50%"
        cy="50%"
        r="430"
        fill="none"
        stroke="var(--border-subtle)"
        strokeWidth="1"
        strokeDasharray="4 10"
      />
    </svg>
  );
}

function ViorkaMark({ tone }: { tone: FeedbackTone }) {
  const id = useId();
  const palette = TONE_TOKENS[tone];
  const leftId = `${id}-left`;
  const rightId = `${id}-right`;

  return (
    <svg viewBox="0 0 96 80" width="34" height="28" aria-hidden="true" className="block shrink-0">
      <defs>
        <linearGradient id={leftId} x1="0" y1="0" x2="1" y2="1">
          <stop offset="0%" stopColor={palette.primary} />
          <stop offset="100%" stopColor={palette.secondary} />
        </linearGradient>
        <linearGradient id={rightId} x1="0" y1="1" x2="1" y2="0">
          <stop offset="0%" stopColor={palette.secondary} />
          <stop offset="100%" stopColor={palette.primary} stopOpacity="0.72" />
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

function OrbitalEmblem({
  tone,
  active,
  reduce,
}: {
  tone: FeedbackTone;
  active: boolean;
  reduce: boolean;
}) {
  const palette = TONE_TOKENS[tone];

  return (
    <div className="relative mx-auto size-36 select-none" aria-hidden="true">
      {/* Static coordinate dial & tracks */}
      <svg viewBox="0 0 144 144" aria-hidden="true" className="absolute inset-0 h-full w-full">
        {DIAL_TICKS.map((tick) => (
          <line
            key={tick.id}
            x1={tick.x1}
            y1={tick.y1}
            x2={tick.x2}
            y2={tick.y2}
            stroke={tick.major ? 'var(--border-strong)' : 'var(--border)'}
            strokeOpacity={tick.cardinal ? 0.72 : tick.major ? 0.42 : 0.85}
            strokeWidth={tick.cardinal ? 1.25 : 1}
            strokeLinecap="round"
          />
        ))}
        <circle cx="72" cy="72" r="52" fill="none" stroke="var(--border)" strokeWidth="1" />
        <circle
          cx="72"
          cy="72"
          r="42"
          fill="none"
          stroke="var(--border)"
          strokeWidth="1"
          strokeDasharray="2 5"
        />
      </svg>

      {/* Expanding ping wave when live */}
      {active && !reduce && (
        <motion.svg
          viewBox="0 0 144 144"
          aria-hidden="true"
          className="absolute inset-0 h-full w-full"
          initial={{ scale: 0.86, opacity: 0.4 }}
          animate={{ scale: 1.28, opacity: 0 }}
          transition={{
            duration: 2.4,
            ease: [...motionTokens.ease.enter],
            repeat: Number.POSITIVE_INFINITY,
          }}
        >
          <circle cx="72" cy="72" r="36" fill="none" stroke={palette.primary} strokeWidth="1.25" />
        </motion.svg>
      )}

      {/* Outer dual sweeping telemetry arcs */}
      <motion.svg
        viewBox="0 0 144 144"
        aria-hidden="true"
        className="absolute inset-0 h-full w-full"
        animate={active && !reduce ? { rotate: 360 } : { rotate: active ? 0 : -35 }}
        transition={
          active && !reduce
            ? { duration: 3.8, ease: 'linear', repeat: Number.POSITIVE_INFINITY }
            : motionTokens.spring.smooth
        }
      >
        <circle
          cx="72"
          cy="72"
          r="52"
          fill="none"
          stroke={palette.primary}
          strokeWidth="2"
          strokeLinecap="round"
          strokeDasharray="68 95.36"
        />
      </motion.svg>

      {/* Inner counter-rotating orbit with signal nodes */}
      <motion.svg
        viewBox="0 0 144 144"
        aria-hidden="true"
        className="absolute inset-0 h-full w-full"
        animate={active && !reduce ? { rotate: -360 } : { rotate: 0 }}
        transition={
          active && !reduce
            ? { duration: 6.4, ease: 'linear', repeat: Number.POSITIVE_INFINITY }
            : motionTokens.spring.smooth
        }
      >
        <circle
          cx="72"
          cy="72"
          r="42"
          fill="none"
          stroke={palette.secondary}
          strokeOpacity="0.45"
          strokeWidth="1.25"
          strokeLinecap="round"
          strokeDasharray="28 103.95"
        />
        <circle cx="72" cy="30" r="5" fill={palette.primary} fillOpacity="0.18" />
        <circle cx="72" cy="30" r="2.25" fill={palette.primary} />
        <circle cx="72" cy="114" r="4.5" fill={palette.secondary} fillOpacity="0.14" />
        <circle cx="72" cy="114" r="1.75" fill={palette.secondary} />
      </motion.svg>

      {/* Central medallion with instant inline Viorka emblem */}
      <div className="absolute inset-0 grid place-items-center">
        <motion.div
          className="grid size-16 place-items-center rounded-full border border-border bg-surface"
          animate={active && !reduce ? { scale: [1, 1.04, 1] } : { scale: 1 }}
          transition={
            active && !reduce
              ? {
                  duration: 2.4,
                  ease: [...motionTokens.ease.inOut],
                  repeat: Number.POSITIVE_INFINITY,
                }
              : motionTokens.spring.smooth
          }
        >
          <ViorkaMark tone={tone} />
        </motion.div>
      </div>
    </div>
  );
}

function KineticRail({ active, reduce }: { active: boolean; reduce: boolean }) {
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

function ActivityMeter({ reduce }: { reduce: boolean }) {
  return (
    <span className="flex h-3.5 items-end gap-1" aria-hidden="true">
      {EQUALIZER_BARS.map((bar) => (
        <motion.span
          key={bar.id}
          className="h-full w-0.5 rounded-(--radius-pill) bg-accent"
          style={{ transformOrigin: 'bottom' }}
          animate={reduce ? { scaleY: bar.rest } : { scaleY: [...bar.frames] }}
          transition={
            reduce
              ? { duration: 0 }
              : {
                  duration: 1.35,
                  delay: bar.delay,
                  ease: [...motionTokens.ease.inOut],
                  repeat: Number.POSITIVE_INFINITY,
                }
          }
        />
      ))}
    </span>
  );
}

function RouteStatus({
  title,
  message,
  tone,
  badgeLabel,
  active,
  actionLabel,
  retry,
  checking = false,
}: {
  title: string;
  message: string;
  tone: FeedbackTone;
  badgeLabel: string;
  active: boolean;
  actionLabel?: string;
  retry?: () => void;
  checking?: boolean;
}) {
  const reduce = useReducedMotion() ?? false;

  return (
    <main className="relative isolate grid min-h-svh place-items-center overflow-hidden bg-background bg-(image:--workspace-wash) p-4 font-ui text-foreground sm:p-6">
      <BackdropField />
      <motion.section
        aria-busy={active}
        aria-labelledby="route-status-title"
        className="relative w-full max-w-96 overflow-hidden rounded-(--radius-panel) border border-border bg-surface shadow-(--shadow-floating)"
        initial={reduce ? false : { opacity: 0, y: 8, scale: 0.985 }}
        animate={{ opacity: 1, y: 0, scale: 1 }}
        transition={reduce ? { duration: 0 } : motionTokens.spring.smooth}
      >
        <div className="relative bg-surface-muted/40 px-6 pt-5 pb-6 sm:px-7">
          <div className="flex items-center justify-between gap-3">
            <div className="flex min-w-0 items-baseline gap-2">
              <span className="font-title text-(length:--text-base) font-medium tracking-(--tracking-display) text-foreground">
                Viorka
              </span>
              <span className="text-(length:--text-xs) text-text-muted tabular-nums">
                v{version}
              </span>
            </div>
            <Badge tone={tone} dot pill size="sm">
              {badgeLabel}
            </Badge>
          </div>

          <div className="mt-5">
            <OrbitalEmblem tone={tone} active={active} reduce={reduce} />
          </div>
        </div>

        <KineticRail active={active} reduce={reduce} />

        <div className="px-6 py-6 text-center sm:px-7">
          <h1
            id="route-status-title"
            className="m-0 font-title text-(length:--text-xl) leading-(--leading-display) font-medium tracking-(--tracking-display) text-foreground"
          >
            {title}
          </h1>
          <p
            role="status"
            aria-live="polite"
            className="mt-2 text-(length:--text-sm) leading-(--leading-body) wrap-anywhere text-text-secondary"
          >
            {message}
          </p>

          {retry ? (
            <div className="mt-6">
              <Button variant="primary" loading={checking} onClick={retry} className="w-full">
                <RotateCw size={16} aria-hidden="true" />
                {actionLabel}
              </Button>
            </div>
          ) : (
            <div className="mt-6 flex items-center justify-between gap-3 rounded-(--radius-control) border border-border-subtle bg-surface-muted/55 px-3.5 py-2.5 text-(length:--text-xs) text-text-muted">
              <span className="flex min-w-0 items-center gap-2">
                <span className="size-1.5 shrink-0 rounded-full bg-accent" aria-hidden="true" />
                <span className="truncate">正在准备控制台视图</span>
              </span>
              <ActivityMeter reduce={reduce} />
            </div>
          )}
        </div>
      </motion.section>
    </main>
  );
}

export function RouteError() {
  const error = useRouteError();
  const revalidator = useRevalidator();
  const [, reportError] = useToastFeedback('error');
  useEffect(() => {
    reportError(error instanceof ApiError ? error.message : '页面未能正常显示，请重新加载。');
  }, [error, reportError]);
  if (!(error instanceof ApiError)) {
    return (
      <RouteStatus
        title="页面加载失败"
        message="请重新加载当前页面。"
        tone="danger"
        badgeLabel="加载失败"
        active={false}
        actionLabel="重新加载页面"
        retry={() => window.location.reload()}
      />
    );
  }
  const checking = revalidator.state === 'loading';
  return (
    <RouteStatus
      title="登录状态"
      message={checking ? '正在检查当前会话…' : '暂时无法确认当前会话，请重试。'}
      tone={checking ? 'info' : 'warning'}
      badgeLabel={checking ? '校验会话' : '连接中断'}
      active={checking}
      actionLabel="重新连接"
      checking={checking}
      retry={() => revalidator.revalidate()}
    />
  );
}

export function RoutePending() {
  return (
    <RouteStatus
      title="页面加载中"
      message="正在加载当前页面…"
      tone="info"
      badgeLabel="初始化中"
      active
    />
  );
}

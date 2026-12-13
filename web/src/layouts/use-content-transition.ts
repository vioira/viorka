import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { useLocation, useNavigation } from 'react-router';
import { motionTokens } from '@/components/arc/lib/motion-tokens';

// Nested route tabs share a surface. Editors and details have their own breadcrumb.
function surface(path: string) {
  return path
    .replace(/^\/(proxy|operations|subscriptions)(?:\/[^/]+)?\/?$/, '/$1')
    .replace(/\/$/, '');
}

export function contentTransition(from: string, to: string) {
  const previous = surface(from);
  const next = surface(to);
  if (previous === next) return;
  const detail = /^\/nodes\/(?!public-status$)[^/]+$/;
  if (previous === '/nodes' && detail.test(next)) return 6;
  if (detail.test(previous) && next === '/nodes') return -6;
  return 0;
}

export function useContentTransition() {
  const { pathname } = useLocation();
  const navigation = useNavigation();
  const target = navigation.location?.pathname;
  const [delayed, setDelayed] = useState<string>();
  const content = useRef<HTMLDivElement>(null);
  const previous = useRef(pathname);

  useEffect(() => {
    if (!target || target === pathname) return;
    const timer = window.setTimeout(() => setDelayed(target), motionTokens.duration.instant * 1000);
    return () => {
      window.clearTimeout(timer);
      setDelayed(undefined);
    };
  }, [target, pathname]);

  useLayoutEffect(() => {
    const x = contentTransition(previous.current, pathname);
    previous.current = pathname;
    const element = content.current;
    if (x === undefined || !element?.animate) return;
    const reduced = window.matchMedia('(prefers-reduced-motion: reduce)');
    if (reduced.matches) return;
    const animation = element.animate(
      [
        { opacity: 0.86, ...(x && { transform: `translateX(${x}px)` }) },
        { opacity: 1, ...(x && { transform: 'none' }) },
      ],
      {
        duration: motionTokens.duration.fast * 1000,
        easing: `cubic-bezier(${motionTokens.ease.enter.join(',')})`,
      },
    );
    const cancel = () => animation.cancel();
    reduced.addEventListener('change', cancel);
    return () => {
      reduced.removeEventListener('change', cancel);
      cancel();
    };
  }, [pathname]);

  return { content, busy: !!target && target === delayed };
}

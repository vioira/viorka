import { useContext, useEffectEvent, useLayoutEffect } from 'react';
import { type Listener, RealtimeContext, RealtimeSubscribeContext } from './realtime-context';

const serviceEvents = ['engines', 'recovery'];
const memberEvents = [...serviceEvents, 'tasks'];
const recoveryEvents = ['recovery'];

// Register before the first read, cancel pending work when hidden, and
// catch up once after registering again. Ready is handled by SessionSnapshots
// for cached lists. The subscription badge keeps its own recovery patch logic.
function useVisibleChanges(
  kinds: string[],
  active: boolean,
  refresh: () => void,
  onEvent?: Listener,
) {
  const subscribe = useContext(RealtimeSubscribeContext);
  const { enabled, initialized } = useContext(RealtimeContext);
  const listen = active && (enabled || !initialized);
  const handle = useEffectEvent((event: Parameters<Listener>[0]) => onEvent?.(event));
  const patch = !!onEvent;
  useLayoutEffect(() => {
    if (!listen) return;
    let remove: (() => void) | undefined;
    let timer: ReturnType<typeof setTimeout> | undefined;
    const stop = () => {
      remove?.();
      remove = undefined;
      clearTimeout(timer);
      timer = undefined;
    };
    const start = () => {
      remove = subscribe(
        (event) => {
          if (patch) return handle(event);
          if (event.type !== 'change' || !kinds.includes(event.change.kind) || timer) return;
          timer = setTimeout(() => {
            timer = undefined;
            refresh();
          }, 150);
        },
        kinds.map((kind) => ({ kind, all: true })),
      );
    };
    const visibility = () => {
      stop();
      if (!document.hidden) {
        start();
        refresh();
      }
    };
    if (!document.hidden) start();
    document.addEventListener('visibilitychange', visibility);
    return () => {
      stop();
      document.removeEventListener('visibilitychange', visibility);
    };
  }, [listen, subscribe, refresh, kinds, patch]);
}

export function useListChanges(refresh: () => void, active = true, includeTasks = false) {
  useVisibleChanges(includeTasks ? memberEvents : serviceEvents, active, refresh);
}

export function useRecoveryChanges(active: boolean, refresh: () => void, onEvent: Listener) {
  useVisibleChanges(recoveryEvents, active, refresh, onEvent);
}

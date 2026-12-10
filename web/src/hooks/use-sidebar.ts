import { useCallback, useSyncExternalStore } from 'react';

const SIDEBAR_STORAGE_KEY = 'viorka.sidebar';
const SIDEBAR_EVENT = 'viorka:sidebar-change';

function subscribeSidebar(onChange: () => void) {
  const onStorage = (event: StorageEvent) => {
    if (event.key === null || event.key === SIDEBAR_STORAGE_KEY) onChange();
  };
  window.addEventListener(SIDEBAR_EVENT, onChange);
  window.addEventListener('storage', onStorage);
  return () => {
    window.removeEventListener(SIDEBAR_EVENT, onChange);
    window.removeEventListener('storage', onStorage);
  };
}

function getSidebarSnapshot(): boolean {
  try {
    return localStorage.getItem(SIDEBAR_STORAGE_KEY) === 'expanded';
  } catch {
    return false;
  }
}

/** Persists desktop sidebar expanded/collapsed state in localStorage without SSR mismatch. */
export function useSidebarExpanded() {
  const expanded = useSyncExternalStore(subscribeSidebar, getSidebarSnapshot, () => false);

  const setExpanded = useCallback((next: boolean) => {
    try {
      localStorage.setItem(SIDEBAR_STORAGE_KEY, next ? 'expanded' : 'collapsed');
    } catch {
      // 浏览器禁用本地存储时，当前会话仍允许切换。
    }
    window.dispatchEvent(new Event(SIDEBAR_EVENT));
  }, []);

  const toggle = useCallback(() => {
    setExpanded(!getSidebarSnapshot());
  }, [setExpanded]);

  return { expanded, setExpanded, toggle };
}

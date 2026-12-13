import { createContext, type ReactNode, useContext, useLayoutEffect, useMemo } from 'react';
import { useBrowserSocket } from './realtime';
import { SessionSnapshots } from './session-snapshots';

const Context = createContext<SessionSnapshots | null>(null);

export function SessionSnapshotsProvider({ children }: { children: ReactNode }) {
  const socket = useBrowserSocket();
  const snapshots = useMemo(() => {
    void socket;
    return new SessionSnapshots();
  }, [socket]);
  useLayoutEffect(() => snapshots.listen(socket), [snapshots, socket]);
  return <Context.Provider value={snapshots}>{children}</Context.Provider>;
}

export function useSessionSnapshots() {
  const snapshots = useContext(Context);
  if (!snapshots) throw new Error('页面快照仅用于已登录的控制台');
  return snapshots;
}

export function useNodeSnapshots() {
  return useSessionSnapshots().nodes;
}

import { createContext, type ReactNode, useContext, useLayoutEffect, useState } from 'react';
import { onApiWrite } from '@/api/client';
import { NodeSnapshots } from './node-snapshots';
import { useBrowserSocket } from './realtime';

const Context = createContext<NodeSnapshots | null>(null);

export function NodeSnapshotsProvider({ children }: { children: ReactNode }) {
  const [snapshots] = useState(() => new NodeSnapshots());
  const socket = useBrowserSocket();
  useLayoutEffect(() => {
    const unsubscribe = onApiWrite(snapshots.afterWrite);
    let ready = false;
    const disconnect = socket.subscribe((frame) => {
      // The server also sends ready after permission changes or a queue reset.
      if (frame.event === 'closed' || (frame.event === 'ready' && ready)) snapshots.clear();
      if (frame.event === 'ready') ready = true;
    });
    return () => {
      unsubscribe();
      disconnect();
      snapshots.clear();
    };
  }, [snapshots, socket]);
  return <Context.Provider value={snapshots}>{children}</Context.Provider>;
}

export function useNodeSnapshots() {
  const snapshots = useContext(Context);
  if (!snapshots) throw new Error('节点快照仅用于已登录的控制台');
  return snapshots;
}

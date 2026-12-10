import { createContext, useContext, useEffect } from 'react';

export interface DocumentTitleContextValue {
  setOverride: (key: string, parts: string[] | null) => void;
}

export const DocumentTitleContext = createContext<DocumentTitleContextValue>({
  setOverride: () => {},
});

/** Overrides document.title segments (`[...parts, panelName]`) while this route is active. */
export function useDocumentTitle(parts: string[] | null | undefined, routeKey?: string) {
  const { setOverride } = useContext(DocumentTitleContext);
  const serialized = parts ? parts.join('\u0000') : null;
  useEffect(() => {
    if (serialized === null) return;
    const key = routeKey ?? (typeof window !== 'undefined' ? window.location.pathname : '');
    setOverride(key, serialized ? serialized.split('\u0000') : []);
    return () => setOverride(key, null);
  }, [serialized, routeKey, setOverride]);
}

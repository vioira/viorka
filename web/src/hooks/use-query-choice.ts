import { useCallback, useEffect, useState } from 'react';
import { useLocation, useSearchParams } from 'react-router';

export function queryChoice<const T extends string>(
  value: string | null,
  fallback: T,
  options: readonly T[],
): T {
  return options.find((choice) => choice === value) ?? fallback;
}

export function useQueryChoice<const T extends string>(
  key: string,
  fallback: T,
  options: readonly T[],
  resetKeys: readonly string[] = [],
) {
  const [params, setParams] = useSearchParams();
  const { state } = useLocation();
  const value = queryChoice(params.get(key), fallback, options);
  function select(next: T) {
    const updated = new URLSearchParams(params);
    if (next === fallback) updated.delete(key);
    else updated.set(key, next);
    for (const reset of resetKeys) updated.delete(reset);
    if (updated.toString() !== params.toString()) {
      setParams(updated, { replace: true, preventScrollReset: true, state });
    }
  }
  return [value, select] as const;
}

/** Syncs a text search input to URLSearchParams with debounce and external-back navigation tracking. */
export function useDebouncedSearchParam(
  key = 'q',
  debounceMs = 200,
  resetKeys: readonly string[] = [],
) {
  const [params, setParams] = useSearchParams();
  const urlValue = params.get(key) ?? '';
  const { state } = useLocation();
  const [draft, setDraft] = useState<{ source: string; value: string } | null>(null);
  const resetKeySignature = resetKeys.join('\u0000');
  const value = draft?.source === urlValue ? draft.value : urlValue;

  useEffect(() => {
    if (!draft) return;
    if (draft.source !== urlValue || draft.value === urlValue) {
      setDraft(null);
      return;
    }
    const timer = window.setTimeout(
      () => {
        const updated = new URLSearchParams(params);
        if (draft.value.trim()) updated.set(key, draft.value);
        else updated.delete(key);
        for (const reset of resetKeySignature.split('\u0000')) {
          if (reset) updated.delete(reset);
        }
        if (updated.toString() !== params.toString())
          setParams(updated, { replace: true, preventScrollReset: true, state });
        else setDraft(null);
      },
      draft.value ? debounceMs : 0,
    );
    return () => window.clearTimeout(timer);
  }, [debounceMs, draft, key, params, resetKeySignature, setParams, state, urlValue]);

  const setSearch = useCallback(
    (next: string) => setDraft({ source: urlValue, value: next }),
    [urlValue],
  );

  // A parent clearing several filters owns the URL write. Discard any queued
  // search without scheduling a second navigation from the old parameters.
  const discardDraft = useCallback(() => setDraft(null), []);
  return [value, setSearch, urlValue, discardDraft] as const;
}

export function patchQuery(params: URLSearchParams, changes: Record<string, string | null>) {
  const next = new URLSearchParams(params);
  for (const [key, value] of Object.entries(changes)) {
    if (value === null || value === '') next.delete(key);
    else next.set(key, value);
  }
  return next;
}

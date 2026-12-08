import { useSearchParams } from 'react-router';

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
) {
  const [params, setParams] = useSearchParams();
  const value = queryChoice(params.get(key), fallback, options);
  function select(next: T) {
    const updated = new URLSearchParams(params);
    if (next === fallback) updated.delete(key);
    else updated.set(key, next);
    void setParams(updated, { replace: true, preventScrollReset: true });
  }
  return [value, select] as const;
}

export function patchQuery(params: URLSearchParams, changes: Record<string, string | null>) {
  const next = new URLSearchParams(params);
  for (const [key, value] of Object.entries(changes)) {
    if (value === null || value === '') next.delete(key);
    else next.set(key, value);
  }
  return next;
}

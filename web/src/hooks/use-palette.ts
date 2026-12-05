import { useSyncExternalStore } from 'react';

export const PALETTES = [
  { value: 'emerald-pulse', label: '翠脉新生', swatch: 'bg-(--palette-emerald-pulse)' },
  { value: 'cobalt-control', label: '钴蓝智控', swatch: 'bg-(--palette-cobalt-control)' },
  { value: 'iris-nebula', label: '鸢尾星云', swatch: 'bg-(--palette-iris-nebula)' },
  { value: 'nordic-slate', label: '北欧岩灰', swatch: 'bg-(--palette-nordic-slate)' },
] as const;

const changeEvent = 'viorka:palette-change';
const defaultPalette = PALETTES[0];

function subscribe(onChange: () => void) {
  window.addEventListener(changeEvent, onChange);
  return () => window.removeEventListener(changeEvent, onChange);
}

function getPalette() {
  return (
    PALETTES.find(({ value }) => value === document.documentElement.dataset.palette) ??
    defaultPalette
  );
}

function selectPalette(value: string) {
  const next = PALETTES.find((item) => item.value === value);
  if (!next) return;
  document.documentElement.dataset.palette = next.value;
  try {
    // biome-ignore lint/style/noRestrictedGlobals: the palette is a display preference.
    localStorage.setItem('viorka.palette', next.value);
  } catch {
    // 存储不可用时，本次访问仍保留选择。
  }
  window.dispatchEvent(new Event(changeEvent));
}

export function usePalette() {
  return {
    palette: useSyncExternalStore(subscribe, getPalette, () => defaultPalette),
    selectPalette,
  };
}

import { createContext, useContext } from "react";

export const LayerContext = createContext<{ depth: number; register: () => () => void } | null>(null);

// Portals leave the parent dialog's stacking context. Its next two layers
// belong to the nested overlay and panel, including mobile picker drawers.
export function useDialogLayer() {
  const parent = useContext(LayerContext);
  const depth = parent ? parent.depth + 1 : 0;
  const overlay = 50 + depth * 2;
  return { parent, depth, overlay, panel: overlay + 1 };
}

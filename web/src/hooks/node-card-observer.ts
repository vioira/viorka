import { createContext, type RefCallback } from 'react';

export const NodeCardObserver = createContext<RefCallback<HTMLElement> | undefined>(undefined);

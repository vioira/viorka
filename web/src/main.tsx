import React from 'react';
import ReactDOM from 'react-dom/client';
import { ToastStack, ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import App from './App';
// biome-ignore lint/style/noRestrictedImports: Shared application stylesheet entry.
import '@/assets/styles/index.css';
// biome-ignore lint/style/noRestrictedImports: Shared application stylesheet entry.
import '@/components/arc/foundation.css';
// biome-ignore lint/style/noRestrictedImports: Shared application stylesheet entry.
import '@/assets/styles/theme.css';

const root = document.getElementById('root');
if (!root) throw new Error('Missing #root mount element');
ReactDOM.createRoot(root).render(
  <React.StrictMode>
    <ToastStackProvider>
      <App />
      <ToastStack
        label="消息提示"
        className="max-lg:bottom-[calc(max(var(--mobile-dock-offset,0px),env(safe-area-inset-bottom,0px))+var(--space-4))]!"
      />
    </ToastStackProvider>
  </React.StrictMode>,
);

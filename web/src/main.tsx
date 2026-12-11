import { DismissableLayerBranch } from '@radix-ui/react-dismissable-layer';
import React from 'react';
import ReactDOM from 'react-dom/client';
import { ToastStack, ToastStackProvider } from '@/components/arc/toast-stack/toast-stack';
import { TooltipProvider } from '@/components/arc/tooltip/tooltip';
import AccessGate from './views/access-verification';
import '@/assets/styles/index.css';
import '@/components/arc/foundation.css';
import '@/assets/styles/theme.css';

const root = document.getElementById('root');
if (!root) throw new Error('Missing #root mount element');
ReactDOM.createRoot(root).render(
  <React.StrictMode>
    <TooltipProvider>
      <ToastStackProvider>
        <AccessGate />
        <DismissableLayerBranch>
          <ToastStack label="消息提示" position="top-center" />
        </DismissableLayerBranch>
      </ToastStackProvider>
    </TooltipProvider>
  </React.StrictMode>,
);

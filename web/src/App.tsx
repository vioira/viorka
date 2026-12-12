import { RouterProvider } from 'react-router';
import { useMobileFieldVisibility } from '@/hooks/use-mobile-viewport';
import { router } from '@/router';

export default function App() {
  useMobileFieldVisibility();
  return <RouterProvider router={router} />;
}

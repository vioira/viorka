import { type ComponentProps, lazy, Suspense } from 'react';

const QRCodeImpl = lazy(() => import('react-qr-code'));

export type LazyQRCodeProps = ComponentProps<typeof QRCodeImpl>;

export default function LazyQRCode({ size = 160, ...props }: LazyQRCodeProps) {
  return (
    <Suspense
      fallback={
        <div
          aria-hidden="true"
          className="animate-pulse rounded-sm bg-(--skeleton-fill)"
          style={{ width: size, height: size }}
        />
      }
    >
      <QRCodeImpl size={size} {...props} />
    </Suspense>
  );
}

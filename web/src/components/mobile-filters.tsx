import { SlidersHorizontal } from 'lucide-react';
import type { ComponentProps, ReactNode } from 'react';
import { Button } from '@/components/arc/button/button';
import { Drawer, DrawerClose, DrawerContent, DrawerTrigger } from '@/components/arc/drawer/drawer';
import { SearchField } from '@/components/arc/search-field/search-field';
import { useMobileViewport } from '@/hooks/use-mobile-viewport';

// List filters already update as the user types. The keyboard's Search action reveals the results.
export function FilterSearch({
  compactPlaceholder,
  placeholder,
  ...props
}: Omit<ComponentProps<typeof SearchField>, 'onKeyDown'> & { compactPlaceholder?: string }) {
  const compact = useMobileViewport() && compactPlaceholder;
  return (
    <SearchField
      {...props}
      placeholder={compact || placeholder}
      aria-description={compact && placeholder !== props.label ? placeholder : undefined}
      enterKeyHint="search"
      onKeyDown={(event) => {
        if (
          event.key !== 'Enter' ||
          event.nativeEvent.isComposing ||
          event.nativeEvent.keyCode === 229
        )
          return;
        // A local filter can sit inside a settings form. Searching must never save that form.
        if (event.currentTarget.form) event.preventDefault();
        if (window.matchMedia('(pointer: coarse)').matches) event.currentTarget.blur();
      }}
    />
  );
}

// Keep a single set of controlled fields. Changes apply immediately, just as on desktop.
export function MobileFilters({
  title,
  count,
  onReset,
  children,
}: {
  title: string;
  count: number;
  onReset: () => void;
  children: (inDrawer: boolean) => ReactNode;
}) {
  const mobile = useMobileViewport();
  if (!mobile) return children(false);
  return (
    <Drawer>
      <DrawerTrigger asChild>
        <Button
          type="button"
          variant="secondary"
          className="shrink-0 tabular-nums"
          aria-label={count ? `${title}，已选 ${count} 项` : title}
        >
          <SlidersHorizontal size={16} aria-hidden="true" />
          筛选{count > 0 && <span className="text-(--accent-strong)">{count}</span>}
        </Button>
      </DrawerTrigger>
      <DrawerContent
        title={title}
        side="bottom"
        footer={
          <div className="grid grid-cols-2 gap-2">
            <Button type="button" variant="secondary" disabled={!count} onClick={onReset}>
              重置条件
            </Button>
            <DrawerClose asChild>
              <Button type="button">完成</Button>
            </DrawerClose>
          </div>
        }
      >
        <div className="grid min-w-0 gap-4">{children(true)}</div>
      </DrawerContent>
    </Drawer>
  );
}

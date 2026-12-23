// Keep the first snapshot and its placeholders on the same responsive grid.
export const overviewLayout = 'space-y-3 sm:space-y-4';
export const summaryCard =
  'relative min-w-0 min-h-[100px] sm:min-h-28 flex flex-col justify-between gap-2 rounded-(--radius-surface) border border-border bg-surface p-3 sm:p-4 tabular-nums';
export const summaryValue =
  'text-(length:--text-lg) leading-tight @min-[8rem]:text-(length:--text-xl) @min-[10rem]:text-(length:--text-2xl)';
// The hover surface fits the heading, with a larger transparent touch target.
export const summaryActionButton =
  'size-5! min-h-0! rounded-full! p-0! after:absolute after:size-10';

// Only the available card width determines the number of rows. Live values
// and the grade can change without moving the rest of the page.
export const bandwidthValue =
  'whitespace-nowrap text-(length:--text-xl) font-medium leading-tight @min-[9rem]:text-(length:--text-2xl)';
export const bandwidthRates = 'grid gap-x-2 gap-y-1 @min-[11.5rem]:grid-cols-2 @min-[18rem]:w-48';

export function summaryGrid(showBilling: boolean) {
  return `grid gap-2.5 sm:gap-3 grid-cols-2 ${showBilling ? 'lg:grid-cols-4' : 'sm:grid-cols-3 max-sm:[&>article:last-child]:col-span-2'}`;
}

export const filterToolbar =
  'flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center sm:justify-between';
export const countryBar =
  'flex flex-wrap items-center gap-1 rounded-(--radius-control) border border-border bg-surface p-1 sm:gap-1.5 sm:px-2 sm:py-1.5';
export const nodeGrid = 'grid gap-2 sm:grid-cols-1 md:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4';
export const nodeCard =
  'flex min-w-0 flex-col gap-3 rounded-(--radius-surface) border p-4 text-(length:--text-sm) tabular-nums';
export const resourceGrid = 'grid grid-cols-2 gap-x-3 sm:gap-x-5 gap-y-3.5';
export const trafficGrid =
  'grid grid-cols-2 gap-x-3 sm:gap-x-5 gap-y-2 border-t border-border pt-3 text-(length:--text-xs)';

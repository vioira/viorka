import { Check, Palette } from 'lucide-react';
import { useId, useRef, useState } from 'react';
import { Popover, PopoverContent, PopoverTrigger } from '@/components/arc/popover/popover';
import { ThemeSwitch } from '@/components/arc/theme-switch/theme-switch';
import { ToolbarIconButton } from '@/components/arc/toolbar-icon-button/toolbar-icon-button';
import { PALETTES, usePalette } from '@/hooks/use-palette';
import { useTheme } from '@/hooks/use-theme';

export default function AppearanceSwitch({
  hidePaletteOnMobile = false,
}: {
  hidePaletteOnMobile?: boolean;
}) {
  const groupName = useId();
  const [open, setOpen] = useState(false);
  const contentRef = useRef<HTMLDivElement>(null);
  const { dark, toggleTheme } = useTheme();
  const { palette, selectPalette } = usePalette();

  return (
    <div className="flex shrink-0 items-center gap-2">
      <Popover open={open} onOpenChange={setOpen}>
        <PopoverTrigger asChild>
          <ToolbarIconButton
            className={hidePaletteOnMobile ? 'max-lg:hidden' : undefined}
            aria-label={`切换主题色，当前为${palette.label}`}
            title="切换主题色"
          >
            <Palette size={16} strokeWidth={1.75} aria-hidden="true" />
          </ToolbarIconButton>
        </PopoverTrigger>
        <PopoverContent
          ref={contentRef}
          align="end"
          className="w-56"
          aria-label="切换主题色"
          onOpenAutoFocus={(event) => {
            const selected = contentRef.current?.querySelector<HTMLInputElement>('input:checked');
            if (selected) {
              event.preventDefault();
              selected.focus();
            }
          }}
        >
          <fieldset className="m-0 grid min-w-0 gap-1 border-0 p-0">
            <legend className="mb-2 px-2 text-(length:--text-sm) font-medium">主题色</legend>
            {PALETTES.map((item) => (
              <label
                key={item.value}
                className="relative flex min-h-11 cursor-pointer items-center gap-3 rounded-(--radius-control) px-2 text-(length:--text-sm) hover:bg-(--surface-muted) has-checked:bg-(--surface-muted)"
              >
                <input
                  type="radio"
                  name={groupName}
                  value={item.value}
                  checked={palette.value === item.value}
                  className="absolute inset-0 size-full cursor-pointer appearance-none rounded-[inherit]"
                  onChange={() => selectPalette(item.value)}
                  onClick={(event) => {
                    if (event.detail > 0) setOpen(false);
                  }}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter' || event.key === ' ') {
                      event.preventDefault();
                      selectPalette(item.value);
                      setOpen(false);
                    }
                  }}
                />
                <span
                  aria-hidden="true"
                  className={`size-5 shrink-0 rounded-full border border-border ${item.swatch}`}
                />
                <span className="flex-1">{item.label}</span>
                {palette.value === item.value && <Check size={16} aria-hidden="true" />}
              </label>
            ))}
          </fieldset>
        </PopoverContent>
      </Popover>
      <ThemeSwitch
        theme={dark ? 'dark' : 'light'}
        variant="reveal"
        iconOnly
        label={dark ? '切换到浅色主题' : '切换到深色主题'}
        onThemeChange={toggleTheme}
      />
    </div>
  );
}

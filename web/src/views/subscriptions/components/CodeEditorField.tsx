import { forwardRef, type KeyboardEvent, type ReactNode, useId, useMemo, useRef } from 'react';

export interface CodeEditorFieldProps {
  label: string;
  action?: ReactNode;
  value: string;
  onValueChange: (value: string) => void;
  rows?: number;
  maxLength?: number;
  placeholder?: string;
  describedBy?: string;
  disabled?: boolean;
  readOnly?: boolean;
  error?: string;
}

const INDENT = '  ';

/** Monospace code textarea with synchronized line-number gutter and Tab / Shift+Tab indentation. */
export const CodeEditorField = forwardRef<HTMLTextAreaElement, CodeEditorFieldProps>(
  function CodeEditorField(
    {
      label,
      action,
      value,
      onValueChange,
      rows = 22,
      maxLength,
      placeholder,
      describedBy,
      disabled = false,
      readOnly = false,
      error,
    },
    forwardedRef,
  ) {
    const controlId = useId();
    const releaseTab = useRef(false);
    const hintId = `${controlId}-keys`;
    const errorId = error ? `${controlId}-error` : undefined;
    const gutterRef = useRef<HTMLDivElement>(null);
    const localRef = useRef<HTMLTextAreaElement | null>(null);

    const setRef = (node: HTMLTextAreaElement | null) => {
      localRef.current = node;
      if (typeof forwardedRef === 'function') forwardedRef(node);
      else if (forwardedRef) forwardedRef.current = node;
    };

    const lineCount = useMemo(() => {
      let count = 1;
      for (let i = 0; i < value.length; i++) {
        if (value.charCodeAt(i) === 10) count++;
      }
      return Math.max(1, count);
    }, [value]);

    const lineNumbers = useMemo(
      () => Array.from({ length: lineCount }, (_, index) => index + 1),
      [lineCount],
    );

    const syncScroll = () => {
      if (gutterRef.current && localRef.current) {
        gutterRef.current.scrollTop = localRef.current.scrollTop;
      }
    };

    const handleKeyDown = (event: KeyboardEvent<HTMLTextAreaElement>) => {
      if (event.nativeEvent.isComposing || event.keyCode === 229) return;
      if (event.key === 'Escape') {
        releaseTab.current = true;
        return;
      }
      if (event.key === 'Shift') return;
      if (releaseTab.current) {
        releaseTab.current = false;
        if (event.key === 'Tab') return;
      }
      if (
        event.key !== 'Tab' ||
        disabled ||
        readOnly ||
        event.ctrlKey ||
        event.metaKey ||
        event.altKey
      )
        return;
      event.preventDefault();

      const el = event.currentTarget;
      const start = el.selectionStart ?? 0;
      const end = el.selectionEnd ?? 0;

      if (!event.shiftKey && start === end) {
        if (maxLength && el.value.length + INDENT.length > maxLength) return;
        el.setRangeText(INDENT, start, end, 'end');
        onValueChange(el.value);
        return;
      }

      const text = el.value;
      const lineStart = start === 0 ? 0 : text.lastIndexOf('\n', start - 1) + 1;
      const lineEndIndex = text.indexOf('\n', end > start ? end - 1 : end);
      const blockEnd = lineEndIndex === -1 ? text.length : lineEndIndex;
      const slice = text.slice(lineStart, blockEnd);
      const lines = slice.split('\n');

      let firstDelta = 0;
      let totalDelta = 0;

      const updatedLines = lines.map((line, index) => {
        if (!event.shiftKey) {
          if (index === 0) firstDelta = INDENT.length;
          totalDelta += INDENT.length;
          return `${INDENT}${line}`;
        }
        let remove = 0;
        if (line.startsWith(INDENT)) remove = INDENT.length;
        else if (line.startsWith('\t') || line.startsWith(' ')) remove = 1;
        if (index === 0) firstDelta = -remove;
        totalDelta -= remove;
        return line.slice(remove);
      });

      const replacement = updatedLines.join('\n');
      if (maxLength && text.length - slice.length + replacement.length > maxLength) return;

      el.setRangeText(replacement, lineStart, blockEnd, 'preserve');
      const nextStart = Math.max(lineStart, start + firstDelta);
      const nextEnd = Math.max(nextStart, end + totalDelta);
      onValueChange(el.value);
      window.requestAnimationFrame(() => {
        el.setSelectionRange(nextStart, nextEnd);
      });
    };

    return (
      <div className="min-w-0 space-y-2">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <label
            htmlFor={controlId}
            className="text-(length:--text-sm) font-medium text-(--input-label-foreground,var(--text-muted))"
          >
            {label}
          </label>
          <span id={hintId} className="text-(length:--text-xs) text-text-secondary tabular-nums">
            {lineCount} 行
            <span className="max-sm:sr-only">
              。Tab 缩进，Shift+Tab 反缩进，Esc 后按 Tab 或 Shift+Tab 离开。
            </span>
          </span>
          {action}
        </div>
        <div
          className={`flex min-w-0 overflow-hidden rounded-(--radius-control) border-[1px] bg-(--input-background,var(--surface)) transition-colors focus-within:border-accent ${
            error ? 'border-danger' : 'border-(--input-border,var(--border))'
          } ${disabled ? 'cursor-not-allowed opacity-50 bg-surface-muted' : ''}`}
          style={{ maxHeight: `min(calc(${rows} * 1.5rem + 1.25rem), max(9rem, 100dvh - 12rem))` }}
        >
          <div
            ref={gutterRef}
            aria-hidden="true"
            className="w-11 shrink-0 select-none overflow-hidden border-r-[1px] border-border-subtle bg-surface-muted/40 py-2.5 pr-2 text-right font-mono text-(length:--text-xs) leading-6 text-text-muted tabular-nums"
          >
            {lineNumbers.map((line) => (
              <div key={line} className="h-6">
                {line}
              </div>
            ))}
          </div>
          <textarea
            ref={setRef}
            id={controlId}
            rows={rows}
            value={value}
            maxLength={maxLength}
            placeholder={placeholder}
            disabled={disabled}
            readOnly={readOnly}
            spellCheck={false}
            wrap="off"
            aria-invalid={error ? true : undefined}
            aria-describedby={[describedBy, hintId, errorId].filter(Boolean).join(' ') || undefined}
            onBlur={() => {
              releaseTab.current = false;
            }}
            onScroll={syncScroll}
            onKeyDown={handleKeyDown}
            onChange={(event) => onValueChange(event.target.value)}
            className="min-h-0 min-w-0 flex-1 resize-none overflow-auto border-0 bg-transparent px-3 py-2.5 font-mono text-(length:--text-sm) leading-6 text-foreground outline-none placeholder:text-text-muted"
          />
        </div>
        {error && (
          <p id={errorId} role="alert" className="text-(length:--text-xs) text-danger">
            {error}
          </p>
        )}
      </div>
    );
  },
);

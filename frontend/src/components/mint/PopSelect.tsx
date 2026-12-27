import React, { useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Check, ChevronDown } from 'lucide-react';
import { cn } from '../../lib/utils';

export interface PopSelectOption {
  value: string;
  label: string;
  disabled?: boolean;
  prefix?: React.ReactNode;
}

export interface PopSelectProps {
  value: string;
  onChange: (value: string) => void;
  options: PopSelectOption[];
  placeholder?: string;
  size?: 'xs' | 'sm' | 'md' | 'lg';
  className?: string;
  buttonClassName?: string;
  menuClassName?: string;
  disabled?: boolean;
  ariaLabel?: string;
  id?: string;
  prefixIcon?: React.ReactNode;
  align?: 'left' | 'right';
}

const SIZE_CLASSES: Record<NonNullable<PopSelectProps['size']>, string> = {
  xs: 'h-7 px-2 text-[11px]',
  sm: 'h-8 px-2.5 text-xs',
  md: 'h-9 px-3 text-xs',
  lg: 'h-10 px-3 text-sm',
};

const OPTION_TEXT_CLASSES: Record<NonNullable<PopSelectProps['size']>, string> = {
  xs: 'text-[11px]',
  sm: 'text-xs',
  md: 'text-xs',
  lg: 'text-sm',
};

export function PopSelect({
  value,
  onChange,
  options,
  placeholder = 'Pilih…',
  size = 'md',
  className,
  buttonClassName,
  menuClassName,
  disabled = false,
  ariaLabel,
  id,
  prefixIcon,
  align = 'left',
}: PopSelectProps) {
  const triggerRef = useRef<HTMLButtonElement | null>(null);
  const menuRef = useRef<HTMLDivElement | null>(null);
  const [open, setOpen] = useState(false);
  const [activeIndex, setActiveIndex] = useState<number>(-1);
  const [pos, setPos] = useState<{ top: number; left: number; minWidth: number; maxWidth: number; openAbove: boolean }>({
    top: 0,
    left: 0,
    minWidth: 140,
    maxWidth: 360,
    openAbove: false,
  });

  const selectedOption = useMemo(() => options.find((o) => o.value === value), [options, value]);

  const updatePosition = useCallback(() => {
    const el = triggerRef.current;
    if (!el) return;
    const rect = el.getBoundingClientRect();
    const spaceBelow = window.innerHeight - rect.bottom;
    const spaceAbove = rect.top;
    const openAbove = spaceBelow < 220 && spaceAbove > spaceBelow;
    const minWidth = Math.max(rect.width, 120);
    const maxWidth = Math.min(Math.max(rect.width, 280), window.innerWidth - 16);
    const estimatedWidth = menuRef.current ? menuRef.current.offsetWidth : minWidth;
    let left = align === 'right' ? rect.right - estimatedWidth : rect.left;
    if (left + Math.min(estimatedWidth, maxWidth) > window.innerWidth - 8) {
      left = Math.max(8, window.innerWidth - Math.min(estimatedWidth, maxWidth) - 8);
    }
    if (left < 8) left = 8;

    setPos({
      top: openAbove ? rect.top - 6 : rect.bottom + 6,
      left,
      minWidth,
      maxWidth,
      openAbove,
    });
  }, [align]);

  useLayoutEffect(() => {
    if (!open) return;
    updatePosition();
    const raf = window.requestAnimationFrame(updatePosition);
    return () => window.cancelAnimationFrame(raf);
  }, [open, updatePosition, options.length]);

  useEffect(() => {
    if (!open) return;
    const selectedIdx = options.findIndex((o) => o.value === value && !o.disabled);
    const firstEnabled = options.findIndex((o) => !o.disabled);
    setActiveIndex(selectedIdx >= 0 ? selectedIdx : firstEnabled);

    const onPointerDown = (e: MouseEvent | TouchEvent) => {
      const target = e.target as Node | null;
      if (triggerRef.current?.contains(target)) return;
      if (menuRef.current?.contains(target)) return;
      setOpen(false);
    };
    const onResize = () => updatePosition();
    const onScroll = (e: Event) => {
      const target = e.target as Node | null;
      if (menuRef.current && target && menuRef.current.contains(target)) return;
      setOpen(false);
    };

    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('touchstart', onPointerDown);
    window.addEventListener('resize', onResize);
    window.addEventListener('scroll', onScroll, true);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('touchstart', onPointerDown);
      window.removeEventListener('resize', onResize);
      window.removeEventListener('scroll', onScroll, true);
    };
  }, [open, options, value, updatePosition]);

  const moveHighlight = (dir: 1 | -1) => {
    if (options.length === 0) return;
    let idx = activeIndex;
    for (let i = 0; i < options.length; i++) {
      idx = (idx + dir + options.length) % options.length;
      if (!options[idx]?.disabled) {
        setActiveIndex(idx);
        break;
      }
    }
  };

  const commitSelection = (opt: PopSelectOption | undefined) => {
    if (!opt || opt.disabled) return;
    onChange(opt.value);
    setOpen(false);
    triggerRef.current?.focus();
  };

  const handleKeyDown = (e: React.KeyboardEvent) => {
    if (disabled) return;
    if (e.key === 'Escape') {
      if (open) {
        e.preventDefault();
        setOpen(false);
      }
      return;
    }
    if (e.key === 'ArrowDown') {
      e.preventDefault();
      if (!open) setOpen(true);
      else moveHighlight(1);
      return;
    }
    if (e.key === 'ArrowUp') {
      e.preventDefault();
      if (!open) setOpen(true);
      else moveHighlight(-1);
      return;
    }
    if (e.key === 'Enter' || e.key === ' ') {
      e.preventDefault();
      if (!open) {
        setOpen(true);
      } else {
        commitSelection(options[activeIndex]);
      }
    }
  };

  return (
    <div className={cn('relative inline-flex w-full min-w-0', className)}>
      <button
        ref={triggerRef}
        id={id}
        type="button"
        disabled={disabled}
        aria-label={ariaLabel}
        aria-haspopup="listbox"
        aria-expanded={open}
        onClick={() => !disabled && setOpen((prev) => !prev)}
        onKeyDown={handleKeyDown}
        className={cn(
          'pop-focus inline-flex w-full items-center justify-between gap-2 rounded-[10px] border-2 border-ink bg-paper font-black leading-none text-ink transition-colors hover:bg-paper-muted/70 disabled:cursor-not-allowed disabled:opacity-50',
          SIZE_CLASSES[size],
          buttonClassName
        )}
      >
        <span className="flex min-w-0 flex-1 items-center gap-1.5 text-left leading-none">
          {prefixIcon && <span className="flex shrink-0 items-center">{prefixIcon}</span>}
          <span className={cn('truncate leading-normal', !selectedOption && 'text-ink/55')}>
            {selectedOption ? selectedOption.label : placeholder}
          </span>
        </span>
        <ChevronDown
          className={cn('h-3.5 w-3.5 shrink-0 text-ink transition-transform duration-150', open && 'rotate-180')}
          strokeWidth={2.6}
        />
      </button>

      {open &&
        typeof document !== 'undefined' &&
        createPortal(
          <div
            ref={menuRef}
            role="listbox"
            style={{
              position: 'fixed',
              top: pos.top,
              left: pos.left,
              minWidth: pos.minWidth,
              maxWidth: pos.maxWidth,
              transform: pos.openAbove ? 'translateY(-100%)' : undefined,
            }}
            className={cn(
              'no-scrollbar z-[75] max-h-60 overflow-y-auto rounded-[12px] border-2 border-ink bg-paper p-1 shadow-pop-sm',
              menuClassName
            )}
          >
            {options.length === 0 ? (
              <div className="px-2.5 py-2 text-center text-xs font-bold text-ink/55">Tidak ada pilihan</div>
            ) : (
              options.map((opt, idx) => {
                const isSelected = opt.value === value;
                const isHighlighted = idx === activeIndex;
                return (
                  <button
                    key={`${opt.value}-${idx}`}
                    type="button"
                    role="option"
                    aria-selected={isSelected}
                    disabled={opt.disabled}
                    onMouseEnter={() => !opt.disabled && setActiveIndex(idx)}
                    onClick={() => commitSelection(opt)}
                    className={cn(
                      'flex w-full items-center justify-between gap-2 rounded-[8px] px-2.5 py-1.5 text-left font-black leading-snug transition-colors disabled:cursor-not-allowed disabled:opacity-45',
                      OPTION_TEXT_CLASSES[size],
                      isSelected
                        ? 'border-2 border-ink bg-mint text-ink'
                        : isHighlighted
                        ? 'border-2 border-transparent bg-paper-muted text-ink'
                        : 'border-2 border-transparent text-ink hover:bg-paper-muted'
                    )}
                  >
                    <span className="flex min-w-0 items-center gap-2">
                      {opt.prefix && <span className="flex shrink-0 items-center">{opt.prefix}</span>}
                      <span className="truncate">{opt.label}</span>
                    </span>
                    {isSelected && <Check className="h-3.5 w-3.5 shrink-0" strokeWidth={2.8} />}
                  </button>
                );
              })
            )}
          </div>,
          document.body
        )}
    </div>
  );
}

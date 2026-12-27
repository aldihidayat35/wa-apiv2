import React, { createContext, useCallback, useContext, useEffect, useMemo, useRef, useState } from 'react';
import { AlertTriangle, CheckCircle2, Info, X } from 'lucide-react';
import { cn } from '../lib/utils';

export type ToastVariant = 'success' | 'error' | 'info';

interface ToastItem {
  id: string;
  variant: ToastVariant;
  message: string;
}

interface ToastContextValue {
  toast: {
    success: (message: string, durationMs?: number) => void;
    error: (message: string, durationMs?: number) => void;
    info: (message: string, durationMs?: number) => void;
  };
  dismiss: (id: string) => void;
}

const DEFAULT_DURATION_MS = 4500;
const MAX_DURATION_MS = 5000;
const MAX_TOASTS = 3;

const ToastContext = createContext<ToastContextValue | null>(null);

export function ToastProvider({ children }: { children: React.ReactNode }) {
  const [items, setItems] = useState<ToastItem[]>([]);
  const timersRef = useRef<Map<string, number>>(new Map());
  const seqRef = useRef(0);

  const dismiss = useCallback((id: string) => {
    const timer = timersRef.current.get(id);
    if (timer !== undefined) {
      window.clearTimeout(timer);
      timersRef.current.delete(id);
    }
    setItems((prev) => prev.filter((item) => item.id !== id));
  }, []);

  const push = useCallback(
    (variant: ToastVariant, message: string, durationMs?: number) => {
      const trimmed = message.trim();
      if (!trimmed) return;
      const clampedMs = Math.min(Math.max(durationMs ?? DEFAULT_DURATION_MS, 1000), MAX_DURATION_MS);
      const id = `toast-${Date.now()}-${++seqRef.current}`;

      setItems((prev) => {
        const next = [...prev, { id, variant, message: trimmed }];
        if (next.length > MAX_TOASTS) {
          const dropped = next.splice(0, next.length - MAX_TOASTS);
          for (const d of dropped) {
            const oldTimer = timersRef.current.get(d.id);
            if (oldTimer !== undefined) {
              window.clearTimeout(oldTimer);
              timersRef.current.delete(d.id);
            }
          }
        }
        return next;
      });

      const timer = window.setTimeout(() => {
        timersRef.current.delete(id);
        setItems((prev) => prev.filter((item) => item.id !== id));
      }, clampedMs);
      timersRef.current.set(id, timer);
    },
    []
  );

  useEffect(() => {
    const timers = timersRef.current;
    return () => {
      timers.forEach((timer) => window.clearTimeout(timer));
      timers.clear();
    };
  }, []);

  const value = useMemo<ToastContextValue>(
    () => ({
      toast: {
        success: (message, durationMs) => push('success', message, durationMs),
        error: (message, durationMs) => push('error', message, durationMs),
        info: (message, durationMs) => push('info', message, durationMs),
      },
      dismiss,
    }),
    [push, dismiss]
  );

  return (
    <ToastContext.Provider value={value}>
      {children}
      <div
        className="pointer-events-none fixed left-1/2 top-4 z-[80] flex w-[min(92vw,460px)] -translate-x-1/2 flex-col items-center gap-2"
        aria-live="polite"
        aria-atomic="false"
      >
        {items.map((item) => {
          const Icon = item.variant === 'success' ? CheckCircle2 : item.variant === 'error' ? AlertTriangle : Info;
          return (
            <div
              key={item.id}
              role={item.variant === 'error' ? 'alert' : 'status'}
              className={cn(
                'pointer-events-auto pop-card animate-pop-toast-in flex w-full items-center justify-between gap-3 px-4 py-3 text-xs font-extrabold shadow-pop-lg sm:text-sm',
                item.variant === 'success' && 'bg-success-bg text-success',
                item.variant === 'error' && 'bg-danger-bg text-danger',
                item.variant === 'info' && 'bg-lemon text-ink'
              )}
            >
              <div className="flex min-w-0 items-center gap-2.5">
                <Icon className="h-4 w-4 shrink-0 sm:h-5 sm:w-5" strokeWidth={2.5} />
                <span className="break-words leading-snug">{item.message}</span>
              </div>
              <button
                type="button"
                onClick={() => dismiss(item.id)}
                aria-label="Tutup notifikasi"
                className="pop-focus flex h-6 w-6 shrink-0 items-center justify-center rounded-md border border-current/25 hover:bg-ink/10"
              >
                <X className="h-3.5 w-3.5" strokeWidth={2.6} />
              </button>
            </div>
          );
        })}
      </div>
    </ToastContext.Provider>
  );
}

export function useToast() {
  const ctx = useContext(ToastContext);
  if (!ctx) {
    throw new Error('useToast must be used within a ToastProvider');
  }
  return ctx;
}

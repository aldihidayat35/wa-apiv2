import { useEffect, useRef, useState } from 'react';
import { RefreshCw } from 'lucide-react';
import { isStandalonePWA, pullReloadApp } from '../../lib/pwa';
import { cn } from '../../lib/utils';

const PULL_THRESHOLD = 64;
const MAX_PULL = 104;
const DAMPING = 0.48;

interface PullToRefreshProps {
  isInbox: boolean;
  disabled?: boolean;
}

function hasScrolledAncestor(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  let el: Element | null = target;
  while (el && el !== document.body && el !== document.documentElement) {
    if (el instanceof HTMLElement && el.scrollHeight > el.clientHeight + 2 && el.scrollTop > 2) {
      return true;
    }
    el = el.parentElement;
  }
  return false;
}

function shouldBlockTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return true;
  if (target.closest('input, textarea, select, [data-no-pull-refresh="true"]')) return true;
  if (document.querySelector('[role="dialog"], [aria-modal="true"]')) return true;
  return false;
}

export function PullToRefresh({ isInbox, disabled = false }: PullToRefreshProps) {
  const [pull, setPull] = useState(0);
  const [refreshing, setRefreshing] = useState(false);

  const stateRef = useRef({
    active: false,
    axisLocked: false,
    startX: 0,
    startY: 0,
    currentPull: 0,
    refreshing: false,
  });

  useEffect(() => {
    stateRef.current.refreshing = refreshing;
  }, [refreshing]);

  useEffect(() => {
    if (typeof window === 'undefined' || typeof document === 'undefined') return;
    const isTouchCapable =
      'ontouchstart' in window || (navigator.maxTouchPoints && navigator.maxTouchPoints > 0);
    if (!isTouchCapable) return;

    // Regular iOS Safari pages use native pull-to-refresh; enable custom pull-to-refresh
    // for standalone PWA (where Apple removes native PTR) and for /inbox (viewport-locked).
    const activeHere = isStandalonePWA() || isInbox;
    if (!activeHere) return;

    const resetPull = () => {
      const st = stateRef.current;
      st.active = false;
      st.axisLocked = false;
      st.currentPull = 0;
      if (!st.refreshing) setPull(0);
    };

    const onTouchStart = (e: TouchEvent) => {
      const st = stateRef.current;
      if (disabled || st.refreshing || e.touches.length !== 1) return;
      if (window.scrollY > 2) return;
      if (shouldBlockTarget(e.target)) return;
      if (isInbox && !document.querySelector('[data-inbox-mobile-layer="0"]')) return;
      if (hasScrolledAncestor(e.target)) return;

      const t = e.touches[0];
      st.active = true;
      st.axisLocked = false;
      st.startX = t.clientX;
      st.startY = t.clientY;
      st.currentPull = 0;
    };

    const onTouchMove = (e: TouchEvent) => {
      const st = stateRef.current;
      if (!st.active || st.refreshing || e.touches.length !== 1) return;
      if (disabled) {
        resetPull();
        return;
      }
      const t = e.touches[0];
      const dx = t.clientX - st.startX;
      const dy = t.clientY - st.startY;

      if (!st.axisLocked) {
        if (Math.hypot(dx, dy) < 8) return;
        if (dy <= 0 || Math.abs(dx) > dy * 0.85 || window.scrollY > 2) {
          resetPull();
          return;
        }
        st.axisLocked = true;
      }

      if (dy <= 0) {
        st.currentPull = 0;
        setPull(0);
        return;
      }

      const nextPull = Math.min(MAX_PULL, dy * DAMPING);
      st.currentPull = nextPull;
      setPull(nextPull);
      if (nextPull > 6 && e.cancelable) {
        e.preventDefault();
      }
    };

    const onTouchEnd = () => {
      const st = stateRef.current;
      if (!st.active) return;
      const finalPull = st.currentPull;
      st.active = false;
      st.axisLocked = false;

      if (finalPull >= PULL_THRESHOLD && !st.refreshing) {
        st.refreshing = true;
        st.currentPull = PULL_THRESHOLD;
        setRefreshing(true);
        setPull(PULL_THRESHOLD);
        void pullReloadApp();
      } else {
        st.currentPull = 0;
        setPull(0);
      }
    };

    document.addEventListener('touchstart', onTouchStart, { passive: true });
    document.addEventListener('touchmove', onTouchMove, { passive: false });
    document.addEventListener('touchend', onTouchEnd, { passive: true });
    document.addEventListener('touchcancel', onTouchEnd, { passive: true });
    return () => {
      document.removeEventListener('touchstart', onTouchStart);
      document.removeEventListener('touchmove', onTouchMove);
      document.removeEventListener('touchend', onTouchEnd);
      document.removeEventListener('touchcancel', onTouchEnd);
    };
  }, [isInbox, disabled]);

  if (pull <= 4 && !refreshing) return null;

  const ready = pull >= PULL_THRESHOLD || refreshing;
  const translateY = Math.round(refreshing ? 72 : Math.min(84, pull * 0.85));

  return (
    <div
      aria-live="polite"
      className="pointer-events-none fixed left-1/2 top-[calc(0.5rem+env(safe-area-inset-top))] z-[70]"
      style={{
        transform: `translate(-50%, ${translateY}px)`,
        transition: stateRef.current.active ? 'none' : 'transform 180ms ease-out',
      }}
    >
      <span
        className={cn(
          'inline-flex items-center gap-2 whitespace-nowrap rounded-full border-2 border-ink px-3.5 py-1.5 text-xs font-black text-ink shadow-pop transition-colors',
          ready ? 'bg-lemon' : 'bg-paper'
        )}
      >
        <RefreshCw
          className={cn('h-3.5 w-3.5 shrink-0', refreshing && 'animate-spin')}
          strokeWidth={2.7}
          style={refreshing ? undefined : { transform: `rotate(${Math.round(pull * 3.4)}deg)` }}
        />
        <span>
          {refreshing
            ? 'Memuat ulang…'
            : ready
              ? 'Lepas untuk muat ulang'
              : 'Tarik untuk muat ulang'}
        </span>
      </span>
    </div>
  );
}

import { useEffect, useRef, useState } from 'react';
import type { TouchEvent as ReactTouchEvent } from 'react';

export function useIsMobileInbox(): boolean {
  const [isMobile, setIsMobile] = useState<boolean>(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return false;
    return window.matchMedia('(max-width: 1023px)').matches;
  });

  useEffect(() => {
    if (typeof window === 'undefined' || !window.matchMedia) return;
    const mq = window.matchMedia('(max-width: 1023px)');
    const onChange = (e: MediaQueryListEvent) => setIsMobile(e.matches);
    setIsMobile(mq.matches);
    mq.addEventListener('change', onChange);
    return () => mq.removeEventListener('change', onChange);
  }, []);

  return isMobile;
}

function shouldIgnoreSwipeTarget(target: EventTarget | null): boolean {
  if (!(target instanceof Element)) return false;
  if (target.closest('[data-no-swipe="true"], input, textarea, select')) return true;
  let el: Element | null = target;
  while (el && el !== document.body) {
    if (el instanceof HTMLElement && el.scrollWidth > el.clientWidth + 2 && el.scrollLeft > 0) {
      return true;
    }
    el = el.parentElement;
  }
  return false;
}

interface SwipeState {
  active: boolean;
  startX: number;
  startY: number;
  startTime: number;
  lastX: number;
  axis: 'none' | 'horizontal' | 'vertical';
}

export function useMobileSwipeBack(opts: { enabled: boolean; onBack: () => void }) {
  const { enabled, onBack } = opts;
  const onBackRef = useRef(onBack);
  onBackRef.current = onBack;

  const [dragX, setDragX] = useState(0);
  const [isDragging, setIsDragging] = useState(false);

  const stateRef = useRef<SwipeState>({
    active: false,
    startX: 0,
    startY: 0,
    startTime: 0,
    lastX: 0,
    axis: 'none',
  });

  const reset = () => {
    stateRef.current.active = false;
    stateRef.current.axis = 'none';
    setDragX(0);
    setIsDragging(false);
  };

  useEffect(() => {
    if (!enabled) {
      reset();
    }
  }, [enabled]);

  const onTouchStart = (e: ReactTouchEvent) => {
    if (!enabled || e.touches.length !== 1) return;
    if (shouldIgnoreSwipeTarget(e.target)) return;
    const t = e.touches[0];
    stateRef.current = {
      active: true,
      startX: t.clientX,
      startY: t.clientY,
      startTime: Date.now(),
      lastX: t.clientX,
      axis: 'none',
    };
  };

  const onTouchMove = (e: ReactTouchEvent) => {
    const st = stateRef.current;
    if (!enabled || !st.active || e.touches.length !== 1) return;
    const t = e.touches[0];
    const dx = t.clientX - st.startX;
    const dy = t.clientY - st.startY;
    st.lastX = t.clientX;

    if (st.axis === 'none') {
      if (Math.hypot(dx, dy) < 10) return;
      if (dx > 0 && Math.abs(dx) > Math.abs(dy) * 1.25) {
        st.axis = 'horizontal';
        setIsDragging(true);
      } else {
        st.axis = 'vertical';
        st.active = false;
        return;
      }
    }

    if (st.axis === 'horizontal') {
      setDragX(Math.max(0, dx));
    }
  };

  const finish = () => {
    const st = stateRef.current;
    if (!st.active) return;
    const wasHorizontal = st.axis === 'horizontal';
    const dx = Math.max(0, st.lastX - st.startX);
    const elapsed = Math.max(1, Date.now() - st.startTime);
    const velocity = dx / elapsed; // px/ms
    const width = (typeof window !== 'undefined' && window.innerWidth) || 390;

    st.active = false;
    st.axis = 'none';
    setDragX(0);
    setIsDragging(false);

    if (wasHorizontal && (dx >= width * 0.3 || (dx >= 45 && velocity >= 0.45))) {
      onBackRef.current();
    }
  };

  return {
    dragX,
    isDragging,
    reset,
    handlers: {
      onTouchStart,
      onTouchMove,
      onTouchEnd: finish,
      onTouchCancel: finish,
    },
  };
}

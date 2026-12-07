import { useEffect, type RefObject } from 'react';
import { useWide } from '../../ui/wide';

/** The body pulls to refresh at the top. The sheet's header still pulls to close. */
export function usePullRefresh(content: RefObject<HTMLElement | null>, refresh: () => void) {
  const wide = useWide();
  useEffect(() => {
    const body = content.current?.parentElement;
    if (wide || !body) return;
    let touch: { x: number; y: number; distance: number } | null = null;
    const start = (e: TouchEvent) => {
      e.stopPropagation();
      touch = null;
      const first = e.touches[0];
      const target = e.target as HTMLElement;
      if (e.touches.length === 1 && first && body.scrollTop <= 0 && !target.closest('.df')) {
        touch = { x: first.clientX, y: first.clientY, distance: 0 };
      }
    };
    const move = (e: TouchEvent) => {
      if (!touch) return;
      const first = e.touches[0];
      if (!first || e.touches.length !== 1) { touch = null; return; }
      const dx = first.clientX - touch.x, dy = first.clientY - touch.y;
      if (dy < -6 || Math.abs(dx) > Math.max(6, dy)) { touch = null; return; }
      if (dy > 6 && e.cancelable) {
        e.preventDefault();
        touch.distance = dy;
      }
    };
    const end = (e: TouchEvent) => {
      const distance = touch?.distance ?? 0;
      touch = null;
      if (e.type === 'touchend' && distance >= 64) refresh();
    };
    body.addEventListener('touchstart', start, { passive: true });
    body.addEventListener('touchmove', move, { passive: false });
    body.addEventListener('touchend', end);
    body.addEventListener('touchcancel', end);
    return () => {
      body.removeEventListener('touchstart', start);
      body.removeEventListener('touchmove', move);
      body.removeEventListener('touchend', end);
      body.removeEventListener('touchcancel', end);
    };
  }, [content, refresh, wide]);
}

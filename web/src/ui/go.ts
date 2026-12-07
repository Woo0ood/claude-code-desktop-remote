import { useCallback } from 'react';
import { useNavigate } from 'react-router';

const slide = (dir: 'fwd' | 'bwd' | null) => { const c = document.documentElement.classList; c.remove('fwd', 'bwd'); if (dir) { c.add(dir); disarm?.(); } };
const at = () => (window.history.state as { idx?: number } | null)?.idx ?? 0;
let ours = false, under: number | null = null;
// Where this load of the page began. After a reload the address keeps its step count, but the steps before it
// belong to the page as it was: going back into them loads the whole app again, at whatever page that was.
const first = at();
// A swipe from the edge, or the browser's own button: the phone has shown that move already. The router would
// still play a view transition for the step back (it does for every step back one it played forward), which
// shows the page just left for a moment; that one is skipped.
window.addEventListener('popstate', () => { if (!ours) { slide(null); skipNextTransition(); } ours = false; });

// Armed by a step back the phone made itself; used by the router's next transition, or put away by the app's
// own next move (which slides, and should).
let disarm: (() => void) | null = null;
function skipNextTransition() {
  disarm?.();
  const real = document.startViewTransition as typeof document.startViewTransition | undefined;
  if (typeof real !== 'function') return;
  const skipping = ((update?: Parameters<typeof real>[0]) => { disarm?.(); const t = real.call(document, update); t.skipTransition(); return t; }) as typeof real;
  const timer = setTimeout(() => disarm?.(), 1000);   // a step back the router does not animate leaves nothing armed
  disarm = () => { clearTimeout(timer); if (document.startViewTransition === skipping) document.startViewTransition = real; disarm = null; };
  document.startViewTransition = skipping;
}

/** Moving between pages, with the direction the phone layout slides in. */
export function useGo() {
  const nav = useNavigate();
  return {
    to: useCallback((path: string, o: { replace?: boolean } = {}) => { slide('fwd'); void nav(path, { viewTransition: true, ...o }); }, [nav]),
    // Back to where this was opened from; opened by a link from outside, there is only the parent.
    // A step back already on its way is not taken twice: one tap can close a sheet both as a pull and as a click.
    back: useCallback((parent = '/') => {
      if (ours) return;
      slide('bwd'); if (at() > first) { ours = true; void nav(-1); } else void nav(parent, { replace: true, viewTransition: true });
    }, [nav]),
    /** Puts away a page that lies over the list as a sheet, however deep in it one is. */
    down: useCallback((sheet: HTMLElement | null) => {
      const leave = () => { slide(null); const n = under === null ? 0 : at() - under; under = null; if (n > 0) { ours = true; void nav(-n); } else void nav('/', { replace: true }); };
      if (!sheet?.animate || matchMedia('(prefers-reduced-motion: reduce)').matches) leave();
      else sheet.animate([{ transform: 'none' }, { transform: 'translateY(100%)' }], { duration: 300, easing: 'cubic-bezier(.32,.72,0,1)', fill: 'forwards' }).finished.then(leave, leave);
    }, [nav]),
  };
}
export const forward = (): void => slide('fwd');
/** The page about to open comes up over this one. */
export const rise = (): void => { slide(null); under = at(); };

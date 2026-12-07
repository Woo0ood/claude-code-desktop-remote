const EASE = 'cubic-bezier(.32,.72,0,1)';
/** The dock's positioned parent keeps space below the last line of the conversation. */
export function keepDock(el: HTMLElement | null): (() => void) | undefined {
  const page = el?.parentElement; if (!el || !page || typeof ResizeObserver === 'undefined') return undefined;
  const set = () => page.style.setProperty('--dk', `${page.clientHeight - el.offsetTop}px`), o = new ResizeObserver(set);
  set(); o.observe(el, { box: 'border-box' }); o.observe(page);
  return () => o.disconnect();
}
/** From one shape to the next in one move, rather than a jump. */
export function morph(el: HTMLElement | null, from: number): void {
  const to = el?.offsetHeight ?? 0; if (!el?.animate || !from || Math.abs(to - from) < 4 || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  el.animate([{ height: `${from}px` }, { height: `${to}px` }], { duration: 420, easing: EASE });
}

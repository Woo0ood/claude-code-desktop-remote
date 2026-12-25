// With a zero visual viewport, WebKit can still deliver touch events and scroll,
// but never synthesize the click. Only activate the original target of a short,
// stationary touch. Never replay a gesture later or guess a target by coordinates.
function listenForTaps(empty: () => boolean, activated: () => void) {
  let tap: { el: HTMLElement; id: number; x: number; y: number; time: number } | undefined;
  const clear = () => { tap = undefined; };
  const start = (e: TouchEvent) => {
    clear();
    if (!e.isTrusted || !empty() || e.touches.length !== 1 || !(e.target instanceof Element)) return;
    const el = e.target.closest<HTMLElement>('button,a[href],textarea,input,[role=button],[role=tab],[role^=menuitem],summary');
    // Dropdown triggers already use pointerdown. Native pickers need their original gesture.
    if (!el || el.closest('[inert],:disabled,[aria-disabled=true],[aria-haspopup=menu],input:is([type=range],[type=file])')) return;
    const t = e.touches[0]!;
    tap = { el, id: t.identifier, x: t.clientX, y: t.clientY, time: e.timeStamp };
  };
  const moved = (t: Touch) => !tap || tap.id !== t.identifier || Math.hypot(t.clientX - tap.x, t.clientY - tap.y) > 9;
  const move = (e: TouchEvent) => { if (tap && (e.touches.length !== 1 || moved(e.touches[0]!))) clear(); };
  const end = (e: TouchEvent) => {
    const down = tap, t = e.changedTouches[0];
    const valid = down && t && !moved(t) && e.timeStamp - down.time < 450;
    clear();
    if (!valid || !e.isTrusted || !e.cancelable || e.defaultPrevented || e.touches.length || !empty()) return;
    const { el } = down, r = el.getBoundingClientRect();
    if (!el.isConnected || !el.contains(e.target as Node) || el.closest('[inert],:disabled,[aria-disabled=true]') ||
        t.clientX < r.left || t.clientX > r.right || t.clientY < r.top || t.clientY > r.bottom) return;
    const field = el.matches('textarea,input:not([type=checkbox],[type=radio])');
    if (field && document.activeElement === el) return; // native caret positioning and selection
    e.preventDefault(); // consume the native default before activating, so a delayed click cannot send twice
    if (!e.defaultPrevented) return;
    if (field || el.matches('[role=tab]')) el.focus({ preventScroll: true });
    else el.click();
    activated();
  };
  const passive = { capture: true, passive: true };
  window.addEventListener('touchstart', start, passive);
  window.addEventListener('touchmove', move, passive);
  window.addEventListener('touchcancel', clear, passive);
  window.addEventListener('scroll', clear, passive);
  window.addEventListener('touchend', end, { passive: false });
  return () => {
    window.removeEventListener('touchstart', start, true);
    window.removeEventListener('touchmove', move, true);
    window.removeEventListener('touchcancel', clear, true);
    window.removeEventListener('scroll', clear, true);
    window.removeEventListener('touchend', end);
  };
}

/** On unfolding, WebKit can keep painting the old fixed layer while reporting a zero
 *  viewport. A CSS height alone can't restore hit testing. Let ordinary resizes settle
 *  first, then ask WebKit for a fresh layout using the last valid inner width. */
export function duoRecovery(view: VisualViewport, remeasure: () => void, failed: () => void) {
  let known = false, outer = false;
  // A recovery reload can land on the cover screen, whose reported width alone isn't distinctive.
  try { known = sessionStorage.getItem('ccdr.duo') === '1'; } catch { /* storage unavailable */ }
  let stopTaps: (() => void) | undefined;
  let timer: ReturnType<typeof setTimeout> | undefined, restore: (() => void) | undefined;
  const empty = () => (window.innerHeight <= 0 && view.height <= 0) || (window.innerWidth <= 0 && view.width <= 0);
  const blocked = () => {
    if (document.visibilityState !== 'visible') return false;
    if (document.querySelector('[role=dialog],[role=alertdialog],[role=menu]')) return false;
    if (empty()) return true;
    const hit = document.elementFromPoint(view.width / 2, view.height / 2);
    return !hit || hit === document.documentElement || hit === document.body;
  };
  const stopRepair = () => {
    clearTimeout(timer);
    restore?.();
    restore = timer = undefined;
    window.removeEventListener('click', clicked, true);
  };
  const cancel = () => {
    stopRepair();
    stopTaps?.();
    stopTaps = undefined;
  };
  const clicked = (e: MouseEvent) => {
    if (e.isTrusted && e.target !== document.body && e.target !== document.documentElement) stopRepair();
  };
  const repair = () => {
    if (!blocked()) { stopRepair(); return; }
    const meta = document.querySelector<HTMLMetaElement>('meta[name=viewport]');
    const { clientWidth: width, clientHeight: height } = document.documentElement;
    if (meta && width) {
      const content = meta.content;
      restore = () => { meta.content = content; };
      meta.content = content.replace('width=device-width', 'width=' + width) + (height ? ',height=' + height : '');
    }
    // Animation frames may be suspended while the viewport is empty.
    timer = setTimeout(() => {
      restore?.();
      restore = undefined;
      timer = setTimeout(() => {
        stopRepair();
        if (blocked()) failed();
      }, 1000);
      remeasure();
    }, 80);
  };
  return {
    /** True when the layout viewport is the only usable size. */
    observe(duo: boolean) {
      const zero = empty();
      if (duo && !known) {
        known = true;
        try { sessionStorage.setItem('ccdr.duo', '1'); } catch { /* storage unavailable */ }
      }
      if (!zero && stopTaps) { stopTaps(); stopTaps = undefined; }
      if (!duo && !zero) { outer = true; if (timer !== undefined) cancel(); return false; }
      if (!known || document.visibilityState !== 'visible') return false;
      // Keep tap handling until the dimensions recover, but only try a refit once per outage.
      if ((outer || (zero && !stopTaps)) && timer === undefined) {
        window.addEventListener('click', clicked, true);
        timer = setTimeout(repair, 160);
      }
      if (zero) stopTaps ??= listenForTaps(empty, stopRepair);
      outer = false;
      return zero;
    },
    cancel,
  };
}

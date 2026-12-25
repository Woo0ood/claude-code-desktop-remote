/** Lets a finger pull a sheet down to close it, or a half one up to its full height. Content that is scrolled moves first. */
export function dragSheet(el: HTMLElement, o: { close: () => void; grows?: boolean }): () => void {
  type Pull = { x: number; y: number; at: number; d: number; on: boolean; free: boolean; base: number; room: number };
  let g: Pull | null = null, after: ReturnType<typeof setTimeout> | undefined;
  const shade = () => (el.previousElementSibling?.classList.contains('sm1') ? el.previousElementSibling as HTMLElement : null);
  // How tall the sheet may grow: the tall sheet's own height, measured from its rule (below the top inset and 8px).
  const room = () => {
    const parent = el.parentElement;
    if (!parent) return el.offsetHeight;
    const probe = document.createElement('div');
    probe.style.cssText = 'position:absolute;left:0;bottom:0;width:0;height:calc(100% - var(--t,0px) - 8px);visibility:hidden;pointer-events:none';
    parent.append(probe);
    const h = probe.offsetHeight;
    probe.remove();
    return h;
  };
  // The move between detents is carried by these, all on one easing; the height switches at once because
  // auto cannot interpolate to calc.
  const MOVE = 'translate .4s var(--sp), left .4s var(--sp), right .4s var(--sp), bottom .4s var(--sp), border-radius .4s var(--sp)';
  const bare = () => { el.style.translate = ''; el.style.height = ''; el.style.maxHeight = ''; el.style.left = ''; el.style.right = ''; el.style.bottom = ''; el.style.borderRadius = ''; el.style.transition = ''; };
  const rest = () => { clearTimeout(after); el.classList.remove('drag'); bare(); const s = shade(); if (s) s.style.opacity = ''; };
  const start = (e: TouchEvent) => {
    const t = e.target as HTMLElement, p = e.touches[0]!;
    if (e.touches.length !== 1) { if (g?.on) rest(); g = null; return; }
    if (!document.documentElement.classList.contains('m') || t.closest('input, textarea, select, [role=switch]')) return;
    let free = true; for (let n: HTMLElement | null = t; n && n !== el; n = n.parentElement) if (n.scrollTop > 0) free = false;
    g = { x: p.clientX, y: p.clientY, at: e.timeStamp, d: 0, on: false, free, base: el.offsetHeight, room: room() };
  };
  const move = (e: TouchEvent) => {
    if (!g) return;
    const p = e.touches[0]!, dx = p.clientX - g.x, dy = p.clientY - g.y;
    if (!g.on) {
      if (Math.abs(dx) < 6 && Math.abs(dy) < 6) return;
      if (Math.abs(dx) > Math.abs(dy) || (dy < 0 ? !o.grows || 'tall' in el.dataset : !g.free) || !e.cancelable) { g = null; return; }
      g.on = true; el.classList.add('drag'); el.style.transition = 'none';
    }
    e.preventDefault(); g.d = dy;
    const s = shade();
    if (dy < 0 && o.grows && !('tall' in el.dataset)) {
      // Pulled up: the sheet grows from its bottom edge, as far as the tall sheet reaches.
      const h = Math.min(g.room, g.base - dy);
      el.style.translate = ''; el.style.height = `${h}px`; el.style.maxHeight = `${h}px`;
      if (s) s.style.opacity = '';
    } else {
      // Pulled down: the sheet follows the finger; beyond the start of the pull it stays put.
      const pull = Math.max(0, dy);
      el.style.height = ''; el.style.maxHeight = '';
      el.style.translate = `0 ${Math.round(pull)}px`;
      if (s) s.style.opacity = String(Math.max(0, 1 - pull / el.offsetHeight));
    }
  };
  // Moves the sheet to a detent from where the finger left it. The layout switches at once; the finger's offset
  // is handed back as translate and the old margins and corners are pinned so they slide over to the new detent
  // together with that translate, on one easing. A detent change therefore never stacks a height transition
  // under the finger's offset, while the width still animates instead of jumping.
  const settle = (next: boolean | null) => {
    const before = el.getBoundingClientRect().top, was = 'tall' in el.dataset, tall = next ?? was;
    const cs = getComputedStyle(el), old = { left: cs.left, right: cs.right, bottom: cs.bottom, radius: cs.borderRadius };
    el.style.translate = '0 0px'; el.style.height = ''; el.style.maxHeight = '';
    if (tall) el.dataset.tall = ''; else delete el.dataset.tall;
    const top = el.getBoundingClientRect().top, bottom = parseFloat(getComputedStyle(el).bottom) || 0;
    // With the old bottom held, the slide starts where the sheet stood before the switch.
    const shift = Math.round(before - top - (bottom - (parseFloat(old.bottom) || 0)));
    const s = shade(); if (s) s.style.opacity = '';
    if (!shift && tall === was) { rest(); return; }
    el.style.left = old.left; el.style.right = old.right; el.style.bottom = old.bottom; el.style.borderRadius = old.radius;
    el.style.translate = `0 ${shift}px`;
    void el.offsetHeight;   // commit this position while nothing moves, so the glide starts from it
    el.style.transition = MOVE;
    el.classList.remove('drag');
    el.style.translate = ''; el.style.left = ''; el.style.right = ''; el.style.bottom = ''; el.style.borderRadius = '';
    clearTimeout(after); after = setTimeout(() => { if (!el.classList.contains('drag')) el.style.transition = ''; }, 450);
  };
  const end = (e: TouchEvent) => {
    if (!g?.on) { g = null; return; }
    const { d, at } = g, fast = d / Math.max(1, e.timeStamp - at) > 0.5, tall = 'tall' in el.dataset; g = null;
    if (e.type === 'touchend' && d > 0 && (d > el.offsetHeight * 0.3 || fast)) {
      if (tall) { settle(false); return; }
      el.classList.remove('drag'); el.style.transition = ''; o.close();   // it leaves from where the finger let go
      return;
    }
    if (d < -36 && o.grows && !tall) { settle(true); return; }
    settle(null);
  };
  el.addEventListener('touchstart', start, { passive: true }); el.addEventListener('touchmove', move, { passive: false }); el.addEventListener('touchend', end); el.addEventListener('touchcancel', end);
  return () => { clearTimeout(after); el.removeEventListener('touchstart', start); el.removeEventListener('touchmove', move); el.removeEventListener('touchend', end); el.removeEventListener('touchcancel', end); };
}

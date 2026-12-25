/** Lets a finger pull a sheet down to close it, or a half one up to its full height. Content that is scrolled moves first. */
export function dragSheet(el: HTMLElement, o: { close: () => void; grows?: boolean | (() => boolean); onTall?: (tall: boolean) => void }): () => void {
  type Pull = { x: number; y: number; at: number; d: number; on: boolean; free: boolean; base: number; room: number };
  let g: Pull | null = null, after: ReturnType<typeof setTimeout> | undefined;
  // Whether this sheet can be pulled up, asked at gesture time: a page of its own cannot, and the sheet outlives
  // the page it shows.
  const grows = () => (typeof o.grows === 'function' ? o.grows() : !!o.grows);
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
  // Settling from where the finger let go, every value that changes moves on this one easing. The height is set
  // in pixels here so it can slide (auto and calc do not interpolate).
  const MOVE = 'translate .4s var(--sp), height .4s var(--sp), left .4s var(--sp), right .4s var(--sp), bottom .4s var(--sp), border-radius .4s var(--sp), background .4s var(--sp)';
  const bare = () => { el.style.translate = ''; el.style.height = ''; el.style.maxHeight = ''; el.style.left = ''; el.style.right = ''; el.style.bottom = ''; el.style.borderRadius = ''; el.style.backgroundColor = ''; el.style.transition = ''; };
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
      if (Math.abs(dx) > Math.abs(dy) || (dy < 0 ? !grows() || 'tall' in el.dataset : !g.free) || !e.cancelable) { g = null; return; }
      g.on = true; el.classList.add('drag'); el.style.transition = 'none';
    }
    e.preventDefault(); g.d = dy;
    const s = shade();
    if (dy < 0 && grows() && !('tall' in el.dataset)) {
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
  // Moves the sheet to its detent from where the finger let go: the size, edges, corners and ground it had are
  // held for one frame while the new detent switches on, then released through the moves above, together with
  // the finger's offset going back to zero. One easing carries the lot, so a change of height (which now slides
  // in pixels) never jumps or folds into a second animation.
  const settle = (next: boolean | null) => {
    const was = 'tall' in el.dataset, tall = next ?? was, cs = getComputedStyle(el);
    const old = { left: cs.left, right: cs.right, bottom: cs.bottom, radius: cs.borderRadius, bg: cs.backgroundColor, h: el.offsetHeight, ty: el.style.translate };
    el.style.translate = ''; el.style.height = ''; el.style.maxHeight = '';
    if (tall) el.dataset.tall = ''; else delete el.dataset.tall;
    if (tall !== was) o.onTall?.(tall);
    const to = el.offsetHeight;
    const s = shade(); if (s) s.style.opacity = '';
    if (was === tall && !old.ty && old.h === to) { rest(); return; }
    el.style.left = old.left; el.style.right = old.right; el.style.bottom = old.bottom; el.style.borderRadius = old.radius; el.style.backgroundColor = old.bg;
    el.style.height = `${old.h}px`; el.style.maxHeight = `${Math.max(old.h, to)}px`;
    if (old.ty) el.style.translate = old.ty;
    void el.offsetHeight;   // commit the sheet as it was while nothing moves
    el.style.transition = MOVE;
    el.classList.remove('drag');
    el.style.left = ''; el.style.right = ''; el.style.bottom = ''; el.style.borderRadius = ''; el.style.backgroundColor = '';
    el.style.translate = ''; el.style.height = `${to}px`;
    clearTimeout(after);
    const done = `${to}px`;
    after = setTimeout(() => {
      if (el.style.height !== done || el.style.transition !== MOVE) return;
      // Hand the height back to the stylesheet without a transition, so the small sheet's cap cannot start a second slide.
      el.style.transition = 'none'; el.style.height = ''; el.style.maxHeight = '';
      void el.offsetHeight;
      el.style.transition = '';
    }, 450);
  };
  const end = (e: TouchEvent) => {
    if (!g?.on) { g = null; return; }
    const { d, at } = g, fast = d / Math.max(1, e.timeStamp - at) > 0.5, tall = 'tall' in el.dataset; g = null;
    if (e.type === 'touchend' && d > 0 && (d > el.offsetHeight * 0.3 || fast)) {
      if (tall && grows()) { settle(false); return; }   // a half sheet pulled up goes back down; a page of its own closes
      el.classList.remove('drag'); el.style.transition = ''; o.close();   // it leaves from where the finger let go
      return;
    }
    if (d < -36 && grows() && !tall) { settle(true); return; }
    settle(null);
  };
  el.addEventListener('touchstart', start, { passive: true }); el.addEventListener('touchmove', move, { passive: false }); el.addEventListener('touchend', end); el.addEventListener('touchcancel', end);
  return () => { clearTimeout(after); el.removeEventListener('touchstart', start); el.removeEventListener('touchmove', move); el.removeEventListener('touchend', end); el.removeEventListener('touchcancel', end); };
}

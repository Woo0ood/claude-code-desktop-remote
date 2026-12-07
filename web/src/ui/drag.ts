/** Lets a finger pull a sheet down to close it, or a half one up to its full height. Content that is scrolled moves first. */
export function dragSheet(el: HTMLElement, o: { close: () => void; grows?: boolean }): () => void {
  type Pull = { x: number; y: number; at: number; d: number; on: boolean; free: boolean };
  let g: Pull | null = null;
  const shade = () => (el.previousElementSibling?.classList.contains('sm1') ? el.previousElementSibling as HTMLElement : null);
  const rest = () => { el.classList.remove('drag'); el.style.translate = ''; const s = shade(); if (s) s.style.opacity = ''; };
  const start = (e: TouchEvent) => {
    const t = e.target as HTMLElement, p = e.touches[0]!;
    if (e.touches.length !== 1) { if (g?.on) rest(); g = null; return; }
    if (!document.documentElement.classList.contains('m') || t.closest('input, textarea, select, [role=switch]')) return;
    let free = true; for (let n: HTMLElement | null = t; n && n !== el; n = n.parentElement) if (n.scrollTop > 0) free = false;
    g = { x: p.clientX, y: p.clientY, at: e.timeStamp, d: 0, on: false, free };
  };
  const move = (e: TouchEvent) => {
    if (!g) return;
    const p = e.touches[0]!, dx = p.clientX - g.x, dy = p.clientY - g.y;
    if (!g.on) {
      if (Math.abs(dx) < 6 && Math.abs(dy) < 6) return;
      if (Math.abs(dx) > Math.abs(dy) || (dy < 0 ? !o.grows || 'tall' in el.dataset : !g.free) || !e.cancelable) { g = null; return; }
      g.on = true; el.classList.add('drag');
    }
    e.preventDefault(); g.d = dy; el.style.translate = `0 ${Math.round(dy > 0 ? dy : dy / 4)}px`;
    const s = shade(); if (s) s.style.opacity = String(Math.max(0, 1 - Math.max(0, dy) / el.offsetHeight));
  };
  const end = (e: TouchEvent) => {
    if (!g?.on) { g = null; return; }
    const { d, at } = g, fast = d / Math.max(1, e.timeStamp - at) > 0.5; g = null;
    if (e.type === 'touchend' && d > 0 && (d > el.offsetHeight * 0.3 || fast)) {
      if ('tall' in el.dataset) { delete el.dataset.tall; rest(); return; }
      el.classList.remove('drag'); o.close();   // it leaves from where the finger let go
      return;
    }
    if (d < -36) el.dataset.tall = '';
    rest();
  };
  el.addEventListener('touchstart', start, { passive: true }); el.addEventListener('touchmove', move, { passive: false }); el.addEventListener('touchend', end); el.addEventListener('touchcancel', end);
  return () => { el.removeEventListener('touchstart', start); el.removeEventListener('touchmove', move); el.removeEventListener('touchend', end); el.removeEventListener('touchcancel', end); };
}

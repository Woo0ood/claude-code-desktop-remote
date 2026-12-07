import { useEffect, useState, type RefObject } from 'react';

const WIDE = 148;   // two buttons
/** Pulling a row to the left uncovers its buttons, one row at a time. */
export function useSwipe(list: RefObject<HTMLElement | null>, on: boolean): [string | null, () => void] {
  const [id, setId] = useState<string | null>(null), close = () => { list.current?.querySelectorAll<HTMLElement>('.rw').forEach(r => { r.style.transform = ''; }); setId(null); };
  useEffect(() => {
    const el = list.current; if (!el || !on) return;
    let g: { row: HTMLElement; id: string; x: number; y: number; base: number; d: number; on: boolean } | null = null, open: HTMLElement | null = null, swallow = false;
    const shut = () => { if (!open) return; open.style.transform = ''; open = null; setTimeout(() => { if (!open && !g?.on) setId(null); }, 260); };
    const start = (e: TouchEvent) => {
      const t = e.target as HTMLElement, row = t.closest<HTMLElement>('[data-swipe] .rw'); swallow = false;
      if (t.closest('.swa')) return;
      if (open && open !== row) { shut(); swallow = true; return; }   // the first tap elsewhere only puts it away
      g = row && e.touches.length === 1 ? { row, id: row.closest<HTMLElement>('[data-swipe]')!.dataset.swipe!, x: e.touches[0]!.clientX, y: e.touches[0]!.clientY, base: open === row ? -WIDE : 0, d: 0, on: false } : null;
      if (row && open === row) swallow = true;   // a tap on the open row puts it away (a row that cannot be pulled is never open)
    };
    const move = (e: TouchEvent) => {
      if (!g) return;
      const dx = e.touches[0]!.clientX - g.x, dy = e.touches[0]!.clientY - g.y;
      if (!g.on) { if (Math.abs(dy) > 10) { g = null; return; } if (Math.abs(dx) < 10 || (dx > 0 && !g.base)) return; g.on = true; swallow = true; g.row.classList.add('drag'); setId(g.id); }
      const to = Math.min(0, g.base + dx); g.d = to; g.row.style.transform = `translateX(${Math.round(to < -WIDE ? -WIDE + (to + WIDE) / 4 : to)}px)`;
    };
    const end = () => {
      const was = g; g = null; if (!was) return;
      was.row.classList.remove('drag'); if (!was.on) { if (open === was.row) shut(); return; }
      open = was.row; if (was.d < (was.base ? -WIDE * 0.75 : -WIDE * 0.4)) was.row.style.transform = `translateX(${-WIDE}px)`; else shut();
    };
    const click = (e: MouseEvent) => { if (swallow && !(e.target as HTMLElement).closest('.swa')) { e.preventDefault(); e.stopPropagation(); } swallow = false; };
    const scroll = () => { if (open) shut(); };
    el.addEventListener('touchstart', start, { passive: true }); el.addEventListener('touchmove', move, { passive: true }); el.addEventListener('touchend', end); el.addEventListener('touchcancel', end); el.addEventListener('click', click, true); el.addEventListener('scroll', scroll, { passive: true });
    return () => { el.removeEventListener('touchstart', start); el.removeEventListener('touchmove', move); el.removeEventListener('touchend', end); el.removeEventListener('touchcancel', end); el.removeEventListener('click', click, true); el.removeEventListener('scroll', scroll); };
  }, [list, on]);
  return [id, close];
}

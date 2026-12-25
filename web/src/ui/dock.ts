const EASE = 'cubic-bezier(.32,.72,0,1)';
/** The dock's positioned parent keeps space below the last line of the conversation. */
export function keepDock(el: HTMLElement | null): (() => void) | undefined {
  const page = el?.parentElement; if (!el || !page || typeof ResizeObserver === 'undefined') return undefined;
  const set = () => page.style.setProperty('--dk', `${page.clientHeight - el.offsetTop}px`), o = new ResizeObserver(set);
  set(); o.observe(el, { box: 'border-box' }); o.observe(page);
  return () => o.disconnect();
}

/** A short viewport can leave the active composer below the fold inside a stacked split,
 *  a new task, or a dock with attachments. Only scroll these containers on focus/reflow.
 *  Scrolling the document as well would compete with WebKit's own focus adjustment. */
export function revealComposer(field: HTMLTextAreaElement) {
  const form = field.form;
  if (!form || typeof ResizeObserver === 'undefined') return;
  const containers = ['.dk', '.start-page', '.split'].flatMap(selector => {
    const el = field.closest<HTMLElement>(selector);
    return el ? [el] : [];
  });
  const reveal = () => {
    if (document.activeElement !== field) return;
    for (const el of containers) {
      if (el.scrollHeight <= el.clientHeight) continue;
      const clip = el.getBoundingClientRect(), roomAbove = field.getBoundingClientRect().top - clip.top;
      // Include the send row when it fits, giving the text field priority.
      const overflow = form.getBoundingClientRect().bottom - clip.bottom;
      const delta = Math.min(roomAbove, Math.max(0, overflow));
      if (delta) el.scrollTop += delta;
    }
  };
  const observer = new ResizeObserver(reveal);
  for (const el of [field, form, ...containers]) observer.observe(el);
  field.addEventListener('focus', reveal);
  return () => { observer.disconnect(); field.removeEventListener('focus', reveal); };
}

/** From one shape to the next in one move, rather than a jump. */
export function morph(el: HTMLElement | null, from: number): void {
  const to = el?.offsetHeight ?? 0; if (!el?.animate || !from || Math.abs(to - from) < 4 || matchMedia('(prefers-reduced-motion: reduce)').matches) return;
  el.animate([{ height: `${from}px` }, { height: `${to}px` }], { duration: 420, easing: EASE });
}

const KEYBOARD = 120;   // a keyboard takes at least this much; toolbars and bars take less

type Box = { height: number; top: number; keys: boolean };
const fixedTop = (origin: number) => Math.max(0, Math.round(-origin));

/**
 * The part of the screen the app should fill. On an iPhone the keyboard lies over the page instead of making it
 * shorter, so the app follows the visible part while something is typed. An iPhone home-screen app is often told a
 * height without the status bar, which it fills anyway. A keyboard-short height with nothing focused (on opening or
 * coming back) is real: the phone draws nothing below it, so the app keeps the composer inside it (seen on a phone:
 * i590 with the composer placed at 752-912 and nothing drawn past 590).
 *
 * Where it goes is measured, not worked out from the reported offset: `origin` is where a box fixed at the top
 * actually lands, from the top of what is seen. iOS scrolls the page under fixed boxes by the keyboard's height
 * in one state (origin -427, offset 427) and reports an offset the page has already taken up in another (origin 0,
 * offset 68); only the measurement is right in both.
 */
export function viewportBox(v: { app: boolean; full: number; typing: boolean; height: number; origin: number }): Box {
  const keys = v.typing && v.full - v.height > KEYBOARD;
  // A status-bar-short or sliver height (69, 0: a passing glitch) is filled; a keyboard-short one is kept.
  const fill = v.app && !keys && (v.full - v.height <= KEYBOARD || v.height < v.full / 2);
  const height = Math.round(fill ? Math.max(v.full, v.height) : v.height);
  return { height, top: fixedTop(v.origin), keys };
}

type DuoReading = {
  width: number; layoutHeight: number; inner: number; height: number; scale: number; origin: number; typing: boolean;
};

/** On Duo, either viewport can lag the keyboard until blur. Keep the unzoomed layout height
 *  and the last plausible keyboard reading for this width only, never the cover screen's size.
 *  The split keyboard and its accessory bar leave 323 of 669 points visible on this device. */
export function duoViewport() {
  let width = 0, full = 0, lastVisible = 0;
  return (v: DuoReading): Box => {
    if (width !== v.width) { width = v.width; full = lastVisible = 0; }
    const scale = Math.max(1, v.scale);
    // On a fold/rotation, innerHeight can still refer to the previous orientation.
    full = Math.max(full, v.layoutHeight || Math.max(v.inner, v.height));
    // A zero or a sliver during a transition isn't a usable keyboard measurement.
    const visible = Math.min(v.inner > KEYBOARD ? v.inner : full, v.height > KEYBOARD ? v.height : full);
    const top = fixedTop(v.origin);
    if (!v.typing) return { height: Math.round(scale > 1.01 ? full : visible), top, keys: false };

    // A restored app can open with even 100vh already keyboard-short. Don't halve it twice.
    if (full < width / 2) return { height: Math.round(visible), top, keys: true };
    // visualViewport.height is already in zoomed CSS pixels. Only scale the fallback.
    const unzoomed = visible * scale;
    if (unzoomed >= full * 0.3 && unzoomed <= full * 0.5) lastVisible = unzoomed;
    const limit = (lastVisible || full * 0.48) / scale;
    return { height: Math.round(Math.min(visible, limit)), top, keys: true };
  };
}

/** Whether a keyboard may be up for the element that has the focus. */
export function typingIn(el: Element | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  if (el.isContentEditable) return true;
  if (el instanceof HTMLTextAreaElement) return !el.readOnly && !el.disabled;
  if (el instanceof HTMLInputElement) return !el.readOnly && !el.disabled && !['button', 'checkbox', 'radio', 'range', 'color', 'file', 'submit', 'reset', 'image', 'hidden'].includes(el.type);
  return el instanceof HTMLSelectElement;
}

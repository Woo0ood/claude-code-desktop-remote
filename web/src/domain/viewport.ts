const KEYBOARD = 120;   // a keyboard takes at least this much; toolbars and bars take less

/**
 * The part of the screen the app should fill. On an iPhone the keyboard lies over the page instead of making it
 * shorter, so the app follows the visible part while something is typed. That is the only time a keyboard can be
 * up: an iPhone home-screen app is sometimes told a keyboard-short height with nothing focused (on opening or
 * coming back), and an offset from the keyboard can outlive it; neither may shrink the app.
 *
 * Where it goes is measured, not worked out from the reported offset: `origin` is where a box fixed at the top
 * actually lands, from the top of what is seen. iOS scrolls the page under fixed boxes by the keyboard's height
 * in one state (origin -427, offset 427) and reports an offset the page has already taken up in another (origin 0,
 * offset 68); only the measurement is right in both.
 */
export function viewportBox(v: { app: boolean; full: number; typing: boolean; height: number; origin: number }): { height: number; top: number; keys: boolean } {
  const keys = v.typing && v.full - v.height > KEYBOARD;
  const height = Math.round(keys ? v.height : v.app ? Math.max(v.full, v.height) : v.height);
  return { height, top: Math.max(0, Math.round(-v.origin)), keys };
}

/** Whether a keyboard may be up for the element that has the focus. */
export function typingIn(el: Element | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  if (el.isContentEditable) return true;
  if (el instanceof HTMLTextAreaElement) return !el.readOnly && !el.disabled;
  if (el instanceof HTMLInputElement) return !el.readOnly && !el.disabled && !['button', 'checkbox', 'radio', 'range', 'color', 'file', 'submit', 'reset', 'image', 'hidden'].includes(el.type);
  return el instanceof HTMLSelectElement;
}

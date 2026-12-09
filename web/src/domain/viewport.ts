const KEYBOARD = 120;   // a keyboard takes at least this much; toolbars and bars take less

/**
 * The part of the screen the app should fill. On an iPhone the keyboard lies over the page instead of making it
 * shorter, so the app follows the visible part while something is typed. That is the only time a keyboard can be
 * up: an iPhone home-screen app is sometimes told a keyboard-short height with nothing focused (on opening or
 * coming back), and an offset from the keyboard can outlive it; neither may shrink or move the app.
 * A home-screen app on iOS 26 shrinks the page itself (`inner`) to above the keyboard, yet still reports an offset:
 * the visible part can only slide within the page, so an offset beyond what the page leaves over is already counted.
 */
export function viewportBox(v: { app: boolean; full: number; inner: number; typing: boolean; height: number; offsetTop: number }): { height: number; top: number; keys: boolean } {
  const keys = v.typing && v.full - v.height > KEYBOARD;
  const height = Math.round(keys ? v.height : v.app ? Math.max(v.full, v.height) : v.height);
  const room = Math.max(0, Math.round(v.inner) - height);
  return { height, top: keys ? Math.min(room, Math.max(0, Math.round(v.offsetTop))) : 0, keys };
}

/** Whether a keyboard may be up for the element that has the focus. */
export function typingIn(el: Element | null): boolean {
  if (!(el instanceof HTMLElement)) return false;
  if (el.isContentEditable) return true;
  if (el instanceof HTMLTextAreaElement) return !el.readOnly && !el.disabled;
  if (el instanceof HTMLInputElement) return !el.readOnly && !el.disabled && !['button', 'checkbox', 'radio', 'range', 'color', 'file', 'submit', 'reset', 'image', 'hidden'].includes(el.type);
  return el instanceof HTMLSelectElement;
}

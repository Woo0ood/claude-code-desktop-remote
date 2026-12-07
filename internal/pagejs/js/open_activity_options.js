const [rootID, useClick] = arguments;
if (!rootID) return false;
const root = document.getElementById(rootID);
const menus = Array.from(document.querySelectorAll('[role="menu"]')).filter(menu => menu.getClientRects().length);
if (menus.length !== 1 || menus[0] !== root) return false;
const clean = s => (s || '').replace(/[\u200B-\u200D\uFEFF\u00AD\u2060\uE000-\uF8FF]/g, '').replace(/\s+/g, ' ').trim();
const item = Array.from(root.querySelectorAll('[role^="menuitem"]'))
  .find(item => /^Last activity/i.test(clean(item.textContent)));
if (!item || item.getAttribute('aria-expanded') === 'true' || item.getAttribute('aria-disabled') === 'true') return false;
if (useClick) {
  item.click();
} else {
  const rect = item.getBoundingClientRect();
  const options = {bubbles: true, clientX: rect.left + 10, clientY: rect.top + rect.height / 2};
  for (const type of ['pointerenter', 'pointerover', 'pointermove']) item.dispatchEvent(new PointerEvent(type, options));
  for (const type of ['mouseenter', 'mouseover', 'mousemove']) item.dispatchEvent(new MouseEvent(type, options));
}
return true;

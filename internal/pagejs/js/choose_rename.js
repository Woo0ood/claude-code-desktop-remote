const [id, menuID] = arguments;
const row = Array.from(document.querySelectorAll('[data-row-key^="code:"]'))
  .find(row => row.getAttribute('data-row-key') === 'code:' + id);
const trigger = row && Array.from(row.querySelectorAll('[aria-label]'))
  .find(el => /^More options/i.test(el.getAttribute('aria-label') || ''));
const menus = Array.from(document.querySelectorAll('[role="menu"]')).filter(menu => menu.getClientRects().length);
if (!trigger || trigger.getAttribute('aria-controls') !== menuID || trigger.getAttribute('aria-expanded') !== 'true'
    || menus.length !== 1 || menus[0].id !== menuID || row.querySelector('input[aria-label^="Rename" i]')) return false;
if (Array.from(document.querySelectorAll('[role="dialog"],[role="alertdialog"]'))
    .some(dialog => dialog.offsetParent !== null && dialog.getAttribute('aria-modal') !== 'false')) return false;
const clean = s => (s || '').replace(/[\u200B-\u200D\uFEFF\u00AD\u2060\uE000-\uF8FF]/g, '').replace(/\s+/g, ' ').trim();
const items = Array.from(menus[0].querySelectorAll('[role="menuitem"]'))
  .filter(item => item.offsetParent !== null && clean(item.textContent).replace(/([a-z])[A-Z]$/, '$1').toLowerCase() === 'rename');
if (items.length !== 1 || items[0].disabled || items[0].getAttribute('aria-disabled') === 'true'
    || items[0].hasAttribute('data-disabled')) return false;
const button = items[0], rect = button.getBoundingClientRect();
const opts = {bubbles: true, clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2};
for (const event of ['pointerenter', 'pointerover', 'pointermove', 'pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
  button.dispatchEvent(event.startsWith('pointer') ? new PointerEvent(event, opts) : new MouseEvent(event, opts));
}
return true;

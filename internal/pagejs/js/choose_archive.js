const [id, menuID, force] = arguments;
const row = Array.from(document.querySelectorAll('[data-row-key^="code:"]'))
  .find(row => row.getAttribute('data-row-key') === 'code:' + id);
const labels = row ? Array.from(row.querySelectorAll('[aria-label]')) : [];
const trigger = labels.find(el => /^More options/i.test(el.getAttribute('aria-label') || ''));
const menus = Array.from(document.querySelectorAll('[role="menu"]')).filter(menu => menu.getClientRects().length);
if (!trigger || trigger.getAttribute('aria-controls') !== menuID || trigger.getAttribute('aria-expanded') !== 'true'
    || menus.length !== 1 || menus[0].id !== menuID) return 'changed';
if (Array.from(document.querySelectorAll('[role="dialog"],[role="alertdialog"]'))
    .some(dialog => dialog.offsetParent !== null && dialog.getAttribute('aria-modal') !== 'false')) return 'dialog';
if (labels.some(el => /^archived\b/i.test(el.getAttribute('aria-label').trim()))) return 'archived';
const blocker = labels.find(el => /^(running|awaiting input|unread)\b/i.test(el.getAttribute('aria-label').trim()));
if (!force && blocker) return 'PROTECTED: ' + blocker.getAttribute('aria-label').trim().toLowerCase();
const clean = s => (s || '').replace(/[\u200B-\u200D\uFEFF\u00AD\u2060\uE000-\uF8FF]/g, '').replace(/\s+/g, ' ').trim();
const items = Array.from(menus[0].querySelectorAll('[role="menuitem"],[role="menuitemradio"]'))
  .filter(item => item.offsetParent !== null && clean(item.textContent).replace(/([a-z])[A-Z]$/, '$1').toLowerCase() === 'archive');
if (items.length !== 1 || items[0].disabled || items[0].getAttribute('aria-disabled') === 'true'
    || items[0].hasAttribute('data-disabled')) return 'not-offered';
const button = items[0], rect = button.getBoundingClientRect();
const opts = {bubbles: true, cancelable: true, clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2,
  button: 0, isPrimary: true, pointerId: 1, pointerType: 'mouse'};
for (const event of ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
  button.dispatchEvent(event.startsWith('pointer') ? new PointerEvent(event, opts) : new MouseEvent(event, opts));
}
return 'ok';

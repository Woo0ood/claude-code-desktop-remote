const [id, expected, index, force] = arguments;
if (Array.from(document.querySelectorAll('[role="menu"]')).some(menu => menu.getClientRects().length)) return 'dialog';
const row = Array.from(document.querySelectorAll('[data-row-key^="code:"]'))
  .find(row => row.getAttribute('data-row-key') === 'code:' + id);
if (!row) return 'changed';
const labels = Array.from(row.querySelectorAll('[aria-label]'), el => el.getAttribute('aria-label').trim());
if (labels.some(label => /^archived\b/i.test(label))) return 'archived';
const blocker = labels.find(label => /^(running|awaiting input|unread)\b/i.test(label));
if (!force && blocker) return 'PROTECTED: ' + blocker.toLowerCase();
const dialogs = Array.from(document.querySelectorAll('[role="dialog"],[role="alertdialog"]'))
  .filter(dialog => dialog.offsetParent !== null && dialog.getAttribute('aria-modal') !== 'false');
if (dialogs.length !== 1) return 'dialog';
const dialog = dialogs[0], labelledBy = dialog.getAttribute('aria-labelledby') ?? '';
const clean = s => (s || '').replace(/[\u200B-\u200D\uFEFF\u00AD\u2060\uE000-\uF8FF]/g, '').replace(/\s+/g, ' ').trim();
const buttons = Array.from(dialog.querySelectorAll('button')).filter(button => button.offsetParent !== null);
const heading = clean(dialog.getAttribute('aria-label') || document.getElementById(labelledBy)?.textContent
  || dialog.querySelector('[role="heading"],h1,h2,h3')?.textContent);
const labelsNow = buttons.map(button => clean(button.textContent) || clean(button.getAttribute('aria-label')));
if ((dialog.id || '') !== expected.identity[0] || labelledBy !== expected.identity[1]
    || (dialog.getAttribute('aria-describedby') ?? '') !== expected.identity[2]
    || (dialog.getAttribute('data-session-id') ?? '') !== expected.session
    || heading !== expected.heading || clean(dialog.innerText) !== expected.text
    || JSON.stringify(labelsNow) !== JSON.stringify(expected.buttons)) return 'dialog';
const button = buttons[index];
if (!button || button.disabled || button.getAttribute('aria-disabled') === 'true' || button.hasAttribute('data-disabled')) return 'dialog';
const rect = button.getBoundingClientRect();
const opts = {bubbles: true, cancelable: true, clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2,
  button: 0, isPrimary: true, pointerId: 1, pointerType: 'mouse'};
for (const event of ['pointerdown', 'mousedown', 'pointerup', 'mouseup', 'click']) {
  button.dispatchEvent(event.startsWith('pointer') ? new PointerEvent(event, opts) : new MouseEvent(event, opts));
}
return 'ok';

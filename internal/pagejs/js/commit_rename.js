const [id, before, title] = arguments;
if (Array.from(document.querySelectorAll('[role="menu"]')).some(menu => menu.getClientRects().length)
    || Array.from(document.querySelectorAll('[role="dialog"],[role="alertdialog"]'))
      .some(dialog => dialog.offsetParent !== null && dialog.getAttribute('aria-modal') !== 'false')) return false;
const row = Array.from(document.querySelectorAll('[data-row-key^="code:"]'))
  .find(row => row.getAttribute('data-row-key') === 'code:' + id);
const inputs = row?.querySelectorAll('input[aria-label^="Rename" i]');
if (inputs?.length !== 1) return false;
const input = inputs[0];
if (input.offsetParent === null || input.disabled || input.readOnly || input.getAttribute('aria-disabled') === 'true'
    || input.value !== before) return false;
const setter = Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype, 'value').set;
input.focus();
setter.call(input, title);
input.dispatchEvent(new Event('input', {bubbles: true}));
for (const event of ['keydown', 'keyup']) {
  input.dispatchEvent(new KeyboardEvent(event, {key: 'Enter', code: 'Enter', keyCode: 13, which: 13, bubbles: true}));
}
return true;

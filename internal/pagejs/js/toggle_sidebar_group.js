if (Array.from(document.querySelectorAll('[role="menu"]')).some(menu => menu.getClientRects().length)) return false;
const [key, expanded] = arguments;
if (!key.startsWith('label:')) return false;
const row = Array.from(document.querySelectorAll('[data-row-key^="label:"]'))
  .find(r => r.getAttribute('data-row-key') === key);
const button = row?.querySelector('[aria-expanded]');
if (button?.getAttribute('aria-expanded') !== String(expanded) || button.disabled) return false;
button.click();
return true;

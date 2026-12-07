const [id] = arguments;
if (Array.from(document.querySelectorAll('[role="menu"]')).some(menu => menu.getClientRects().length)) return false;
const row = Array.from(document.querySelectorAll('[data-row-key^="code:"]'))
  .find(row => row.getAttribute('data-row-key') === 'code:' + id);
const button = row && Array.from(row.querySelectorAll('[aria-label]'))
  .find(button => /^More options/i.test(button.getAttribute('aria-label') || ''));
if (!button || button.disabled || button.getAttribute('aria-expanded') === 'true'
    || button.getAttribute('aria-disabled') === 'true') return false;
button.click();
return true;

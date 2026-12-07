if (Array.from(document.querySelectorAll('[role="menu"]')).some(menu => menu.getClientRects().length)) return false;
const button = Array.from(document.querySelectorAll('button[aria-label]')).find(button =>
  /^Filter( [(]active[)])?$/i.test(button.getAttribute('aria-label') || '')
  && button.getAttribute('aria-haspopup') === 'menu');
if (!button || button.disabled || button.getAttribute('aria-expanded') === 'true'
    || button.getAttribute('aria-disabled') === 'true') return false;
button.click();
return true;

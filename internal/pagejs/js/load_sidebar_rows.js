if (Array.from(document.querySelectorAll('[role="menu"]')).some(menu => menu.getClientRects().length)) return false;
const [preferred] = arguments;
const rows = Array.from(document.querySelectorAll('[data-row-key^="label:"]'));
const key = row => row.getAttribute('data-row-key') || '';
const scoped = /^label:(showmore|fetchmore)/.test(preferred) && rows.find(row => key(row) === preferred);
const more = scoped || rows.find(row => /^label:showmore/.test(key(row)))
  || rows.find(row => /^label:fetchmore/.test(key(row)));
if (!more) return false;
const button = more.querySelector('button') || more.querySelector('[data-row-main-button]') || more;
if (button.disabled || button.getAttribute('aria-disabled') === 'true') return false;
button.click();
return true;

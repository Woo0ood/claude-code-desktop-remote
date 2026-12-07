const [id] = arguments;
if (Array.from(document.querySelectorAll('[role="menu"]')).some(menu => menu.getClientRects().length)) return false;
const row = Array.from(document.querySelectorAll('[data-row-key^="code:"]'))
  .find(row => row.getAttribute('data-row-key') === 'code:' + id);
if (!row) return false;
row.scrollIntoView({block: 'center', behavior: 'instant'});
return true;

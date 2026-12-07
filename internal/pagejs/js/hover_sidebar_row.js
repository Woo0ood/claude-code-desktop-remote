const [id] = arguments;
if (Array.from(document.querySelectorAll('[role="menu"]')).some(menu => menu.getClientRects().length)) return false;
const row = Array.from(document.querySelectorAll('[data-row-key^="code:"]'))
  .find(row => row.getAttribute('data-row-key') === 'code:' + id);
if (!row) return false;
const rect = row.getBoundingClientRect();
const options = {bubbles: true, clientX: rect.left + rect.width / 2, clientY: rect.top + rect.height / 2};
for (const type of ['pointerenter', 'pointerover', 'pointermove']) row.dispatchEvent(new PointerEvent(type, options));
for (const type of ['mouseenter', 'mouseover', 'mousemove']) row.dispatchEvent(new MouseEvent(type, options));
return true;

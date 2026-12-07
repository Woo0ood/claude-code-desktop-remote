const [id, value] = arguments;
// Puts away a rename box this server opened and typed into, when Claude did not take the new title.
const row = Array.from(document.querySelectorAll('[data-row-key^="code:"]'))
  .find(row => row.getAttribute('data-row-key') === 'code:' + id);
const inputs = row?.querySelectorAll('input[aria-label^="Rename" i]');
if (inputs?.length !== 1 || inputs[0].value !== value) return false;
inputs[0].dispatchEvent(new KeyboardEvent('keydown', {key: 'Escape', code: 'Escape', keyCode: 27, which: 27, bubbles: true}));
return true;

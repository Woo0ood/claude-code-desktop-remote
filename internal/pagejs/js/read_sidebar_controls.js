const [id, includeSession] = arguments;
const rows = Array.from(document.querySelectorAll('[data-row-key]'));
const key = row => row.getAttribute('data-row-key') || '';
const sessionRows = rows.filter(row => key(row).startsWith('code:'));
const row = sessionRows.find(row => key(row) === 'code:' + id);
const groupButtons = rows.filter(row => key(row).startsWith('label:')).flatMap(row => {
  const expanded = row.querySelector('[aria-expanded]')?.getAttribute('aria-expanded');
  return expanded === 'true' || expanded === 'false' ? [[key(row), expanded === 'true']] : [];
});
const rowButton = row && Array.from(row.querySelectorAll('[aria-label]'))
  .find(button => /^More options/i.test(button.getAttribute('aria-label') || ''));
const filterButton = Array.from(document.querySelectorAll('button[aria-label]')).find(button =>
  /^Filter( [(]active[)])?$/i.test(button.getAttribute('aria-label') || '')
  && button.getAttribute('aria-haspopup') === 'menu');
const controls = button => button?.getAttribute('aria-expanded') === 'true'
  ? button.getAttribute('aria-controls') || '' : '';
const filterMenu = controls(filterButton);
const root = filterMenu && document.getElementById(filterMenu);
const clean = s => (s || '').replace(/[\u200B-\u200D\uFEFF\u00AD\u2060\uE000-\uF8FF]/g, '').replace(/\s+/g, ' ').trim();
const activity = root ? Array.from(root.querySelectorAll('[role^="menuitem"]'))
  .find(item => /^Last activity/i.test(clean(item.textContent))) : undefined;
const activityMenu = controls(activity);
const submenu = activityMenu && document.getElementById(activityMenu);
const options = submenu ? Array.from(submenu.querySelectorAll('[role="menuitemradio"],[role="menuitemcheckbox"]')) : [];
const selected = options.filter(option => option.getAttribute('aria-checked') === 'true');
const lastActivity = selected.length === 1 && options.every(option => /^(\d+d|All)$/i.test(clean(option.textContent)))
  ? clean(selected[0].textContent) : '';
const controlsState = {
  rowFound: !!row,
  rows: sessionRows.length,
  groups: Object.fromEntries(groupButtons),
  rowMenu: controls(rowButton),
  filterMenu,
  activityMenu,
  lastActivity,
  menus: Array.from(document.querySelectorAll('[role="menu"]'))
    .filter(menu => menu.getClientRects().length).map(menu => menu.id),
};

if (includeSession) {
  const titleText = node => {
    if (node.nodeType === 3 || node.nodeType === 4) return node.textContent;
    if (node.nodeType !== 1 || node.matches('.sr-only,[role=tooltip],[hidden],[aria-hidden="true"],[data-find-omitted]')) return '';
    return Array.from(node.childNodes, titleText).join('');
  };
  const titleButton = row?.querySelector('[data-row-main-button]');
  const labels = row ? Array.from(row.querySelectorAll('[aria-label]'), el => el.getAttribute('aria-label').trim()) : [];
  const dialogs = Array.from(document.querySelectorAll('[role="dialog"],[role="alertdialog"]'))
    .filter(dialog => dialog.offsetParent !== null && dialog.getAttribute('aria-modal') !== 'false');
  const rename = row?.querySelector('input[aria-label^="Rename" i]');
  Object.assign(controlsState, {
    title: titleButton ? Array.from(titleButton.childNodes, titleText).join('').trim() : '',
    protections: labels.filter(label => /^(running|awaiting input|unread)\b/i.test(label)),
    archived: labels.some(label => /^archived\b/i.test(label)),
    renameInput: !!rename,
    renameValue: rename?.value || '',
    filter: filterButton?.getAttribute('aria-label') || '',
    peers: rows.map(key).filter(rowKey => rowKey !== 'code:' + id),
    page: {
      href: location.href,
      document: performance.timeOrigin,
      entry: window.navigation?.currentEntry?.key || '',
    },
    dialogs: dialogs.map(dialog => {
      const labelledBy = dialog.getAttribute('aria-labelledby') ?? '';
      const describedBy = dialog.getAttribute('aria-describedby') ?? '';
      return {
        identity: [dialog.id || '', labelledBy, describedBy],
        heading: clean(dialog.getAttribute('aria-label') || document.getElementById(labelledBy)?.textContent
          || dialog.querySelector('[role="heading"],h1,h2,h3')?.textContent),
        text: clean(dialog.innerText),
        session: dialog.getAttribute('data-session-id') ?? '',
        buttons: Array.from(dialog.querySelectorAll('button')).filter(button => button.offsetParent !== null)
          .map(button => clean(button.textContent) || clean(button.getAttribute('aria-label'))),
      };
    }),
  });
}
return controlsState;

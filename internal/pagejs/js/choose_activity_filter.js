const [rootID, submenuID, before, want] = arguments;
const root = document.getElementById(rootID);
const submenu = document.getElementById(submenuID);
const menus = Array.from(document.querySelectorAll('[role="menu"]')).filter(menu => menu.getClientRects().length);
if (!menus.includes(root) || !menus.includes(submenu) || menus.length !== 2 || root === submenu) return false;
const clean = s => (s || '').replace(/[\u200B-\u200D\uFEFF\u00AD\u2060\uE000-\uF8FF]/g, '').replace(/\s+/g, ' ').trim();
const owner = Array.from(root.querySelectorAll('[role^="menuitem"]')).find(item =>
  /^Last activity/i.test(clean(item.textContent)) && item.getAttribute('aria-expanded') === 'true'
  && item.getAttribute('aria-controls') === submenuID);
if (!owner) return false;
const options = Array.from(submenu.querySelectorAll('[role="menuitemradio"],[role="menuitemcheckbox"]'));
const selected = options.filter(option => option.getAttribute('aria-checked') === 'true');
if (selected.length !== 1 || clean(selected[0].textContent) !== before
    || !options.every(option => /^(\d+d|All)$/i.test(clean(option.textContent)))) return false;
const choice = options.find(option => clean(option.textContent) === want);
if (!choice || choice.getAttribute('aria-disabled') === 'true') return false;
choice.click();
return true;

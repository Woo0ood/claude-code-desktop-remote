const [key, mode, expected, page] = arguments;

function openDialog(c) {
  if (!(c.offsetWidth || c.offsetHeight)) return false;
  if (c.hasAttribute('data-closed') || c.hasAttribute('data-side')) return false;
  if (c.getAttribute('aria-modal') === 'false' ||
      c.closest?.('[data-cds=Toast],[role=region][aria-label=Notifications]')) return false;
  const style = getComputedStyle(c);
  return style.visibility !== 'hidden' && style.display !== 'none' &&
    Number(style.opacity) > 0.05 && style.pointerEvents !== 'none';
}

function disabled(button) {
  return button.disabled || button.matches?.(':disabled') || button.getAttribute?.('aria-disabled') === 'true';
}

// The phone receives the snapshot via Go's JSON decoder, which replaces
// a lone surrogate at a text boundary with the replacement character.
function snapshotSlice(text, size) {
  return text.slice(0, size).replace(/[\uD800-\uDFFF]/gu, '\uFFFD');
}

function find() {
  if (page && (location.href !== page.href || performance.timeOrigin !== page.document ||
      (window.navigation?.currentEntry?.key || '') !== page.entry)) return {status:'changed'};
  let visible = 0;
  let match;
  for (const box of document.querySelectorAll('[role=dialog],[role=alertdialog]')) {
    if (!openDialog(box)) continue;
    const text = (box.innerText || '').split(String.fromCharCode(10)).join(' ').trim();
    if (!text) continue;
    ++visible;
    if (mode !== 'snapshot' && snapshotSlice(text, 80) !== key) continue;
    if (visible !== 1) return {status:'changed'};
    const all = Array.from(box.querySelectorAll('button'));
    const label = b => snapshotSlice((b.textContent || '').trim(), 40);
    const buttons = all.slice(0, 6).filter(b => /[A-Za-z0-9]/.test(label(b)));
    const identity = JSON.stringify([box.getAttribute('id'), text,
      all.map(b => [label(b), b.getAttribute?.('aria-label'), !!disabled(b)])]);
    if (mode === 'snapshot') return {text:snapshotSlice(text, 300), identity, buttons:buttons.map(label)};
    match = {status:'present', identity, buttons:buttons.map(label), box, nodes:buttons, all};
  }
  if (mode === 'snapshot') return null;
  return visible > 1 && match ? {status:'changed'} : match || {status:'gone'};
}

const state = find();
if (mode === 'snapshot' || mode === 'nodes') return state;
if (mode !== 'escape') return {status:state.status, identity:state.identity, buttons:state.buttons};
return (async function () {
  if (state.status !== 'present') return state.status;
  if (state.identity !== expected) return 'changed';
  if (!state.nodes.some(button => button.isConnected && !disabled(button))) return 'unsafe';

  const sessions = window['claude.web']?.LocalSessions;
  const id = String(location.href).split('/').pop();
  if (!/^local_[\w-]+$/.test(id) || typeof sessions?.getSession !== 'function') return 'unsafe';
  let session;
  try {
    session = await sessions.getSession(id);
  } catch {
    return 'unsafe';
  }
  const after = find();
  if (after.status !== 'present') return after.status;
  if (state.box !== after.box || after.identity !== expected) return 'changed';
  if (!session || session.isRunning !== false ||
      (session.turnRunning !== undefined && session.turnRunning !== false)) return 'unsafe';
  return 'ready';
})();

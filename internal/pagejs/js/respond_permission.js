const [id, expected, decision, patch] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.respondToToolPermission !== 'function') return 'no-respond';
  if (typeof sessions.getSession !== 'function') return 'no-read';

  let session;
  try {
    session = await sessions.getSession(id);
  } catch {
    return 'unreadable';
  }
  if (!session) return 'unreadable';
  const matches = (session.pendingToolPermissions || []).filter(p => p.requestId === expected.requestId);
  const p = matches[0];
  if (matches.length !== 1 || p.toolName !== expected.toolName || p.cliToolUseId !== expected.cliToolUseId ||
      JSON.stringify(p.input || {}) !== JSON.stringify(expected.input) ||
      JSON.stringify(p.suggestions || []) !== JSON.stringify(expected.suggestions) ||
      !!p.onlyOnCard !== expected.onlyOnCard) return 'changed';

  try {
    if (patch) await sessions.respondToToolPermission(p.requestId, decision, Object.assign({}, p.input, patch));
    else await sessions.respondToToolPermission(p.requestId, decision);
  } catch {
    return 'response-error';
  }
  return 'submitted';
})();

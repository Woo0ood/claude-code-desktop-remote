const [id, action, taskId] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  const method = { dismiss: 'popBackgroundTaskSuggestionById', retry: 'retryStart', import: 'confirmImportedSessionResume' }[action];
  if (!method) return 'changed';
  if (typeof sessions?.[method] !== 'function') return 'no-' + method;
  if (typeof sessions.getSession !== 'function') return 'no-getSession';

  let session;
  try {
    session = await sessions.getSession(id);
  } catch {
    return 'unreadable';
  }
  if (!session) return 'unreadable';
  // Check the notice is still there, as Claude Desktop shows it, before pressing its button.
  const chip = (session.backgroundTaskSuggestions || []).find(c => c && c.id === taskId);
  if (action === 'dismiss' && (!chip || chip.offer === true)) return 'changed';
  if (action === 'retry' && !session.canRetryStart) return 'changed';
  if (action === 'import' && !session.importedUnconfirmed) return 'changed';

  try {
    const ok = action === 'dismiss' ? await sessions.popBackgroundTaskSuggestionById(id, taskId, false) : await sessions[method](id);
    return ok === false ? 'changed' : 'submitted';
  } catch {
    return 'response-error';
  }
})();

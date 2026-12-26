const [parentId, openedBy] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.startBtwChild !== 'function') return { missing: 'startBtwChild' };
  try {
    // The bridge takes (parentSessionId, sessionId, openedBy); no session id means a new fork.
    const result = await sessions.startBtwChild(parentId, undefined, openedBy);
    if (result && typeof result === 'object') return result;
    return { status: 'failed' };
  } catch (e) {
    return { status: 'failed' };
  }
})();

const [id, list] = arguments;
return (async () => {
  const sessions = window['claude.web']?.LocalSessions;
  let session;
  if (list) {
    if (typeof sessions?.getSessionList !== 'function') return { missing: 'getSessionList' };
    const value = await sessions.getSessionList();
    const items = Array.isArray(value) ? value : Array.isArray(value?.sessions)
      ? value.sessions : Object.values(value || {});
    session = items.find(item => item && (item.sessionId === id || item.id === id));
  } else {
    if (typeof sessions?.getSession !== 'function') return { missing: 'getSession' };
    session = await sessions.getSession(id);
  }
  return {
    found: !!session,
    running: !!session?.isRunning,
    turn: !!session?.turnRunning,
    title: session?.title || '',
    archived: typeof session?.isArchived === 'boolean' ? session.isArchived : null,
    sideChat: !!session?.spawnedFrom?.btw,
  };
})();

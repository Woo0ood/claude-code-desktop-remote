const [id] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.getSession !== 'function') return {missing: 'getSession'};
  const session = await sessions.getSession(id);
  if (!session) return {exists: false};
  if (typeof session.isRunning !== 'boolean') return {missing: 'getSession.isRunning'};
  return {
    exists: true,
    running: !!session.isRunning,
    turn: !!session.turnRunning,
    held: !!session.heldInput,
    activity: String(session.lastActivityAt || ''),
  };
})();

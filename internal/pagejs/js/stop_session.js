const [id] = arguments;
return (async () => {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.stop !== 'function') return 'missing';
  try {
    await sessions.stop(id);
    return 'ok';
  } catch {
    return 'bridge-error';
  }
})();

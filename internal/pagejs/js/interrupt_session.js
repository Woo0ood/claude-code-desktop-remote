const [id] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.interrupt !== 'function') return {missing: 'interrupt'};
  try {
    await sessions.interrupt(id);
    return {ok: true};
  } catch (_) {
    return {threw: true};
  }
})();

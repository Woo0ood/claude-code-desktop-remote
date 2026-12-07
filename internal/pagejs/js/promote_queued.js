const [id, uuid] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.promoteQueuedMessage !== 'function') return {missing: 'promoteQueuedMessage'};
  try {
    return {ok: (await sessions.promoteQueuedMessage(id, uuid)) === true};
  } catch (_) {
    return {threw: true};
  }
})();

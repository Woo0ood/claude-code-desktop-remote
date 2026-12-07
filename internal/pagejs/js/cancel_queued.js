const [id, uuid] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.cancelQueuedMessage !== 'function') return {missing: 'cancelQueuedMessage'};
  try {
    return {ok: (await sessions.cancelQueuedMessage(id, uuid)) === true};
  } catch (_) {
    return {threw: true};
  }
})();

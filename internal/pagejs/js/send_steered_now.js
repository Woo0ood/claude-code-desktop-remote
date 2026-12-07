const [id, uuid] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.sendSteeredNow !== 'function') return {missing: 'sendSteeredNow'};
  try {
    return {ok: (await sessions.sendSteeredNow(id, uuid)) === true};
  } catch (_) {
    return {threw: true};
  }
})();

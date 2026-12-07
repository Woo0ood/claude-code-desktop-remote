const [id, dirs] = arguments;
// Lets one session read and write in more folders, as "Add folder" in Claude does; recorded for that session only.
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.addDirectories !== 'function') return {missing: 'addDirectories'};
  try {
    return (await sessions.addDirectories(id, dirs)) === false ? {rejected: true} : {ok: true};
  } catch (_) {
    return {threw: true};
  }
})();

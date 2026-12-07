const [id, body, uuid] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.sendMessage !== 'function') return {missing: 'sendMessage'};
  try {
    const result = await sessions.sendMessage(id, body, undefined, undefined, undefined, 'next', undefined, uuid);
    return result === false ? {rejected: true} : {ok: true};
  } catch (e) {
    // Claude checks workspace trust before it writes anything.
    if (/trust_required|WorkspaceTrustError/.test(String(e?.message ?? e))) return {trust: true};
    return {threw: true};
  }
})();

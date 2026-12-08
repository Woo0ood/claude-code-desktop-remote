const [id, promptId, kind, choice] = arguments;
return (async function () {
  const sessions = window['claude.web']?.LocalSessions;
  if (typeof sessions?.getSession !== 'function') return 'no-getSession';
  const method = { refusal: 'respondToRefusalFallbackPrompt', autoMode: 'respondToAutoModeServerFallbackPrompt', trust: 'answerPendingCwdTrust' }[kind];
  if (!method) return 'changed';
  if (typeof sessions[method] !== 'function') return 'no-' + method;

  let session;
  try {
    session = await sessions.getSession(id);
  } catch {
    return 'unreadable';
  }
  if (!session) return 'unreadable';
  const prompt = { refusal: session.pendingRefusalFallbackPrompt, autoMode: session.pendingAutoModeServerFallbackPrompt, trust: session.pendingCwdTrustPrompt }[kind];
  if (!prompt || String(prompt.promptId) !== promptId) return 'changed';

  try {
    // The same calls Claude Desktop's own buttons make.
    const ok = kind === 'trust'
      ? await sessions.answerPendingCwdTrust(id, prompt.promptId, choice === 'trust')
      : await sessions[method](id, prompt.promptId, choice);
    return ok === false ? 'changed' : 'submitted';
  } catch {
    return 'response-error';
  }
})();

return (async (id, name) => {
  const sessions = window['claude.web'].LocalSessions;
  const result = await sessions.mcpEnableServer(id, name);
  // Authentication belongs to the desktop. Return only the action acknowledgement.
  if (result.authUrl || result.callbackExpected) return { signIn: true };
  if (result.error || result.errorCode) return { refused: true };
  return { queued: result.queued === true };
})(arguments[0], arguments[1]);

const [id] = arguments;
const LS = window['claude.web'].LocalSessions;
return (async () => {
  if (typeof LS.getSession !== 'function') return { missing: 'getSession' };
  const session = await LS.getSession(id);
  if (!session) return { error: 'NO_SUCH_SESSION' };
  const idle = session.isRunning === false && !session.turnRunning;
  if (!idle) return { error: 'REWIND_RUNNING' };
  const result = await LS.undoRewind(id);
  return result && !result.refusal && (Array.isArray(result.transcript) || typeof result.prefill === 'string')
    ? {} : { error: 'UNDO_UNAVAILABLE' };
})();

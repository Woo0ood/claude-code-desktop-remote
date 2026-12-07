const [id, uuid] = arguments;
const LS = window['claude.web'].LocalSessions;
return (async () => {
  const fork = await LS.forkSession(id, undefined, uuid ?? undefined);
  return typeof fork?.sessionId === 'string' && fork.sessionId && fork.sessionId !== id
    ? { sessionId: fork.sessionId } : { error: 'FORK_UNAVAILABLE' };
})();

const [target, owner] = arguments;
const LS = window['claude.web'].LocalSessions;
return (async () => {
  if (owner) {
    let match = '';
    for (const id of target) {
      const session = await LS.getSession(id);
      if (session?.spawnedFrom?.sessionId !== owner.sessionId || session.spawnedFrom.taskId !== owner.taskId) continue;
      if (match) return null; // More than one child is ambiguous.
      match = id;
    }
    return match;
  }
  const s = await LS.getSession(target);
  if (!s) return null;
  return {
    cwd: s.cwd, title: s.title, permissionMode: s.permissionMode, model: s.model, effort: s.effort,
    chips: (s.backgroundTaskSuggestions ?? []).map(({ id, title, prompt, cwd, useWorktree }) => ({
      id, title, prompt, cwd, useWorktree: !!useWorktree,
    })),
    spawnedFrom: s.spawnedFrom && { sessionId: s.spawnedFrom.sessionId, taskId: s.spawnedFrom.taskId, title: s.spawnedFrom.title },
  };
})();

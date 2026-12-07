const [owner] = arguments;
const LS = window['claude.web']?.LocalSessions;
return (async () => {
  if (typeof LS?.start !== 'function') return { missing: 'start' };
  if (typeof LS.getSession !== 'function') return { missing: 'getSession' };

  let parent;
  try {
    parent = await LS.getSession(owner.sessionId);
  } catch {
    return { code: 'BRIDGE_ERROR' };
  }
  if (!parent) return { code: 'NO_SUCH_SESSION' };
  const chip = (parent.backgroundTaskSuggestions ?? []).find(item => item.id === owner.taskId);
  if (!chip) return { code: 'NO_CHIP' };

  const spawnedFrom = { ...owner, title: chip.title, pendingPop: true };
  const args = {
    cwd: chip.cwd || parent.cwd, message: chip.prompt,
    permissionMode: parent.permissionMode || 'bypassPermissions', spawnedFrom,
  };
  if (parent.model) args.model = parent.model;
  if (parent.effort) args.effort = parent.effort;
  if (chip.useWorktree) args.useWorktree = true;
  const metadata = { cwd: args.cwd, model: args.model, effort: args.effort, spawnedFrom };
  try {
    const result = await LS.start(args);
    return { sessionId: result?.sessionId, metadata };
  } catch (error) {
    return /timed?\s*out|timeout/i.test(String(error?.message ?? error)) ? { metadata } : { refused: true };
  }
})();

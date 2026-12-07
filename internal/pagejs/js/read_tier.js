const [id, includeEffort] = arguments;
return (async function () {
  const LS = window['claude.web'].LocalSessions;
  const s = await LS.getSession(id);
  if (!s) return null;
  let getEffort = null;
  if (includeEffort) {
    try { getEffort = await LS.getEffort(id); } catch (_) {}
  }
  return { model: s.model, effort: s.effort, ultracode: !!s.ultracode,
    running: !!s.isRunning, getEffort, permissionMode: s.permissionMode ?? null };
})();

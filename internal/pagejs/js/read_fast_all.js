return (async function () {
  const all = await window['claude.web'].LocalSessions.getAll();
  const sessions = Object.create(null);
  for (const s of all) {
    if (s.fastModeState == null) continue;
    sessions[s.sessionId] = { state: s.fastModeState, reason: s.fastModeDisabledReason,
      offByCredits: s.fastModeOffByCredits, model: s.model,
      running: !!s.isRunning };
  }
  return { total: all.length, sessions };
})();

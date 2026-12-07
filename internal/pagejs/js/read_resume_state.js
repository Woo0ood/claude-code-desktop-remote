return (async () => {
  const api = window['claude.web'].LimitAutoResume;
  const state = await api.getLimitAutoResumeState();
  return {
    canChange: !!(state.hostOwns && !state.offByOrg && !state.offByOwnSettings),
    windows: state.windows.filter(w => w.deliveredAtMs === undefined).map(w => ({
      id: w.sessionId,
      // The coordinator's dueAt converts resetsAt from Unix seconds.
      resetMs: Number.isFinite(w.resetsAt) && w.resetsAt > 0 && w.resetsAt <= 8.64e12 ? w.resetsAt * 1000 : null,
      armed: w.armed,
    })),
  };
})();

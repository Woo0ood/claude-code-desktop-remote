const [id, armed] = arguments;
return (async () => {
  const api = window['claude.web']?.LimitAutoResume;
  if (typeof api?.getLimitAutoResumeState !== 'function') return { missing: 'getLimitAutoResumeState' };
  if (typeof api.setLimitAutoResumeArmed !== 'function') return { missing: 'setLimitAutoResumeArmed' };

  const state = await api.getLimitAutoResumeState();
  if (!state.hostOwns || state.offByOrg || state.offByOwnSettings ||
      !state.windows.some(w => w.deliveredAtMs === undefined && w.sessionId === id)) {
    return { status: 'changed' };
  }

  try {
    await api.setLimitAutoResumeArmed(id, armed);
    return { status: 'requested' };
  } catch {
    return { status: 'unknown' };
  }
})();

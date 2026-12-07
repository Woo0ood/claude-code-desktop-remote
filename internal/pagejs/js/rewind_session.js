const [id, uuid] = arguments;
const LS = window['claude.web'].LocalSessions;
return (async () => {
  if (typeof LS.getSession !== 'function') return { missing: 'getSession' };
  // Eligibility is asynchronous. Read the running state again before issuing the write.
  const latest = await LS.getSession(id);
  if (latest?.isRunning !== false || latest.turnRunning) return { error: 'REWIND_RUNNING' };
  const result = await LS.rewindV2(id, uuid);
  return typeof result?.prefill === 'string' ? { prefill: result.prefill } : { error: 'REWIND_UNAVAILABLE' };
})();

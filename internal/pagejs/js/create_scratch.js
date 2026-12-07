const LS = window['claude.web']?.LocalSessions;
return (async () => {
  if (typeof LS?.createScratchWorkspace !== 'function') return { missing: true };
  const result = await LS.createScratchWorkspace();
  return { cwd: result?.cwd, refusedReason: result?.refusedReason };
})();

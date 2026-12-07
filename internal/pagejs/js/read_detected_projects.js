const LS = window['claude.web'].LocalSessions;
return (async () => {
  const projects = await LS.getDetectedProjects?.();
  return {
    scratchAvailable: typeof LS.createScratchWorkspace === 'function',
    projects: (projects ?? []).map(({ path: cwd, name }) => ({ cwd, name })),
  };
})();

const [id] = arguments;
return (async () => {
  const session = await window['claude.web'].LocalSessions.getSession(id);
  if (!session) return null;
  return {
    cwd: session.cwd,
    branch: session.branch,
    running: session.isRunning,
    turnRunning: !!session.turnRunning,
    remote: !!(session.remoteTarget || session.sshConfig),
    prs: (session.prs || []).map(({ url, prNumber, repo, host }) => ({ url, prNumber, repo, host })),
  };
})();

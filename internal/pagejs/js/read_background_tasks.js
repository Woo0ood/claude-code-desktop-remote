const [id] = arguments;
const LS = window['claude.web'].LocalSessions;
return (async () => {
  const session = await LS.getSession(id);
  return session ? session.backgroundTasks ?? [] : null;
})();

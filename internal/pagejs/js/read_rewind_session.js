const [id] = arguments;
const LS = window['claude.web'].LocalSessions;
return (async () => {
  const session = await LS.getSession(id);
  if (!session) return null;
  return { idle: session.isRunning === false && !session.turnRunning };
})();

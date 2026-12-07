return (async (id) => {
  const sessions = window['claude.web'].LocalSessions;
  const s = await sessions.getSession(id);
  const text = s && !s.isRunning && typeof s.promptSuggestion === 'string' ? s.promptSuggestion.trim() : '';
  return text.slice(0, 500) || null;
})(arguments[0]);

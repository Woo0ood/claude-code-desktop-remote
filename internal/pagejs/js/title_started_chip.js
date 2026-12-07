const [id, title] = arguments;
const LS = window['claude.web'].LocalSessions;
return LS.updateSession(id, { title });

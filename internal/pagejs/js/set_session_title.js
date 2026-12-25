const [id, title] = arguments;
const LS = window['claude.web']?.LocalSessions;
if (typeof LS?.updateSession !== 'function') return false;
return Promise.resolve(LS.updateSession(id, { title, titleSource: 'user' })).then(() => true, () => false);

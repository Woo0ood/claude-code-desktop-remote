const [id, uuid] = arguments;
const LS = window['claude.web'].LocalSessions;
return (async () => await LS.canRewindTo(id, uuid) === true)();

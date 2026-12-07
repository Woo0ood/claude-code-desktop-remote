const [id, task] = arguments;
const LS = window['claude.web'].LocalSessions;
return LS.getTaskOutput(id, task);

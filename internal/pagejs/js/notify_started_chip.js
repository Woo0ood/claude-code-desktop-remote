const [owner, task, kind, id, title] = arguments;
const LS = window['claude.web'].LocalSessions;
return LS.notifySpawnedTaskStarted(owner, task, kind, id, title);

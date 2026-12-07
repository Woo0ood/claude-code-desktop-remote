const [id, mode] = arguments;
return window['claude.web'].LocalSessions.setPermissionMode(id, mode);

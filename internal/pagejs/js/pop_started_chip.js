const [owner, task, started] = arguments;
const LS = window['claude.web'].LocalSessions;
return LS.popBackgroundTaskSuggestionById(owner, task, started);

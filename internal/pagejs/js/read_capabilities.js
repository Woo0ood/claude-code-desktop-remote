const sessions = window['claude.web']?.LocalSessions;
const schedules = [window['claude.web']?.CCDScheduledTasks, window['claude.web']?.CoworkScheduledTasks];
const resume = window['claude.web']?.LimitAutoResume;
const getContextUsageSummary = typeof sessions?.getContextUsageSummary === 'function';
const getContextUsage = typeof sessions?.getContextUsage === 'function';
return {
  LocalSessions: !!sessions,
  sendMessage: typeof sessions?.sendMessage === 'function',
  cancelQueuedMessage: typeof sessions?.cancelQueuedMessage === 'function',
  sendSteeredNow: typeof sessions?.sendSteeredNow === 'function',
  promoteQueuedMessage: typeof sessions?.promoteQueuedMessage === 'function',
  interrupt: typeof sessions?.interrupt === 'function',
  stop: typeof sessions?.stop === 'function',
  getAll: typeof sessions?.getAll === 'function',
  getSupportedCommands: typeof sessions?.getSupportedCommands === 'function',
  setModel: typeof sessions?.setModel === 'function',
  setEffort: typeof sessions?.setEffort === 'function',
  applyFlagSettings: typeof sessions?.applyFlagSettings === 'function',
  setFastMode: typeof sessions?.setFastMode === 'function',
  setPermissionMode: typeof sessions?.setPermissionMode === 'function',
  getSession: typeof sessions?.getSession === 'function',
  getDetectedProjects: typeof sessions?.getDetectedProjects === 'function',
  start: typeof sessions?.start === 'function',
  updateSession: typeof sessions?.updateSession === 'function',
  popBackgroundTaskSuggestionById: typeof sessions?.popBackgroundTaskSuggestionById === 'function',
  retryStart: typeof sessions?.retryStart === 'function',
  confirmImportedSessionResume: typeof sessions?.confirmImportedSessionResume === 'function',
  acceptSideSessionOffer: typeof sessions?.acceptSideSessionOffer === 'function',
  notifySpawnedTaskStarted: typeof sessions?.notifySpawnedTaskStarted === 'function',
  canRewindTo: typeof sessions?.canRewindTo === 'function',
  rewindV2: typeof sessions?.rewindV2 === 'function',
  undoRewind: typeof sessions?.undoRewind === 'function',
  forkSession: typeof sessions?.forkSession === 'function',
  startBtwChild: typeof sessions?.startBtwChild === 'function',
  getTaskOutput: typeof sessions?.getTaskOutput === 'function',
  stopTask: typeof sessions?.stopTask === 'function',
  getAllScheduledTasks: schedules.some(api => typeof api?.getAllScheduledTasks === 'function'),
  updateScheduledTaskStatus: schedules.some(api => typeof api?.updateScheduledTaskStatus === 'function'),
  getSessionCliMcpServers: typeof sessions?.getSessionCliMcpServers === 'function',
  mcpReconnect: typeof sessions?.mcpReconnect === 'function',
  mcpEnableServer: typeof sessions?.mcpEnableServer === 'function',
  respondToToolPermission: typeof sessions?.respondToToolPermission === 'function',
  listSessionDirectory: typeof sessions?.listSessionDirectory === 'function',
  searchSessions: typeof sessions?.searchSessions === 'function',
  getContextUsageSummary,
  getContextUsage,
  contextUsage: getContextUsageSummary || getContextUsage,
  getLimitAutoResumeState: typeof resume?.getLimitAutoResumeState === 'function',
  setLimitAutoResumeArmed: typeof resume?.setLimitAutoResumeArmed === 'function',
  planUsage: window.location?.origin === 'https://' + 'claude' + '.ai'
    && typeof fetch === 'function'
    && typeof document !== 'undefined' && 'cookie' in document
    && typeof globalThis.AbortSignal?.timeout === 'function',
};

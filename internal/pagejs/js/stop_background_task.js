const [id, task] = arguments;
const LS = window['claude.web']?.LocalSessions;
return (async () => {
  if (typeof LS?.getSession !== 'function') return { missing: 'getSession' };
  const tasks = (await LS.getSession(id))?.backgroundTasks;
  if (!tasks?.some(row => row.taskId === task)) return { status: 'gone' };
  if (typeof LS.stopTask !== 'function') return { missing: 'stopTask' };
  await LS.stopTask(id, task);
  return { status: 'requested' };
})();

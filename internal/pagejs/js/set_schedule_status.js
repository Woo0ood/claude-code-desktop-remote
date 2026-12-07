return (async (id, enabled) => {
  const api = window['claude.web']?.CoworkScheduledTasks;
  if (typeof api?.getAllScheduledTasks !== 'function') return { missing: 'getAllScheduledTasks' };
  const task = (await api.getAllScheduledTasks()).find(task => task.id === id);
  if (!task || task.migratedToRemote || task.migratedToRemoteAt) return { accepted: false };
  if (task.enabled === enabled) return { accepted: true };
  return { accepted: (await api.updateScheduledTaskStatus(id, enabled ? 'enabled' : 'disabled')) === true };
})(arguments[0], arguments[1]);

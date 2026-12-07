return (async (key, enabled) => {
  const web = window['claude.web'];
  // "<list>:<id>" as read_schedule returns it; a bare ID is an older Cowork ID.
  const at = key.indexOf(':');
  const [source, id] = at > 0 ? [key.slice(0, at), key.slice(at + 1)] : ['cowork', key];
  const api = source === 'code' ? web?.CCDScheduledTasks : source === 'cowork' ? web?.CoworkScheduledTasks : undefined;
  if (typeof api?.getAllScheduledTasks !== 'function') return { missing: 'getAllScheduledTasks' };
  if (typeof api.updateScheduledTaskStatus !== 'function') return { missing: 'updateScheduledTaskStatus' };
  const task = (await api.getAllScheduledTasks()).find(task => task.id === id);
  if (!task || task.migratedToRemote || task.migratedToRemoteAt) return { accepted: false };
  if (task.enabled === enabled) return { accepted: true };
  return { accepted: (await api.updateScheduledTaskStatus(id, enabled ? 'enabled' : 'disabled')) === true };
})(arguments[0], arguments[1]);
